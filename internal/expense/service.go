package expense

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"

	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/fieldedits"
	"github.com/ejsadiarin/corefinance/internal/helper"
	"github.com/ejsadiarin/corefinance/internal/occurred"
	"github.com/ejsadiarin/corefinance/internal/rates"
)

// txBeginner starts the transaction a write that touches an expense and its
// shares needs. *pgxpool.Pool has it; tests can leave it nil.
type txBeginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

type Service struct {
	queries db.Querier
	rates   rates.Provider
	begin   txBeginner
}

func NewService(queries db.Querier) *Service {
	return NewServiceWithRates(queries, rates.PHPOnly{})
}

// NewServiceWithRates converts every record through provider (ADR-0003).
func NewServiceWithRates(queries db.Querier, provider rates.Provider) *Service {
	return &Service{queries: queries, rates: provider}
}

// NewServiceWithTransactions is NewServiceWithRates with a transaction for
// writes that must save the expense and its shares together.
func NewServiceWithTransactions(queries db.Querier, begin txBeginner, provider rates.Provider) *Service {
	return &Service{queries: queries, rates: provider, begin: begin}
}

// inTx runs fn on a transaction when one is configured, else on the queries
// as they are.
func (s *Service) inTx(ctx context.Context, fn func(db.Querier) error) error {
	if s.begin == nil {
		return fn(s.queries)
	}
	tx, err := s.begin.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(db.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Service) conversion(ctx context.Context, currency, date string, amount decimal.Decimal, own *rates.Own) (rates.Conversion, error) {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return rates.Conversion{}, fmt.Errorf("expense date: %w", err)
	}
	return rates.ConvertOwn(ctx, s.rates, currency, d, amount, own)
}

// Create saves a new expense, or, when req.ID is one the owner already holds,
// returns that record unchanged with created false: a resend from the web's
// Outbox queue (ADR-0004). An id another owner holds is helper.ErrIDTaken.
// A record whose rate can't be fetched writes nothing (ADR-0003).
func (s *Service) Create(ctx context.Context, userID uuid.UUID, req CreateRequest) (db.Expense, bool, error) {
	slog.Debug("expense.Service.Create", "user_id", userID)
	id, err := helper.ParseRecordID(req.ID)
	if err != nil {
		return db.Expense{}, false, err
	}
	editedAt, err := fieldedits.EditTime(req.EditedAt, time.Now())
	if err != nil {
		return db.Expense{}, false, err
	}
	if id != nil {
		if held, found, err := s.own(ctx, *id, userID); err != nil || found {
			return held, false, err
		}
	}
	amount := decimal.NewFromFloat(req.Amount)
	shares, err := normalizeShares(req.Shares, amount, req.Currency)
	if err != nil {
		return db.Expense{}, false, err
	}
	conv, err := s.conversion(ctx, req.Currency, req.ExpenseDate, amount, req.OwnConversion)
	if err != nil {
		return db.Expense{}, false, err
	}
	at, err := occurred.For(ctx, s.queries, userID, req.ExpenseDate, req.Time)
	if err != nil {
		return db.Expense{}, false, err
	}
	params := db.CreateExpenseParams{
		UserID:       userID,
		CategoryID:   helper.ToPgUUID(req.CategoryID),
		Amount:       amount,
		Currency:     conv.Currency,
		ExchangeRate: conv.Rate,
		AmountPhp:    conv.AmountPHP,
		RateDate:     pgtype.Date{Time: conv.RateDate, Valid: true},
		OwnRate:      conv.Own,
		Description:  req.Description,
		Notes:        helper.ToPgText(req.Notes),
		ExpenseDate:  helper.ToPgDate(req.ExpenseDate),
		Priority:     req.Priority,
		Status:       req.Status,
		IsDebt:       req.IsDebt,
		SourceRuleID: helper.ToPgUUID(req.SourceRuleID),
		OccurredAt:   at,
		// Every field is set by the create, at its edit time (ADR-0004).
		FieldEditedAt: fieldedits.Times{}.With(fields, editedAt),
	}
	var created db.Expense
	createdNew := false
	err = s.inTx(ctx, func(q db.Querier) error {
		var err error
		createdNew = true
		if id == nil {
			created, err = q.CreateExpense(ctx, params)
		} else {
			created, err = q.CreateExpenseWithID(ctx, withID(*id, params))
			if errors.Is(err, pgx.ErrNoRows) {
				// The id is taken: by a racing resend of the owner's, or by
				// another owner's record.
				held, found, ownErr := s.ownIn(ctx, q, *id, userID)
				if ownErr != nil {
					return ownErr
				}
				if !found {
					return helper.ErrIDTaken
				}
				// A resend answers the record as first saved; its shares
				// were written then.
				created, createdNew = held, false
				return nil
			}
		}
		if err != nil {
			return err
		}
		if len(shares) > 0 {
			return s.insertShares(ctx, q, created.ID, shares)
		}
		return nil
	})
	if err != nil {
		return db.Expense{}, false, err
	}
	return created, createdNew, nil
}

