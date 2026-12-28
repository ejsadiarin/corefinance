package recurring

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/rates"
	"github.com/ejsadiarin/corefinance/internal/testutil"
)

// noRates lists every currency but has no rate for any.
type noRates struct{}

func (noRates) Rate(context.Context, string, time.Time) (rates.Rate, error) {
	return rates.Rate{}, rates.ErrRateUnavailable
}
func (noRates) Supports(context.Context, string) error { return nil }

// A rule waiting for its rate doesn't stop the owner saving another one; a
// rule whose own entry has no rate is still refused, and not saved (ADR-0003).
func TestSavingRuleWhileAnotherHasNoRate_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	ctx, user, q := context.Background(), uuid.New(), db.New(pool)
	today := time.Now().UTC().Format(time.DateOnly)
	req := func(name, currency string) CreateExpenseRuleRequest {
		return CreateExpenseRuleRequest{Description: name, Amount: 10, Currency: currency, RecurringType: "daily", StartDate: today, Priority: "need"}
	}
	usd, err := NewServiceWithPoolAndRates(q, pool, anyRates{}).CreateExpenseRule(ctx, user, req("subscription", "USD"))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE rules SET materialized_through = NULL, next_due_at = NULL WHERE id = $1`, usd.ID)
	require.NoError(t, err)

	down := NewServiceWithPoolAndRates(q, pool, noRates{})
	php, err := down.CreateExpenseRule(ctx, user, req("rent", "PHP"))
	require.NoError(t, err)
	assert.Equal(t, []string{today}, ruleEntryDates(t, ctx, q, user, php.ID))

	_, err = down.CreateExpenseRule(ctx, user, req("another", "USD"))
	require.ErrorIs(t, err, rates.ErrRateUnavailable)
	list, err := q.ListRecurringExpenseRules(ctx, user)
	require.NoError(t, err)
	assert.Len(t, list, 2, "the refused rule isn't saved")
}
