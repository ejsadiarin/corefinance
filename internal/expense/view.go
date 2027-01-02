package expense

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
)

// The queries that join a category return a row of their own; these turn
// one into the expense all of them share, so the response builder is one.

func expenseFromGetRow(r db.GetExpenseRow) db.Expense {
	return db.Expense{
		ID: r.ID, UserID: r.UserID, CategoryID: r.CategoryID, Amount: r.Amount, Currency: r.Currency,
		Description: r.Description, Notes: r.Notes, ExpenseDate: r.ExpenseDate, Priority: r.Priority,
		Status: r.Status, IsDebt: r.IsDebt, SourceRuleID: r.SourceRuleID, CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt, UserEditedAt: r.UserEditedAt, Txid: r.Txid, ExchangeRate: r.ExchangeRate,
		AmountPhp: r.AmountPhp, RateDate: r.RateDate, OwnRate: r.OwnRate, OccurredAt: r.OccurredAt, FieldEditedAt: r.FieldEditedAt,
	}
}

func expenseFromListRow(r db.ListExpensesRow) db.Expense {
	return db.Expense{
		ID: r.ID, UserID: r.UserID, CategoryID: r.CategoryID, Amount: r.Amount, Currency: r.Currency,
		Description: r.Description, Notes: r.Notes, ExpenseDate: r.ExpenseDate, Priority: r.Priority,
		Status: r.Status, IsDebt: r.IsDebt, SourceRuleID: r.SourceRuleID, CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt, UserEditedAt: r.UserEditedAt, Txid: r.Txid, ExchangeRate: r.ExchangeRate,
		AmountPhp: r.AmountPhp, RateDate: r.RateDate, OwnRate: r.OwnRate, OccurredAt: r.OccurredAt, FieldEditedAt: r.FieldEditedAt,
	}
}

func expenseFromListByIDsRow(r db.ListExpensesByIDsRow) db.Expense {
	return db.Expense{
		ID: r.ID, UserID: r.UserID, CategoryID: r.CategoryID, Amount: r.Amount, Currency: r.Currency,
		Description: r.Description, Notes: r.Notes, ExpenseDate: r.ExpenseDate, Priority: r.Priority,
		Status: r.Status, IsDebt: r.IsDebt, SourceRuleID: r.SourceRuleID, CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt, UserEditedAt: r.UserEditedAt, Txid: r.Txid, ExchangeRate: r.ExchangeRate,
		AmountPhp: r.AmountPhp, RateDate: r.RateDate, OwnRate: r.OwnRate, OccurredAt: r.OccurredAt, FieldEditedAt: r.FieldEditedAt,
	}
}

func expenseFromSearchRow(r db.SearchExpensesRow) db.Expense {
	return db.Expense{
		ID: r.ID, UserID: r.UserID, CategoryID: r.CategoryID, Amount: r.Amount, Currency: r.Currency,
		Description: r.Description, Notes: r.Notes, ExpenseDate: r.ExpenseDate, Priority: r.Priority,
		Status: r.Status, IsDebt: r.IsDebt, SourceRuleID: r.SourceRuleID, CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt, UserEditedAt: r.UserEditedAt, Txid: r.Txid, ExchangeRate: r.ExchangeRate,
		AmountPhp: r.AmountPhp, RateDate: r.RateDate, OwnRate: r.OwnRate, OccurredAt: r.OccurredAt, FieldEditedAt: r.FieldEditedAt,
	}
}

func textPtr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	s := t.String
	return &s
}

// expenseView loads the shares of one expense and builds its response.
func (h *Handler) expenseView(ctx context.Context, userID uuid.UUID, e db.Expense, name, color, icon *string) (ExpenseView, error) {
	shares, err := h.service.SharesForExpenses(ctx, userID, []uuid.UUID{e.ID})
	if err != nil {
		return ExpenseView{}, err
	}
	return viewOf(e, name, color, icon, shares[e.ID]), nil
}

// expenseViews builds the responses of a list, with one share read for the page.
func (h *Handler) expenseViews(ctx context.Context, userID uuid.UUID, rows []viewRow) ([]ExpenseView, error) {
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.expense.ID
	}
	byExpense, err := h.service.SharesForExpenses(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	out := make([]ExpenseView, len(rows))
	for i, r := range rows {
		out[i] = viewOf(r.expense, r.name, r.color, r.icon, byExpense[r.expense.ID])
	}
	return out, nil
}

// viewRow is an expense and its category, before the shares are added.
type viewRow struct {
	expense           db.Expense
	name, color, icon *string
}
