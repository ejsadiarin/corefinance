package income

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

func (s *Service) conversion(ctx context.Context, currency, date string, amount decimal.Decimal, own *rates.Own) (rates.Conversion, error) {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return rates.Conversion{}, fmt.Errorf("income date: %w", err)
	}
	return rates.ConvertOwn(ctx, s.rates, currency, d, amount, own)
}

// Create saves a new income, or, when req.ID is one the owner already holds,
// returns that record unchanged with created false: a resend from the web's
// Outbox queue (ADR-0004). An id another owner holds is helper.ErrIDTaken.
// A record whose rate can't be fetched writes nothing (ADR-0003).
func (s *Service) Create(ctx context.Context, userID uuid.UUID, req CreateRequest) (db.Income, bool, error) {
	slog.Debug("income.Service.Create", "user_id", userID)
	id, err := helper.ParseRecordID(req.ID)
	if err != nil {
		return db.Income{}, false, err
	}
	editedAt, err := fieldedits.EditTime(req.EditedAt, time.Now())
	if err != nil {
		return db.Income{}, false, err
	}
	if id != nil {
		if held, found, err := s.own(ctx, *id, userID); err != nil || found {
			return held, false, err
		}
	}
	amount := decimal.NewFromFloat(req.Amount)
	conv, err := s.conversion(ctx, req.Currency, req.Date, amount, req.OwnConversion)
	if err != nil {
		return db.Income{}, false, err
	}
	at, err := occurred.For(ctx, s.queries, userID, req.Date, req.Time)
	if err != nil {
		return db.Income{}, false, err
	}
	params := db.CreateIncomeParams{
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
		Date:         helper.ToPgDate(req.Date),
		Priority:     req.Priority,
		Status:       req.Status,
		SourceRuleID: helper.ToPgUUID(req.SourceRuleID),
		OccurredAt:   at,
		// Every field is set by the create, at its edit time (ADR-0004).
		FieldEditedAt: fieldedits.Times{}.With(fields, editedAt),
	}
	if id == nil {
		created, err := s.queries.CreateIncome(ctx, params)
		return created, err == nil, err
	}
	created, err := s.queries.CreateIncomeWithID(ctx, withID(*id, params))
	if errors.Is(err, pgx.ErrNoRows) {
		// The id is taken: by a racing resend of the owner's, or by another
		// owner's record.
		held, found, err := s.own(ctx, *id, userID)
		if err != nil {
			return db.Income{}, false, err
		}
		if !found {
			return db.Income{}, false, helper.ErrIDTaken
		}
		return held, false, nil
	}
	if err != nil {
		return db.Income{}, false, err
	}
	return created, true, nil
}

func withID(id uuid.UUID, p db.CreateIncomeParams) db.CreateIncomeWithIDParams {
	return db.CreateIncomeWithIDParams{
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
		Date:          p.Date,
		Priority:      p.Priority,
		Status:        p.Status,
		SourceRuleID:  p.SourceRuleID,
		OccurredAt:    p.OccurredAt,
		FieldEditedAt: p.FieldEditedAt,
	}
}

// own is the owner's income with id, if they hold one.
func (s *Service) own(ctx context.Context, id, userID uuid.UUID) (db.Income, bool, error) {
	held, err := s.queries.GetOwnIncome(ctx, db.GetOwnIncomeParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Income{}, false, nil
	}
	if err != nil {
		return db.Income{}, false, err
	}
	return held, true, nil
}

func (s *Service) Get(ctx context.Context, id uuid.UUID, userID uuid.UUID) (db.GetIncomeRow, error) {
	slog.Debug("income.Service.Get", "id", id, "user_id", userID)
	return s.queries.GetIncome(ctx, db.GetIncomeParams{
		ID:     id,
		UserID: userID,
	})
}

// ListByIDs returns the user's incomes among ids; the rest are left out.
func (s *Service) ListByIDs(ctx context.Context, userID uuid.UUID, ids []uuid.UUID) ([]db.ListIncomesByIDsRow, error) {
	slog.Debug("income.Service.ListByIDs", "user_id", userID, "count", len(ids))
	return s.queries.ListIncomesByIDs(ctx, db.ListIncomesByIDsParams{UserID: userID, Ids: ids})
}

