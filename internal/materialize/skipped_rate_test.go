package materialize

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/rates"
)

func seedUSDRule(t *testing.T, ctx context.Context, q *db.Queries, userID uuid.UUID, start string) db.Rule {
	t.Helper()
	rule, err := q.CreateRecurringExpenseRule(ctx, db.CreateRecurringExpenseRuleParams{
		UserID: userID, Description: "subscription", Amount: decimal.NewFromInt(10), Currency: "USD",
		RecurringType: "daily", StartDate: pgtype.Date{Time: d(start), Valid: true}, Priority: "want",
	})
	require.NoError(t, err)
	return rule
}

func watermark(t *testing.T, ctx context.Context, pool *pgxpool.Pool, ruleID uuid.UUID) string {
	t.Helper()
	var w pgtype.Date
	require.NoError(t, pool.QueryRow(ctx, `SELECT materialized_through FROM rules WHERE id = $1`, ruleID).Scan(&w))
	if !w.Valid {
		return ""
	}
	return w.Time.Format(time.DateOnly)
}

// A rule with no exchange rate waits alone (#267 in coregateway): the owner's
// other rules are filled, whichever comes first, and it is filled later.
func TestSkippedRate_OtherRulesOfTheOwnerAreFilled_Integration(t *testing.T) {
	pool, q := newMaterializeTest(t)
	ctx := context.Background()
	userID := uuid.New()
	today := d("2026-09-10")
	before := seedExpenseRule(t, ctx, q, userID, "daily", "2026-09-08", nil)
	usd := seedUSDRule(t, ctx, q, userID, "2026-09-09")
	after := seedExpenseRule(t, ctx, q, userID, "daily", "2026-09-10", nil)

	n, err := MaterializeDueWithRates(ctx, pool, q, testZones, today, fixedRates{err: rates.ErrRateUnavailable})
	require.ErrorIs(t, err, rates.ErrRateUnavailable, "the pass still reports the rule it skipped")
	assert.ErrorContains(t, err, usd.ID.String())
	assert.Equal(t, 4, n)
	assert.Equal(t, []string{"2026-09-08", "2026-09-09", "2026-09-10"}, ruleExpenseDates(t, ctx, pool, before.ID))
	assert.Equal(t, []string{"2026-09-10"}, ruleExpenseDates(t, ctx, pool, after.ID))
	assert.Empty(t, ruleExpenseDates(t, ctx, pool, usd.ID))
	assert.Equal(t, "", watermark(t, ctx, pool, usd.ID))

	due, err := q.ListUsersDue(ctx, pgtype.Timestamptz{Time: today, Valid: true})
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{userID}, due, "the skipped rule keeps its owner due")

	n, err = MaterializeDueWithRates(ctx, pool, q, testZones, today, fixedRates{rate: rates.Rate{Value: decimal.NewFromInt(60), Date: today}})
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.Equal(t, []string{"2026-09-09", "2026-09-10"}, ruleExpenseDates(t, ctx, pool, usd.ID))
}

// Dates before the one without a rate are kept and passed by the watermark,
// so an entry the user then deletes isn't written again.
func TestSkippedRate_KeepsTheDatesBeforeIt_Integration(t *testing.T) {
	pool, q := newMaterializeTest(t)
	ctx := context.Background()
	usd := seedUSDRule(t, ctx, q, uuid.New(), "2026-09-08")
	provider := dateRates{"2026-09-08": {Value: decimal.NewFromInt(60), Date: d("2026-09-08")}}

	n, err := MaterializeDueWithRates(ctx, pool, q, testZones, d("2026-09-10"), provider)
	require.ErrorIs(t, err, rates.ErrRateUnavailable)
	assert.Equal(t, 1, n)
	assert.Equal(t, "2026-09-08", watermark(t, ctx, pool, usd.ID))

	_, err = pool.Exec(ctx, `DELETE FROM expenses WHERE source_rule_id = $1`, usd.ID)
	require.NoError(t, err)
	provider["2026-09-09"] = rates.Rate{Value: decimal.NewFromInt(61), Date: d("2026-09-09")}
	provider["2026-09-10"] = rates.Rate{Value: decimal.NewFromInt(62), Date: d("2026-09-10")}
	_, err = MaterializeDueWithRates(ctx, pool, q, testZones, d("2026-09-10"), provider)
	require.NoError(t, err)
	assert.Equal(t, []string{"2026-09-09", "2026-09-10"}, ruleExpenseDates(t, ctx, pool, usd.ID))
}
