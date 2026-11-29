package expense

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"

	"github.com/ejsadiarin/corefinance/internal/auth"
	"github.com/ejsadiarin/corefinance/internal/category"
	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/helper"
	"github.com/ejsadiarin/corefinance/internal/materialize"
)

// sharePlan is the share change an edit carries, validated before the
// expense is written so a refusal leaves both unchanged.
type sharePlan struct {
	touched   bool
	expenseID uuid.UUID
	currency  string
	desired   []shareInput
	existing  []db.ExpenseShare
}

// applyShares makes the expense's shares match the plan: unpaid shares the
// write leaves out are deleted, the rest are updated or added. A paid share
// should have been refused in checkPaidSharesUnchanged; the checks here are
// the last guard so a future caller can't lose money.
func (s *Service) applyShares(ctx context.Context, q db.Querier, plan sharePlan) error {
	wanted := map[uuid.UUID]shareInput{}
	for _, d := range plan.desired {
		if d.id != uuid.Nil {
			wanted[d.id] = d
		}
	}
	for _, old := range plan.existing {
		if _, keep := wanted[old.ID]; keep {
			continue
		}
		if old.IncomeID.Valid {
			return helper.Conflict("%s is marked paid", shareLabel(old.Name, old.Amount, plan.currency))
		}
		if err := q.DeleteExpenseShare(ctx, db.DeleteExpenseShareParams{ID: old.ID, ExpenseID: old.ExpenseID}); err != nil {
			return err
		}
	}

	existingByID := make(map[uuid.UUID]db.ExpenseShare, len(plan.existing))
	for _, old := range plan.existing {
		existingByID[old.ID] = old
	}
	for _, d := range plan.desired {
		if d.id != uuid.Nil {
			if old, ok := existingByID[d.id]; ok {
				if old.Name == d.name && old.Amount.Equal(d.amount) {
					continue
				}
				if old.IncomeID.Valid {
					return helper.Conflict("%s is marked paid", shareLabel(old.Name, old.Amount, plan.currency))
				}
				if _, err := q.UpdateExpenseShare(ctx, db.UpdateExpenseShareParams{
					ID: old.ID, ExpenseID: old.ExpenseID, Name: d.name, Amount: d.amount,
				}); err != nil {
					return err
				}
				continue
			}
		}
		id := d.id
		if id == uuid.Nil {
			id = uuid.New()
		}
		if _, err := q.CreateExpenseShare(ctx, db.CreateExpenseShareParams{
			ID: id, ExpenseID: plan.expenseID, Name: d.name, Amount: d.amount,
		}); err != nil {
			return err
		}
	}
	return nil
}

// checkPaidSharesUnchanged refuses to lose or rewrite money already paid
// back: a paid share must stay in the list with the same name and amount
// until it is unmarked.
func checkPaidSharesUnchanged(existing []db.ExpenseShare, desired []shareInput, currency string) error {
	wanted := map[uuid.UUID]shareInput{}
	for _, d := range desired {
		if d.id != uuid.Nil {
			wanted[d.id] = d
		}
	}
	for _, old := range existing {
		if !old.IncomeID.Valid {
			continue
		}
		d, ok := wanted[old.ID]
		if !ok {
			return helper.Conflict("%s is marked paid; unmark it first", shareLabel(old.Name, old.Amount, currency))
		}
		if d.name != old.Name || !d.amount.Equal(old.Amount) {
			return helper.Conflict("%s is marked paid; unmark it before changing it", shareLabel(old.Name, old.Amount, currency))
		}
	}
	return nil
}

// paidSharesError is the refusal a delete or skip gets while any share is
// paid, naming them.
func paidSharesError(shares []db.ListPaidExpenseSharesRow) error {
	labels := make([]string, len(shares))
	for i, sh := range shares {
		labels[i] = shareLabel(sh.Name, sh.Amount, sh.Currency)
	}
	return paidShareLabels(labels)
}

