package expense

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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

type Service struct {
	queries db.Querier
	rates   rates.Provider
}

func NewService(queries db.Querier) *Service {
	return NewServiceWithRates(queries, rates.PHPOnly{})
}

// NewServiceWithRates converts every record through provider (ADR-0003).
func NewServiceWithRates(queries db.Querier, provider rates.Provider) *Service {
	return &Service{queries: queries, rates: provider}
}

func (s *Service) conversion(ctx context.Context, currency, date string, amount decimal.Decimal) (rates.Conversion, error) {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return rates.Conversion{}, fmt.Errorf("expense date: %w", err)
	}
	return rates.Convert(ctx, s.rates, currency, d, amount)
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
	conv, err := s.conversion(ctx, req.Currency, req.ExpenseDate, amount)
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
	if id == nil {
		created, err := s.queries.CreateExpense(ctx, params)
		return created, err == nil, err
	}
	created, err := s.queries.CreateExpenseWithID(ctx, withID(*id, params))
	if errors.Is(err, pgx.ErrNoRows) {
		// The id is taken: by a racing resend of the owner's, or by another
		// owner's record.
		held, found, err := s.own(ctx, *id, userID)
		if err != nil {
			return db.Expense{}, false, err
		}
		if !found {
			return db.Expense{}, false, helper.ErrIDTaken
		}
		return held, false, nil
	}
	if err != nil {
		return db.Expense{}, false, err
	}
	return created, true, nil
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
	held, err := s.queries.GetOwnExpense(ctx, db.GetOwnExpenseParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Expense{}, false, nil
	}
	if err != nil {
		return db.Expense{}, false, err
	}
	return held, true, nil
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
	"category_id", "amount", "currency", "description", "notes", "expense_date",
	"time", "priority", "status", "is_debt", "source_rule_id",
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
	for range maxMergeAttempts {
		existing, found, err := s.own(ctx, id, userID)
		if err != nil {
			return db.Expense{}, err
		}
		if !found {
			return db.Expense{}, helper.ErrNotFound
		}
		params, changed, err := s.merge(ctx, userID, existing, req, at)
		if err != nil {
			return db.Expense{}, err
		}
		if !changed {
			return existing, nil // every field lost: nothing to write
		}
		updated, err := s.queries.UpdateExpense(ctx, params)
		if errors.Is(err, pgx.ErrNoRows) {
			continue // edited or deleted meanwhile: merge again from what is there now
		}
		return updated, err
	}
	return db.Expense{}, fmt.Errorf("expense %s: edited concurrently %d times; retry", id, maxMergeAttempts)
}

// merge is existing with the fields of req that win at at; changed is
// false when none does.
func (s *Service) merge(ctx context.Context, userID uuid.UUID, existing db.Expense, req UpdateRequest, at time.Time) (db.UpdateExpenseParams, bool, error) {
	times, err := fieldedits.Parse(existing.FieldEditedAt)
	if err != nil {
		return db.UpdateExpenseParams{}, false, err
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
			return db.UpdateExpenseParams{}, false, fmt.Errorf("expense date: %w", err)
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
		p.OccurredAt, err = occurred.For(ctx, s.queries, userID, date, req.Time)
	} else if dateMoved {
		p.OccurredAt, err = occurred.Moved(ctx, s.queries, userID, existing.OccurredAt, date)
	}
	if err != nil {
		return db.UpdateExpenseParams{}, false, err
	}

	conv, err := rates.ConvertForUpdate(ctx, s.rates, rates.Existing{
		Currency: existing.Currency,
		Date:     existing.ExpenseDate.Time,
		Rate:     existing.ExchangeRate,
		RateDate: existing.RateDate.Time,
	}, p.Currency, p.ExpenseDate.Time, p.Amount)
	if err != nil {
		return db.UpdateExpenseParams{}, false, err
	}
	p.Currency = conv.Currency
	p.ExchangeRate = conv.Rate
	p.AmountPhp = conv.AmountPHP
	p.RateDate = pgtype.Date{Time: conv.RateDate, Valid: true}
	p.FieldEditedAt = times.With(won, at)
	return p, len(won) > 0, nil
}

func (s *Service) Delete(ctx context.Context, id uuid.UUID, userID uuid.UUID) error {
	slog.Debug("expense.Service.Delete", "id", id, "user_id", userID)
	return s.queries.DeleteExpense(ctx, db.DeleteExpenseParams{
		ID:     id,
		UserID: userID,
	})
}

func (s *Service) Skip(ctx context.Context, id uuid.UUID, userID uuid.UUID) error {
	slog.Debug("expense.Service.Skip", "id", id, "user_id", userID)
	return s.queries.SkipExpense(ctx, db.SkipExpenseParams{
		ID:       id,
		UserID:   userID,
		EditedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
	})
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
