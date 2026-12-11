package stats

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ejsadiarin/corefinance/internal/auth"
	"github.com/ejsadiarin/corefinance/internal/category"
)

// seedExpenseInCategory inserts an expense and returns its id.
func seedExpenseInCategory(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID uuid.UUID, amount, date, categoryID, priority string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	_, err := pool.Exec(ctx, `INSERT INTO expenses
		(id, user_id, amount, currency, exchange_rate, amount_php, rate_date, description, expense_date, priority, status, category_id)
		VALUES ($1, $2::uuid, $3::numeric, 'PHP', 1, $3::numeric, $4::date, 'shared dinner', $4::date, $5, 'posted', $6::uuid)`,
		id, userID.String(), amount, date, priority, categoryID)
	require.NoError(t, err)
	return id
}

// seedIncomeReturning inserts an income and returns its id.
func seedIncomeReturning(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID uuid.UUID, amount, date, categoryID string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	_, err := pool.Exec(ctx, `INSERT INTO incomes
		(id, user_id, category_id, amount, currency, exchange_rate, amount_php, rate_date, description, date, priority, status)
		VALUES ($1, $2::uuid, $3::uuid, $4::numeric, 'PHP', 1, $4::numeric, $5::date, 'paid back', $5::date, 'want', 'posted')`,
		id, userID.String(), categoryID, amount, date)
	require.NoError(t, err)
	return id
}

func seedLinkedShare(t *testing.T, ctx context.Context, pool *pgxpool.Pool, expenseID uuid.UUID, name, amount string, incomeID uuid.UUID) {
	t.Helper()
	_, err := pool.Exec(ctx, `INSERT INTO expense_shares (expense_id, name, amount, income_id)
		VALUES ($1, $2, $3::numeric, $4)`, expenseID, name, amount, incomeID)
	require.NoError(t, err)
}

func decimalEqual(want string, got any) bool {
	return decimal.RequireFromString(want).Equal(decimal.RequireFromString(fmt.Sprint(got)))
}

// Spec (#35): a paid share is netted out of the owner's cost on the
// expense's own date, even when the reimbursement arrives in a later period.
// Money on hand stays cash-real: the full bill, then the reimbursement when it
// lands. An unlinked reimbursement keeps the old behaviour.
func TestStatsService_Shares_Integration(t *testing.T) {
	svc, pool := newStatsIntegrationService(t)
	svc.now = func() time.Time { return time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC) }
	ctx := auth.WithTimezone(context.Background(), "Asia/Manila")

	salary, _ := category.ByName(category.Incomes, "salary")
	food, _ := category.ByName(category.Expenses, "food")
	reimbursement := category.Reimbursement.String()
	userID := uuid.New()

	seedIncomeInCategory(t, ctx, pool, userID, "20000", "2026-11-01", "posted", ptrDate(salary.ID.String()))
	expenseID := seedExpenseInCategory(t, ctx, pool, userID, "3000", "2026-11-10", food.ID.String(), "want")
	linkedIncome := seedIncomeReturning(t, ctx, pool, userID, "2000", "2026-12-05", reimbursement)
	seedLinkedShare(t, ctx, pool, expenseID, "Sam", "2000", linkedIncome)
	seedIncomeInCategory(t, ctx, pool, userID, "500", "2026-11-12", "posted", &reimbursement)

	start, end := "2026-11-01", "2026-11-30"

	summary, err := svc.Summary(ctx, userID, &start, &end)
	require.NoError(t, err)
	assert.True(t, decimalEqual("1000", summary.TotalExpenses), summary.TotalExpenses.String())
	assert.True(t, decimalEqual("20000", summary.TotalIncomes), summary.TotalIncomes.String())
	assert.True(t, decimalEqual("500", summary.TotalReimbursements), summary.TotalReimbursements.String(),
		"the linked reimbursement is netted into the expense, not reported twice")

	trends, err := svc.Trends(ctx, userID, &start, &end)
	require.NoError(t, err)
	november := trends[0]
	require.Equal(t, "2026-11", november.Month)
	assert.True(t, decimalEqual("1000", november.TotalExpenses), november.TotalExpenses.String())
	assert.True(t, decimalEqual("500", november.TotalReimbursements), november.TotalReimbursements.String())

	breakdown, err := svc.CategoryBreakdown(ctx, userID, &start, &end)
	require.NoError(t, err)
	var foodTotal string
	for _, row := range breakdown {
		if row.CategoryName == "food" {
			foodTotal = row.TotalAmount.String()
		}
	}
	assert.True(t, decimalEqual("1000", foodTotal), foodTotal)

	rate, err := svc.SavingsRate(ctx, userID, &start, &end)
	require.NoError(t, err)
	assert.True(t, decimalEqual("1000", rate.TotalExpenses), rate.TotalExpenses.String())
	assert.True(t, decimalEqual("95", rate.SavingsRate), rate.SavingsRate.String())

	split, err := svc.FiftyThirtyTwenty(ctx, userID, &start, &end)
	require.NoError(t, err)
	assert.True(t, decimalEqual("1000", split.Wants), split.Wants.String())
	assert.True(t, decimalEqual("1000", split.TotalExpenses), split.TotalExpenses.String())
	assert.True(t, decimalEqual("100", split.WantsPct), split.WantsPct.String())

	// The November period counts the reimbursement against the November bill,
	// though the income is dated December.
	budget, err := svc.PeriodBudget(ctx, userID, "month", "2026-11-15", time.Monday)
	require.NoError(t, err)
	assert.True(t, decimalEqual("500", budget.Spent), budget.Spent.String())

	// Cash flow keeps the correction in November's bucket; the reimbursement's
	// own December date never becomes a spending bucket.
	flow, err := svc.CashFlow(ctx, userID, "month", 2, time.Monday)
	require.NoError(t, err)
	assert.Equal(t, "2026-10-01", flow.Buckets[0].StartDate)
	assert.True(t, decimalEqual("0", flow.Buckets[0].Spent), flow.Buckets[0].Spent.String())
	assert.Equal(t, "2026-11-01", flow.Buckets[1].StartDate)
	assert.True(t, decimalEqual("500", flow.Buckets[1].Spent), flow.Buckets[1].Spent.String())

	// Cash-real money on hand as of 20 November excludes the December
	// reimbursement; the average daily spend still uses the lower owner's cost.
	money, err := svc.CurrentTotalMoney(ctx, userID)
	require.NoError(t, err)
	assert.True(t, decimalEqual("17500", money.TotalMoney), money.TotalMoney.String())
	assert.True(t, decimalEqual("16.67", money.AverageDailySpend), money.AverageDailySpend.String())
	require.NotNil(t, money.RunwayDays)
	assert.Equal(t, int64(1050), *money.RunwayDays)

	svc.now = func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) }
	money, err = svc.CurrentTotalMoney(ctx, userID)
	require.NoError(t, err)
	assert.True(t, decimalEqual("19500", money.TotalMoney), money.TotalMoney.String())
}