func withID(id uuid.UUID, p db.CreateExpenseParams) db.CreateExpenseWithIDParams {
	return db.CreateExpenseWithIDParams{
		ID:            id,
		UserID:        p.UserID,
		CategoryID:    p.CategoryID,
		Amount:        p.Amount,
		Currency:      p.Currency,
		ExchangeRate:  p.ExchangeRate,
		AmountPhp:     p.AmountPhp,
		RateDate:      p.RateDate,
		OwnRate:       p.OwnRate,
		Description:   p.Description,
		Notes:         p.Notes,
		ExpenseDate:   p.ExpenseDate,
		Priority:      p.Priority,
		Status:        p.Status,
		IsDebt:        p.IsDebt,
		SourceRuleID:  p.SourceRuleID,
		OccurredAt:    p.OccurredAt,
		FieldEditedAt: p.FieldEditedAt,
	}
}

// own is the owner's expense with id, if they hold one.
func (s *Service) own(ctx context.Context, id, userID uuid.UUID) (db.Expense, bool, error) {
	return s.ownIn(ctx, s.queries, id, userID)
}

func (s *Service) ownIn(ctx context.Context, q db.Querier, id, userID uuid.UUID) (db.Expense, bool, error) {
	held, err := q.GetOwnExpense(ctx, db.GetOwnExpenseParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Expense{}, false, nil
	}
	if err != nil {
		return db.Expense{}, false, err
	}
	return held, true, nil
}

// shareInput is a validated share, in the expense's currency.
type shareInput struct {
	id     uuid.UUID
	name   string
	amount decimal.Decimal
}

// normalizeShares checks the shares a write carries: each has a name and a
// positive amount, ids are usable and unique, and together they add up to no
// more than the expense.
func normalizeShares(req []ShareRequest, limit decimal.Decimal, currency string) ([]shareInput, error) {
	out := make([]shareInput, 0, len(req))
	seen := map[uuid.UUID]bool{}
	total := decimal.Zero
	for _, r := range req {
		name := strings.TrimSpace(r.Name)
		if name == "" {
			return nil, helper.BadRequest("each share needs a name")
		}
		amount := decimal.NewFromFloat(r.Amount)
		if !amount.IsPositive() {
			return nil, helper.BadRequest("share %q needs an amount greater than 0", name)
		}
		total = total.Add(amount)
		id := uuid.Nil
		if r.ID != nil {
			parsed, err := uuid.Parse(*r.ID)
			if err != nil || parsed == uuid.Nil {
				return nil, helper.BadRequest("share %q has an invalid id", name)
			}
			if seen[parsed] {
				return nil, helper.BadRequest("share id appears more than once")
			}
			seen[parsed] = true
			id = parsed
		}
		out = append(out, shareInput{id: id, name: name, amount: amount})
	}
	if total.GreaterThan(limit) {
		return nil, helper.BadRequest("shares add up to %s %s, more than the expense's %s %s",
			total.String(), currency, limit.String(), currency)
	}
	return out, nil
}