func (s *Service) List(ctx context.Context, userID uuid.UUID, params ListParams) ([]db.ListIncomesRow, error) {
	slog.Debug("income.Service.List", "user_id", userID)
	page, pageSize := int32(params.Page), int32(params.PageSize)
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 50
	}
	return s.queries.ListIncomes(ctx, db.ListIncomesParams{
		UserID:     userID,
		StartDate:  helper.ToPgDatePtr(params.StartDate),
		EndDate:    helper.ToPgDatePtr(params.EndDate),
		CategoryID: helper.ToUUID(params.CategoryID),
		Status:     helper.StrVal(params.Status),
		PageLimit:  pageSize,
		PageOffset: (page - 1) * pageSize,
	})
}

// fields are the API names of an income's editable fields, each with its
// own edit time (ADR-0004).
var fields = []string{
	"category_id", "amount", "currency", "own_conversion", "description", "notes", "date",
	"time", "priority", "status", "source_rule_id",
}

// maxMergeAttempts bounds the retries when another write lands between
// reading a record's edit times and saving the merge.
const maxMergeAttempts = 5

// Update merges req into the owner's income field by field (ADR-0004): a
// field req carries applies only when req's edit time is at least the
// field's stored one. The conversion follows the fields that win (ADR-0003).
// An income that is gone is helper.ErrNotFound.
func (s *Service) Update(ctx context.Context, id uuid.UUID, userID uuid.UUID, req UpdateRequest) (db.Income, error) {
	slog.Debug("income.Service.Update", "id", id, "user_id", userID)
	at, err := fieldedits.EditTime(req.EditedAt, time.Now())
	if err != nil {
		return db.Income{}, err
	}
	for range maxMergeAttempts {
		existing, found, err := s.own(ctx, id, userID)
		if err != nil {
			return db.Income{}, err
		}
		if !found {
			return db.Income{}, helper.ErrNotFound
		}
		params, changed, err := s.merge(ctx, userID, existing, req, at)
		if err != nil {
			return db.Income{}, err
		}
		if !changed {
			return existing, nil // every field lost: nothing to write
		}
		if changesSharedMoney(existing, params) {
			if err := s.refuseIfPaysShare(ctx, id, userID); err != nil {
				return db.Income{}, err
			}
		}
		updated, err := s.queries.UpdateIncome(ctx, params)
		if errors.Is(err, pgx.ErrNoRows) {
			continue // edited or deleted meanwhile: merge again from what is there now
		}
		return updated, err
	}
	return db.Income{}, fmt.Errorf("income %s: edited concurrently %d times; retry", id, maxMergeAttempts)
}

