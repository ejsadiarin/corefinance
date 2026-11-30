package recurring

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ejsadiarin/corefinance/internal/category"
	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/testutil"
)

// An entry the owner put shares on (#35) is never skipped by a schedule
// change, even when nothing else on it was edited: it is kept and reported
// for review, like an edited entry.
func TestReconcile_EntryWithSharesIsReportedNotSkipped_Integration(t *testing.T) {
	ctx := context.Background()
	pool := testutil.SetupTestDB(t)
	q := db.New(pool)
	s := NewServiceWithPool(q, pool)
	user := uuid.New()
	rule, upd := expenseRuleWith(t, ctx, s, user, "weekly", rel(-14))

	shared := entryOn(t, ctx, q, user, rule.ID, rel(-7))
	require.False(t, shared.UserEditedAt.Valid)
	_, err := pool.Exec(ctx, `INSERT INTO expense_shares (expense_id, name, amount) VALUES ($1, 'Sam', 20)`, shared.ID)
	require.NoError(t, err)

	upd.RecurringType = "monthly"
	got, err := s.UpdateExpenseRule(ctx, rule.ID, user, upd)
	require.NoError(t, err)
	byDate := map[string]StaleEntry{}
	for _, e := range got.StaleEntries {
		byDate[e.Date] = e
	}
	assert.True(t, byDate[rel(-7)].NeedsReview)
	assert.Equal(t, "posted", expenseStatus(t, ctx, q, user, shared.ID.String()))
	assert.Equal(t, "skipped", byDate[rel(0)].Status)
}

// The rule's skip never lands on an expense with a paid share, whatever
// the caller passes: the reimbursement would net a bill no report counts.
func TestSkipExpenseEntries_LeavesAnExpenseWithAPaidShare_Integration(t *testing.T) {
	ctx := context.Background()
	pool := testutil.SetupTestDB(t)
	q := db.New(pool)
	s := NewServiceWithPool(q, pool)
	user := uuid.New()
	rule, _ := expenseRuleWith(t, ctx, s, user, "weekly", rel(-7))
	paid := entryOn(t, ctx, q, user, rule.ID, rel(-7))
	plain := entryOn(t, ctx, q, user, rule.ID, rel(0))

	incomeID := uuid.New()
	_, err := pool.Exec(ctx, `INSERT INTO incomes (id, user_id, category_id, amount, currency, exchange_rate, amount_php, rate_date, description, date, priority, status)
		VALUES ($1, $2, $3, 20, 'PHP', 1, 20, CURRENT_DATE, 'Sam', CURRENT_DATE, 'need', 'posted')`, incomeID, user, category.Reimbursement)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO expense_shares (expense_id, name, amount, income_id) VALUES ($1, 'Sam', 20, $2)`, paid.ID, incomeID)
	require.NoError(t, err)

	require.NoError(t, q.SkipExpenseEntries(ctx, db.SkipExpenseEntriesParams{UserID: user, Ids: []uuid.UUID{paid.ID, plain.ID}}))
	assert.Equal(t, "posted", expenseStatus(t, ctx, q, user, paid.ID.String()))
	assert.Equal(t, "skipped", expenseStatus(t, ctx, q, user, plain.ID.String()))
}
