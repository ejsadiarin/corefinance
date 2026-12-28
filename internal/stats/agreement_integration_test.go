package stats

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"context"

	"github.com/ejsadiarin/corefinance/internal/auth"
)

func assertMoney(t *testing.T, want string, got decimal.Decimal, what string) {
	t.Helper()
	assert.True(t, decimalEqual(want, got), "%s = %s, want %s", what, got, want)
}

// An income entered ahead of its date counts in every figure once the date
// comes, though it is still stored as pending (coregateway#269).
func TestAgreement_IncomeEnteredAhead_Integration(t *testing.T) {
	svc, pool := newStatsIntegrationService(t)
	svc.now = func() time.Time { return time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC) }
	ctx, user := auth.WithTimezone(context.Background(), "Asia/Manila"), uuid.New()
	seedIncome(t, ctx, pool, user, "30000", "2026-12-30", "pending")

	budget, err := svc.PeriodBudget(ctx, user, "month", "", time.Monday)
	require.NoError(t, err)
	flow, err := svc.CashFlow(ctx, user, "month", 1, time.Monday)
	require.NoError(t, err)
	hand, err := svc.CurrentTotalMoney(ctx, user)
	require.NoError(t, err)
	assertMoney(t, "30000", budget.Funded, "money in")
	assertMoney(t, "30000", budget.Left, "left to spend")
	assertMoney(t, "30000", flow.Buckets[0].Income, "cash flow")
	assertMoney(t, "30000", hand.TotalMoney, "on hand")
}

// A bill with a share paid back is the owner's cost in /remaining too, and its
// month is the owner's, not UTC's (coregateway#270).
func TestAgreement_RemainingIsThePeriodBudget_Integration(t *testing.T) {
	svc, pool := newStatsIntegrationService(t)
	ctx, user := auth.WithTimezone(context.Background(), "Asia/Manila"), uuid.New()
	// 00:30 on 1 December in Manila; still November in UTC.
	svc.now = func() time.Time { return time.Date(2026, 11, 30, 16, 30, 0, 0, time.UTC) }
	reimbursement := "00000000-0000-4000-8000-000000000204"
	seedExpense(t, ctx, pool, user, "3000", "2026-12-01", "posted")
	seedIncomeInCategory(t, ctx, pool, user, "2000", "2026-12-01", "posted", &reimbursement)
	_, err := pool.Exec(ctx, `INSERT INTO expense_shares (expense_id, name, amount, income_id)
		SELECT e.id, 'Ana', 2000, i.id FROM expenses e, incomes i WHERE e.user_id = $1 AND i.user_id = $1`, user)
	require.NoError(t, err)

	got, err := svc.Remaining(ctx, user)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-01", got.PeriodStart)
	assertMoney(t, "1000", got.TotalExpense, "spent")
	assertMoney(t, "0", got.TotalIncome, "received")
	assertMoney(t, "-1000", got.Remaining, "left")
}

// The breakdown adds up to total expenses with an expense that has no
// category (ADR-0005, coregateway#282).
func TestAgreement_BreakdownCountsNoCategory_Integration(t *testing.T) {
	svc, pool := newStatsIntegrationService(t)
	ctx, user := context.Background(), uuid.New()
	seedExpense(t, ctx, pool, user, "500", "2026-12-06", "posted")
	seedExpense(t, ctx, pool, user, "999", "2026-12-06", "skipped")
	rows, err := svc.CategoryBreakdown(ctx, user, ptrDate("2026-12-01"), ptrDate("2026-12-20"))
	require.NoError(t, err)
	assert.Equal(t, "", rows[0].CategoryID)
	assert.Equal(t, "No category", rows[0].CategoryName)
	assert.EqualValues(t, 1, rows[0].ExpenseCount)
	assertMoney(t, "500", rows[0].TotalAmount, "no category")
	rows, err = svc.CategoryBreakdown(ctx, uuid.New(), nil, nil)
	require.NoError(t, err)
	for _, r := range rows {
		assert.NotEqual(t, "", r.CategoryID, "no empty row for an owner without such expenses")
	}
}