// paidSharesConflict is paidSharesError for shares read with their expense.
func paidSharesConflict(shares []db.ExpenseShare, currency string) error {
	var labels []string
	for _, sh := range shares {
		if sh.IncomeID.Valid {
			labels = append(labels, shareLabel(sh.Name, sh.Amount, currency))
		}
	}
	if len(labels) == 0 {
		return nil
	}
	return paidShareLabels(labels)
}

func paidShareLabels(labels []string) error {
	if len(labels) == 1 {
		return helper.Conflict("%s is marked paid; unmark it first", labels[0])
	}
	return helper.Conflict("%s are marked paid; unmark them first", strings.Join(labels, ", "))
}

// shareLabel is "Sam's ₱1,500" in the record's currency.
func shareLabel(name string, amount decimal.Decimal, currency string) string {
	return fmt.Sprintf("%s's %s", name, shareMoney(amount, currency))
}

func shareMoney(amount decimal.Decimal, currency string) string {
	symbol := map[string]string{"PHP": "₱", "USD": "$", "EUR": "€", "JPY": "¥"}[currency]
	value := amount.StringFixed(2)
	if strings.HasSuffix(value, ".00") {
		value = strings.TrimSuffix(value, ".00")
	}
	whole, frac, _ := strings.Cut(value, ".")
	var grouped strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			grouped.WriteByte(',')
		}
		grouped.WriteRune(r)
	}
	value = grouped.String()
	if frac != "" {
		value += "." + frac
	}
	if symbol == "" {
		return currency + " " + value
	}
	return symbol + value
}

// ownerZone is the zone a read or write dates "today" in (coregateway
// ADR-0005): the zone in the request's token, or the zone last seen for the
// owner (UTC if none).
func ownerZone(ctx context.Context, q db.Querier, userID uuid.UUID) (*time.Location, error) {
	if tz := auth.TimezoneFromContext(ctx); tz != "" {
		return materialize.LoadZone(tz), nil
	}
	loc, err := materialize.SeenZones{Queries: q}.Zone(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("owner timezone: %w", err)
	}
	return loc, nil
}

// paidShareDate is the reimbursement income's date: the one the write gives
// (a past day it was paid on), else today in the owner's zone.
func (s *Service) paidShareDate(ctx context.Context, q db.Querier, userID uuid.UUID, raw string) (string, error) {
	if raw != "" {
		if err := helper.ValidateDate(raw, "date"); err != nil {
			return "", helper.BadRequest("%s", err.Error())
		}
		return raw, nil
	}
	loc, err := ownerZone(ctx, q, userID)
	if err != nil {
		return "", err
	}
	return materialize.DateIn(time.Now(), loc).Format("2006-01-02"), nil
}

