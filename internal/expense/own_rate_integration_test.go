package expense

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/testutil"
)

// A dollar bill charged at the card's rate (ADR-0007): the pesos charged are
// what it costs, a friend's share is worth the same rate, and once everyone
// has paid it costs nothing.
func TestOwnConversion_OnABillWithAShare_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithTransactions(db.New(pool), pool, &countingRates{}))
	owner, id, sam := uuid.New(), uuid.New(), uuid.New()
	rec := sendExpense(h, http.MethodPost, "/api/budget/expenses", `{"id": "`+id.String()+`", "amount": 30, "currency": "USD",
		"own_conversion": {"amount_php": 2000.01}, "description": "subscription", "expense_date": "2026-11-20",
		"priority": "want", "status": "posted", "shares": [{"id": "`+sam.String()+`", "name": "Sam", "amount": 10}]}`, owner)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	v := decodeExpenseView(t, rec)
	assert.True(t, v.OwnRate)
	assert.True(t, decimal.RequireFromString("2000.01").Equal(v.AmountPhp), v.AmountPhp.String())

	path := "/api/budget/expenses/" + id.String() + "/shares/" + sam.String() + "/paid"
	rec = sendExpense(h, http.MethodPut, path, `{"paid": true, "date": "2026-11-25"}`, owner)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var paid, cost decimal.Decimal
	var own bool
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT i.amount_php, i.own_rate, oc.owner_amount_php
		FROM incomes i, expense_owner_costs oc WHERE i.user_id = $1 AND oc.expense_id = $2`, owner, id).Scan(&paid, &own, &cost))
	assert.True(t, own)
	assert.True(t, decimal.RequireFromString("666.67").Equal(paid), paid.String())
	assert.True(t, decimal.RequireFromString("1333.34").Equal(cost), cost.String())
}