// insertShares writes a new expense's shares.
func (s *Service) insertShares(ctx context.Context, q db.Querier, expenseID uuid.UUID, shares []shareInput) error {
	for _, sh := range shares {
		id := sh.id
		if id == uuid.Nil {
			id = uuid.New()
		}
		if _, err := q.CreateExpenseShare(ctx, db.CreateExpenseShareParams{
			ID: id, ExpenseID: expenseID, Name: sh.name, Amount: sh.amount,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) Get(ctx context.Context, id uuid.UUID, userID uuid.UUID) (db.GetExpenseRow, error) {
	slog.Debug("expense.Service.Get", "id", id, "user_id", userID)
	return s.queries.GetExpense(ctx, db.GetExpenseParams{
		ID:     id,
		UserID: userID,
	})
}

func (s *Service) List(ctx context.Context, userID uuid.UUID, params ListParams) ([]db.ListExpensesRow, error) {
	slog.Debug("expense.Service.List", "user_id", userID)
	page, pageSize := int32(params.Page), int32(params.PageSize)
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 50
	}
	return s.queries.ListExpenses(ctx, db.ListExpensesParams{
		UserID:     userID,
		StartDate:  helper.ToPgDatePtr(params.StartDate),
		EndDate:    helper.ToPgDatePtr(params.EndDate),
		CategoryID: helper.ToUUID(params.CategoryID),
		Priority:   helper.StrVal(params.Priority),
		Status:     helper.StrVal(params.Status),
		PageLimit:  pageSize,
		PageOffset: (page - 1) * pageSize,
	})
}

// ListByIDs returns the user's expenses among ids; the rest are left out.
func (s *Service) ListByIDs(ctx context.Context, userID uuid.UUID, ids []uuid.UUID) ([]db.ListExpensesByIDsRow, error) {
	slog.Debug("expense.Service.ListByIDs", "user_id", userID, "count", len(ids))
	return s.queries.ListExpensesByIDs(ctx, db.ListExpensesByIDsParams{UserID: userID, Ids: ids})
}

func (s *Service) Search(ctx context.Context, userID uuid.UUID, params SearchParams) ([]db.SearchExpensesRow, error) {
	slog.Debug("expense.Service.Search", "user_id", userID, "query", params.Query)
	page, pageSize := int32(params.Page), int32(params.PageSize)
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 50
	}
	return s.queries.SearchExpenses(ctx, db.SearchExpensesParams{
		UserID:     userID,
		Query:      helper.ToPgText(&params.Query),
		PageLimit:  pageSize,
		PageOffset: (page - 1) * pageSize,
	})
}

// fields are the API names of an expense's editable fields, each with its
// own edit time (ADR-0004).
var fields = []string{
	"category_id", "amount", "currency", "own_conversion", "description", "notes", "expense_date",
	"time", "priority", "status", "is_debt", "source_rule_id", "shares",
}

// maxMergeAttempts bounds the retries when another write lands between
// reading a record's edit times and saving the merge.
const maxMergeAttempts = 5

// Update merges req into the owner's expense field by field (ADR-0004): a
// field req carries applies only when req's edit time is at least the
// field's stored one. The conversion follows the fields that win (ADR-0003).
// An expense that is gone is helper.ErrNotFound.
func (s *Service) Update(ctx context.Context, id uuid.UUID, userID uuid.UUID, req UpdateRequest) (db.Expense, error) {
	slog.Debug("expense.Service.Update", "id", id, "user_id", userID)
	at, err := fieldedits.EditTime(req.EditedAt, time.Now())
	if err != nil {
		return db.Expense{}, err
	}
	var updated db.Expense
	err = s.inTx(ctx, func(q db.Querier) error {
		for range maxMergeAttempts {
			// Locked like a delete, skip or payment, so a share paid
			// meanwhile can't be dropped by an edit that read it unpaid.
			existing, found, err := s.lockExpense(ctx, q, id, userID)
			if err != nil {
				return err
			}
			if !found {
				return helper.ErrNotFound
			}
			params, changed, plan, err := s.merge(ctx, q, userID, existing, req, at)
			if err != nil {
				return err
			}
			if !changed {
				updated = existing // every field lost: nothing to write
				return nil
			}
			updated, err = q.UpdateExpense(ctx, params)
			if errors.Is(err, pgx.ErrNoRows) {
				continue // edited or deleted meanwhile: merge again from what is there now
			}
			if err != nil {
				return err
			}
			if plan.touched {
				if err := s.applyShares(ctx, q, plan); err != nil {
					return err
				}
			}
			return nil
		}
		return fmt.Errorf("expense %s: edited concurrently %d times; retry", id, maxMergeAttempts)
	})
	if err != nil {
		return db.Expense{}, err
	}
	return updated, nil
}

// merge is existing with the fields of req that win at at; changed is
// false when none does. plan carries the share change the edit asks for, if
// any, validated against the merged amount before anything is written.
func (s *Service) merge(ctx context.Context, q db.Querier, userID uuid.UUID, existing db.Expense, req UpdateRequest, at time.Time) (db.UpdateExpenseParams, bool, sharePlan, error) {
	times, err := fieldedits.Parse(existing.FieldEditedAt)
	if err != nil {
		return db.UpdateExpenseParams{}, false, sharePlan{}, err
	}
	var won []string
	wins := func(field string) bool {
		if req.Carried != nil && !req.Carried[field] {
			return false
		}
		if !times.Wins(field, at) {
			return false
		}
		won = append(won, field)
		return true
	}

	p := db.UpdateExpenseParams{
		ID:                existing.ID,
		UserID:            userID,
		CategoryID:        existing.CategoryID,
		Amount:            existing.Amount,
		Currency:          existing.Currency,
		Description:       existing.Description,
		Notes:             existing.Notes,
		ExpenseDate:       existing.ExpenseDate,
		Priority:          existing.Priority,
		Status:            existing.Status,
		IsDebt:            existing.IsDebt,
		SourceRuleID:      existing.SourceRuleID,
		OccurredAt:        existing.OccurredAt,
		ReadFieldEditedAt: existing.FieldEditedAt,
		ReadUpdatedAt:     existing.UpdatedAt,
	}
	if wins("category_id") {
		p.CategoryID = helper.ToPgUUID(req.CategoryID)
	}
	if wins("amount") {
		p.Amount = decimal.NewFromFloat(req.Amount)
	}
	if req.Currency != "" && wins("currency") {
		p.Currency = req.Currency
	}
	if wins("description") {
		p.Description = req.Description
	}
	if wins("notes") {
		p.Notes = helper.ToPgText(req.Notes)
	}
	dateMoved := false
	if wins("expense_date") {
		if _, err := time.Parse("2006-01-02", req.ExpenseDate); err != nil {
			return db.UpdateExpenseParams{}, false, sharePlan{}, fmt.Errorf("expense date: %w", err)
		}
		p.ExpenseDate = helper.ToPgDate(req.ExpenseDate)
		dateMoved = !p.ExpenseDate.Time.Equal(existing.ExpenseDate.Time)
	}
	if wins("priority") {
		p.Priority = req.Priority
	}
	if wins("status") {
		p.Status = req.Status
	}
	if wins("is_debt") {
		p.IsDebt = req.IsDebt
	}
	if wins("source_rule_id") {
		p.SourceRuleID = helper.ToPgUUID(req.SourceRuleID)
	}
	date := p.ExpenseDate.Time.Format("2006-01-02")
	if wins("time") {
		p.OccurredAt, err = occurred.For(ctx, q, userID, date, req.Time)
	} else if dateMoved {
		p.OccurredAt, err = occurred.Moved(ctx, q, userID, existing.OccurredAt, date)
	}
	if err != nil {
		return db.UpdateExpenseParams{}, false, sharePlan{}, err
	}

	// A whole-record edit from a client that doesn't know the field leaves the
	// owner's rate as it is; only one that names the field clears it.
	var own *rates.Own
	if (req.Carried != nil || req.OwnConversion != nil) && wins("own_conversion") {
		own = req.OwnConversion
		if own == nil {
			own = &rates.Own{}
		}
	}
	conv, err := rates.ConvertForUpdate(ctx, s.rates, rates.Existing{
		Currency:  existing.Currency,
		Date:      existing.ExpenseDate.Time,
		Rate:      existing.ExchangeRate,
		RateDate:  existing.RateDate.Time,
		Amount:    existing.Amount,
		AmountPHP: existing.AmountPhp,
		Own:       existing.OwnRate,
	}, p.Currency, p.ExpenseDate.Time, p.Amount, own)
	if err != nil {
		return db.UpdateExpenseParams{}, false, sharePlan{}, err
	}
	p.Currency = conv.Currency
	p.ExchangeRate = conv.Rate
	p.AmountPhp = conv.AmountPHP
	p.RateDate = pgtype.Date{Time: conv.RateDate, Valid: true}
	p.OwnRate = conv.Own

	sharesCarried := req.Carried == nil || req.Carried["shares"]
	sharesWon := req.Shares != nil && sharesCarried && times.Wins("shares", at)
	if sharesWon {
		won = append(won, "shares")
	}
	// A shares-only edit still writes the record, so its edit time and
	// user_edited_at are kept like any other field's (ADR-0004).
	changed := len(won) > 0

	existingShares, err := q.ListExpenseSharesForExpense(ctx, db.ListExpenseSharesForExpenseParams{
		ExpenseID: existing.ID,
		UserID:    userID,
	})
	if err != nil {
		return db.UpdateExpenseParams{}, false, sharePlan{}, err
	}
	plan := sharePlan{expenseID: existing.ID, currency: conv.Currency, existing: existingShares}
	if conv.Currency != existing.Currency {
		for _, sh := range existingShares {
			if sh.IncomeID.Valid {
				return db.UpdateExpenseParams{}, false, sharePlan{}, helper.Conflict(
					"%s is marked paid; unmark it before changing the currency", helper.ShareLabel(sh.Name, sh.Amount, existing.Currency))
			}
		}
	}
	if p.Status == "skipped" && existing.Status != "skipped" {
		if err := paidSharesConflict(existingShares, conv.Currency); err != nil {
			return db.UpdateExpenseParams{}, false, sharePlan{}, err
		}
	}
	if sharesWon {
		desired, err := normalizeShares(req.Shares, p.Amount, conv.Currency)
		if err != nil {
			return db.UpdateExpenseParams{}, false, sharePlan{}, err
		}
		if err := checkPaidSharesUnchanged(existingShares, desired, conv.Currency); err != nil {
			return db.UpdateExpenseParams{}, false, sharePlan{}, err
		}
		plan.touched, plan.desired = true, desired
	} else if len(existingShares) > 0 {
		total := decimal.Zero
		for _, sh := range existingShares {
			total = total.Add(sh.Amount)
		}
		if total.GreaterThan(p.Amount) {
			return db.UpdateExpenseParams{}, false, sharePlan{}, helper.BadRequest(
				"the shares add up to %s %s, more than the new amount %s %s; unmark or remove shares first",
				total.String(), conv.Currency, p.Amount.String(), conv.Currency)
		}
		if conv.Currency != existing.Currency {
			return db.UpdateExpenseParams{}, false, sharePlan{}, helper.BadRequest(
				"changing the currency of an expense with shares needs the shares to be edited in the same write")
		}
	}
	p.FieldEditedAt = times.With(won, at)
	return p, changed, plan, nil
}

func (s *Service) lockExpense(ctx context.Context, q db.Querier, id, userID uuid.UUID) (db.Expense, bool, error) {
	held, err := q.GetOwnExpenseForUpdate(ctx, db.GetOwnExpenseForUpdateParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Expense{}, false, nil
	}
	if err != nil {
		return db.Expense{}, false, err
	}
	return held, true, nil
}

func (s *Service) Delete(ctx context.Context, id uuid.UUID, userID uuid.UUID) error {
	slog.Debug("expense.Service.Delete", "id", id, "user_id", userID)
	return s.inTx(ctx, func(q db.Querier) error {
		expense, found, err := s.lockExpense(ctx, q, id, userID)
		if err != nil {
			return err
		}
		if !found {
			return nil // gone already: a delete on another device is harmless
		}
		if err := s.refusePaidShares(ctx, q, expense.ID, userID); err != nil {
			return err
		}
		return q.DeleteExpense(ctx, db.DeleteExpenseParams{ID: id, UserID: userID})
	})
}

func (s *Service) Skip(ctx context.Context, id uuid.UUID, userID uuid.UUID) error {
	slog.Debug("expense.Service.Skip", "id", id, "user_id", userID)
	return s.inTx(ctx, func(q db.Querier) error {
		expense, found, err := s.lockExpense(ctx, q, id, userID)
		if err != nil {
			return err
		}
		if !found {
			return nil // gone already: a skip on another device is harmless
		}
		if err := s.refusePaidShares(ctx, q, expense.ID, userID); err != nil {
			return err
		}
		return q.SkipExpense(ctx, db.SkipExpenseParams{
			ID:       id,
			UserID:   userID,
			EditedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
		})
	})
}

// refusePaidShares stops a delete or skip that would strand a reimbursement
// the owner really received.
func (s *Service) refusePaidShares(ctx context.Context, q db.Querier, expenseID, userID uuid.UUID) error {
	paid, err := q.ListPaidExpenseShares(ctx, db.ListPaidExpenseSharesParams{
		ExpenseID: expenseID,
		UserID:    userID,
	})
	if err != nil {
		return err
	}
	if len(paid) > 0 {
		return paidSharesError(paid)
	}
	return nil
}

func (s *Service) CheckSkipped(ctx context.Context, userID uuid.UUID, startDate, endDate string) (bool, error) {
	slog.Debug("expense.Service.CheckSkipped", "user_id", userID)
	return s.queries.CheckSkippedExpense(ctx, db.CheckSkippedExpenseParams{
		UserID:        userID,
		ExpenseDate:   helper.ToPgDate(startDate),
		ExpenseDate_2: helper.ToPgDate(endDate),
	})
}

func (s *Service) StatsByCategory(ctx context.Context, userID uuid.UUID, startDate, endDate *string) ([]db.GetExpenseStatsByCategoryRow, error) {
	slog.Debug("expense.Service.StatsByCategory", "user_id", userID)
	return s.queries.GetExpenseStatsByCategory(ctx, db.GetExpenseStatsByCategoryParams{
		UserID:    userID,
		StartDate: helper.ToPgDatePtr(startDate),
		EndDate:   helper.ToPgDatePtr(endDate),
	})
}

func (s *Service) TotalByDateRange(ctx context.Context, userID uuid.UUID, startDate, endDate string) (decimal.Decimal, error) {
	slog.Debug("expense.Service.TotalByDateRange", "user_id", userID)
	return s.queries.GetTotalExpensesByDateRange(ctx, db.GetTotalExpensesByDateRangeParams{
		UserID:        userID,
		ExpenseDate:   helper.ToPgDate(startDate),
		ExpenseDate_2: helper.ToPgDate(endDate),
	})
}