// SetSharePaid marks a share paid, creating its reimbursement income, or
// unmarks it, deleting that income. The income is dated today by default.
func (s *Service) SetSharePaid(ctx context.Context, userID, expenseID, shareID uuid.UUID, req SetSharePaidRequest) (db.Expense, error) {
	var expense db.Expense
	err := s.inTx(ctx, func(q db.Querier) error {
		e, found, err := s.lockExpense(ctx, q, expenseID, userID)
		if err != nil {
			return err
		}
		if !found {
			return helper.ErrNotFound
		}
		expense = e
		share, err := q.GetExpenseShare(ctx, db.GetExpenseShareParams{ID: shareID, ExpenseID: expenseID, UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return helper.ErrNotFound
		}
		if err != nil {
			return err
		}

		if req.Paid {
			if share.IncomeID.Valid {
				return nil // already paid: a resend changes nothing
			}
			if e.Status == "skipped" {
				return helper.Conflict("this expense is skipped; unskip it before marking a share paid")
			}
			date, err := s.paidShareDate(ctx, q, userID, req.Date)
			if err != nil {
				return err
			}
			conv, err := s.conversion(ctx, e.Currency, date, share.Amount)
			if err != nil {
				return err
			}
			status := "posted"
			if loc, err := ownerZone(ctx, q, userID); err == nil {
				if date > materialize.DateIn(time.Now(), loc).Format("2006-01-02") {
					status = "pending"
				}
			}
			income, err := q.CreateIncome(ctx, db.CreateIncomeParams{
				UserID:       userID,
				CategoryID:   pgtype.UUID{Bytes: category.Reimbursement, Valid: true},
				Amount:       share.Amount,
				Currency:     conv.Currency,
				ExchangeRate: conv.Rate,
				AmountPhp:    conv.AmountPHP,
				RateDate:     pgtype.Date{Time: conv.RateDate, Valid: true},
				Description:  fmt.Sprintf("%s: reimbursement for %s", share.Name, e.Description),
				Date:         helper.ToPgDate(date),
				Priority:     e.Priority,
				Status:       status,
			})
			if err != nil {
				return err
			}
			if _, err := q.SetExpenseShareIncome(ctx, db.SetExpenseShareIncomeParams{
				IncomeID: pgtype.UUID{Bytes: income.ID, Valid: true}, ID: share.ID, ExpenseID: expenseID,
			}); err != nil {
				// Don't leave a reimbursement nobody can see or unmark.
				_ = q.DeleteIncome(ctx, db.DeleteIncomeParams{ID: income.ID, UserID: userID})
				return err
			}
			return nil
		}

		if !share.IncomeID.Valid {
			return nil // already unpaid
		}
		incomeID := uuid.UUID(share.IncomeID.Bytes)
		if err := q.DeleteIncome(ctx, db.DeleteIncomeParams{ID: incomeID, UserID: userID}); err != nil {
			return err
		}
		if _, err := q.SetExpenseShareIncome(ctx, db.SetExpenseShareIncomeParams{
			ID: share.ID, ExpenseID: expenseID,
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return db.Expense{}, err
	}
	return expense, nil
}

// SharesForExpenses returns the owner's shares on the given expenses, by
// expense id.
func (s *Service) SharesForExpenses(ctx context.Context, userID uuid.UUID, expenseIDs []uuid.UUID) (map[uuid.UUID][]db.ExpenseShare, error) {
	out := make(map[uuid.UUID][]db.ExpenseShare, len(expenseIDs))
	if len(expenseIDs) == 0 {
		return out, nil
	}
	rows, err := s.queries.ListExpenseShares(ctx, db.ListExpenseSharesParams{UserID: userID, ExpenseIds: expenseIDs})
	if err != nil {
		return nil, err
	}
	for _, sh := range rows {
		out[sh.ExpenseID] = append(out[sh.ExpenseID], sh)
	}
	return out, nil
}

// viewOf is the API's expense: the record, its shares, and the owner's cost.
func viewOf(e db.Expense, categoryName, categoryColor, categoryIcon *string, shares []db.ExpenseShare) ExpenseView {
	v := ExpenseView{
		Expense:       e,
		CategoryName:  categoryName,
		CategoryColor: categoryColor,
		CategoryIcon:  categoryIcon,
		Shares:        make([]Share, 0, len(shares)),
		PaidBack:      decimal.Zero,
		StillOwed:     decimal.Zero,
		OwnerCost:     e.Amount,
	}
	for _, sh := range shares {
		s := Share{ID: sh.ID, Name: sh.Name, Amount: sh.Amount, Paid: sh.IncomeID.Valid}
		if sh.IncomeID.Valid {
			id := uuid.UUID(sh.IncomeID.Bytes)
			s.IncomeID = &id
			v.PaidBack = v.PaidBack.Add(sh.Amount)
		} else {
			v.StillOwed = v.StillOwed.Add(sh.Amount)
		}
		v.Shares = append(v.Shares, s)
	}
	v.OwnerCost = e.Amount.Sub(v.PaidBack)
	return v
}
