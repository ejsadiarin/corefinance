package tag

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ejsadiarin/corefinance/internal/testutil"
)

// 00021 merges an owner's tags of one name into the oldest: the records
// the others were on keep the tag, and other owners' tags are untouched.
func TestMigration00021_MergesTagsOfOneName_Integration(t *testing.T) {
	ctx := context.Background()
	pool := testutil.SetupTestDBThrough(t, "00020")
	owner, other := uuid.New(), uuid.New()
	oldest, dup, otherTag := uuid.New(), uuid.New(), uuid.New()
	both, onlyDup := uuid.New(), uuid.New()
	income := uuid.New()

	_, err := pool.Exec(ctx, `INSERT INTO tags (id, user_id, name, created_at) VALUES
		($1, $4, 'inom', now() - interval '2 days'),
		($2, $4, ' Inom ', now() - interval '1 day'),
		($3, $5, 'inom', now())`, oldest, dup, otherTag, owner, other)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO expenses (id, user_id, amount, currency, exchange_rate, amount_php, rate_date, description, expense_date, priority, status)
		VALUES ($1, $3, 1, 'PHP', 1, 1, CURRENT_DATE, 'fishbowl', CURRENT_DATE, 'want', 'posted'),
		       ($2, $3, 1, 'PHP', 1, 1, CURRENT_DATE, 'tops', CURRENT_DATE, 'want', 'posted')`, both, onlyDup, owner)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO incomes (id, user_id, amount, currency, exchange_rate, amount_php, rate_date, description, date, priority, status)
		VALUES ($1, $2, 1, 'PHP', 1, 1, CURRENT_DATE, 'maxy', CURRENT_DATE, 'want', 'posted')`, income, owner)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO expense_tags (expense_id, tag_id) VALUES ($1, $3), ($1, $4), ($2, $4)`, both, onlyDup, oldest, dup)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO income_tags (income_id, tag_id) VALUES ($1, $2)`, income, dup)
	require.NoError(t, err)

	testutil.ApplyMigration(t, pool, "00021")

	var tags []uuid.UUID
	rows, err := pool.Query(ctx, `SELECT id FROM tags WHERE user_id = $1`, owner)
	require.NoError(t, err)
	for rows.Next() {
		var id uuid.UUID
		require.NoError(t, rows.Scan(&id))
		tags = append(tags, id)
	}
	assert.Equal(t, []uuid.UUID{oldest}, tags)

	var expenseLinks, incomeLinks, otherKept int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM expense_tags WHERE tag_id = $1`, oldest).Scan(&expenseLinks))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM income_tags WHERE income_id = $1 AND tag_id = $2`, income, oldest).Scan(&incomeLinks))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM tags WHERE id = $1`, otherTag).Scan(&otherKept))
	assert.Equal(t, 2, expenseLinks, "both expenses keep the tag, once each")
	assert.Equal(t, 1, incomeLinks)
	assert.Equal(t, 1, otherKept)

	// The name is the owner's once from now on.
	_, err = pool.Exec(ctx, `INSERT INTO tags (user_id, name) VALUES ($1, 'INOM')`, owner)
	assert.Error(t, err)
}