// merge is existing with the fields of req that win at at; changed is
// false when none does.
func (s *Service) merge(ctx context.Context, userID uuid.UUID, existing db.Income, req UpdateRequest, at time.Time) (db.UpdateIncomeParams, bool, error) {
	times, err := fieldedits.Parse(existing.FieldEditedAt)
	if err != nil {
		return db.UpdateIncomeParams{}, false, err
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

	p := db.UpdateIncomeParams{
		ID:                existing.ID,
		UserID:            userID,
		CategoryID:        existing.CategoryID,
		Amount:            existing.Amount,
		Currency:          existing.Currency,
		Description:       existing.Description,
		Notes:             existing.Notes,
		Date:              existing.Date,
		Priority:          existing.Priority,
		Status:            existing.Status,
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
	if wins("date") {
		if _, err := time.Parse("2006-01-02", req.Date); err != nil {
			return db.UpdateIncomeParams{}, false, fmt.Errorf("income date: %w", err)
		}
		p.Date = helper.ToPgDate(req.Date)
		dateMoved = !p.Date.Time.Equal(existing.Date.Time)
	}
	if wins("priority") {
		p.Priority = req.Priority
	}
	if wins("status") {
		p.Status = req.Status
	}
	if wins("source_rule_id") {
		p.SourceRuleID = helper.ToPgUUID(req.SourceRuleID)
	}
	date := p.Date.Time.Format("2006-01-02")
	if wins("time") {
		p.OccurredAt, err = occurred.For(ctx, s.queries, userID, date, req.Time)
	} else if dateMoved {
		p.OccurredAt, err = occurred.Moved(ctx, s.queries, userID, existing.OccurredAt, date)
	}
	if err != nil {
		return db.UpdateIncomeParams{}, false, err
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
		Date:      existing.Date.Time,
		Rate:      existing.ExchangeRate,
		RateDate:  existing.RateDate.Time,
		Amount:    existing.Amount,
		AmountPHP: existing.AmountPhp,
		Own:       existing.OwnRate,
	}, p.Currency, p.Date.Time, p.Amount, own)
	if err != nil {
		return db.UpdateIncomeParams{}, false, err
	}
	p.Currency = conv.Currency
	p.ExchangeRate = conv.Rate
	p.AmountPhp = conv.AmountPHP
	p.RateDate = pgtype.Date{Time: conv.RateDate, Valid: true}
	p.OwnRate = conv.Own
	p.FieldEditedAt = times.With(won, at)
	return p, len(won) > 0, nil
}

// changesSharedMoney reports whether an edit changes what a reimbursement
// that pays a share is worth to the reports (#35): its category, amount,
// currency, or a skip. Its date, text and time stay the owner's to fix.
func changesSharedMoney(existing db.Income, p db.UpdateIncomeParams) bool {
	return p.CategoryID != existing.CategoryID ||
		!p.Amount.Equal(existing.Amount) ||
		p.Currency != existing.Currency ||
		(p.Status == "skipped" && existing.Status != "skipped")
}

// refuseIfPaysShare refuses a write to an income that pays a share on an
// expense (#35): the share is unmarked on the expense instead, which removes
// the income with it.
func (s *Service) refuseIfPaysShare(ctx context.Context, id, userID uuid.UUID) error {
	share, err := s.queries.GetShareForIncome(ctx, db.GetShareForIncomeParams{
		IncomeID: pgtype.UUID{Bytes: id, Valid: true},
		UserID:   userID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return helper.Conflict("this income pays %s; unmark the share on its expense instead",
		helper.ShareLabel(share.Name, share.Amount, share.Currency))
}

func (s *Service) Delete(ctx context.Context, id uuid.UUID, userID uuid.UUID) error {
	slog.Debug("income.Service.Delete", "id", id, "user_id", userID)
	if err := s.refuseIfPaysShare(ctx, id, userID); err != nil {
		return err
	}
	return s.queries.DeleteIncome(ctx, db.DeleteIncomeParams{
		ID:     id,
		UserID: userID,
	})
}

func (s *Service) Skip(ctx context.Context, id uuid.UUID, userID uuid.UUID) error {
	slog.Debug("income.Service.Skip", "id", id, "user_id", userID)
	if err := s.refuseIfPaysShare(ctx, id, userID); err != nil {
		return err
	}
	return s.queries.SkipIncome(ctx, db.SkipIncomeParams{
		ID:       id,
		UserID:   userID,
		EditedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
	})
}

func (s *Service) CheckSkipped(ctx context.Context, userID uuid.UUID, startDate, endDate string) (bool, error) {
	slog.Debug("income.Service.CheckSkipped", "user_id", userID)
	return s.queries.CheckSkippedIncome(ctx, db.CheckSkippedIncomeParams{
		UserID: userID,
		Date:   helper.ToPgDate(startDate),
		Date_2: helper.ToPgDate(endDate),
	})
}

func (s *Service) Occurrences(ctx context.Context, userID uuid.UUID, startDate, endDate *string) ([]db.Income, error) {
	slog.Debug("income.Service.Occurrences", "user_id", userID)
	return s.queries.GetIncomeOccurrences(ctx, db.GetIncomeOccurrencesParams{
		UserID:    userID,
		StartDate: helper.ToPgDatePtr(startDate),
		EndDate:   helper.ToPgDatePtr(endDate),
	})
}

func (s *Service) TotalByDateRange(ctx context.Context, userID uuid.UUID, startDate, endDate string) (decimal.Decimal, error) {
	slog.Debug("income.Service.TotalByDateRange", "user_id", userID)
	return s.queries.GetTotalIncomesByDateRange(ctx, db.GetTotalIncomesByDateRangeParams{
		UserID: userID,
		Date:   helper.ToPgDate(startDate),
		Date_2: helper.ToPgDate(endDate),
	})
}
