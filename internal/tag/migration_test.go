package tag

import (
	"context"
	"fmt"
	"testing"
	"time"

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

// 00022 keeps uuid_generate_v7() as a plain function, with no extension:
// rows from before keep their ids, and new rows still get version 7 ids
// stamped with the current time, in order.
func TestMigration00022_IDsStayVersion7WithoutExtension_Integration(t *testing.T) {
	ctx := context.Background()
	pool := testutil.SetupTestDBThrough(t, "00021")
	owner := uuid.New()

	var before uuid.UUID
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO tags (user_id, name) VALUES ($1, 'before') RETURNING id`, owner).Scan(&before))

	testutil.ApplyMigration(t, pool, "00022")

	var extensions int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM pg_extension WHERE extname = 'pg_uuidv7'`).Scan(&extensions))
	assert.Zero(t, extensions)

	var kept int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM tags WHERE id = $1`, before).Scan(&kept))
	assert.Equal(t, 1, kept)

	var first, second uuid.UUID
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO tags (user_id, name) VALUES ($1, 'first') RETURNING id`, owner).Scan(&first))
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO tags (user_id, name) VALUES ($1, 'second') RETURNING id`, owner).Scan(&second))

	for _, id := range []uuid.UUID{before, first, second} {
		assert.Equal(t, uuid.Version(7), id.Version(), id.String())
		assert.Equal(t, uuid.RFC4122, id.Variant(), id.String())
		sec, nsec := id.Time().UnixTime()
		assert.WithinDuration(t, time.Now(), time.Unix(sec, nsec), time.Minute, id.String())
	}
	assert.Less(t, before.String(), first.String())
	assert.LessOrEqual(t, first.String()[:13], second.String()[:13], "the time prefix never goes back")
}

// 00023 moves the id defaults to Postgres 18's built-in uuidv7() and drops
// our function. Ids made in one statement come out in creation order, which
// our function did not promise within a millisecond.
func TestMigration00023_BuiltinUUIDv7_Integration(t *testing.T) {
	ctx := context.Background()
	pool := testutil.SetupTestDBThrough(t, "00022")
	owner := uuid.New()

	var before uuid.UUID
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO tags (user_id, name) VALUES ($1, 'before') RETURNING id`, owner).Scan(&before))

	testutil.ApplyMigration(t, pool, "00023")

	var functions int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM pg_proc WHERE proname = 'uuid_generate_v7'`).Scan(&functions))
	assert.Zero(t, functions)

	var defaults []string
	rows, err := pool.Query(ctx, `
		SELECT c.relname || ' ' || pg_get_expr(d.adbin, d.adrelid)
		FROM pg_attrdef d
		JOIN pg_class c ON c.oid = d.adrelid
		JOIN pg_attribute a ON a.attrelid = d.adrelid AND a.attnum = d.adnum
		WHERE a.attname = 'id' AND c.relnamespace = current_schema()::regnamespace
		  AND c.relname IN ('expense_categories', 'expense_shares', 'expenses',
		                    'income_categories', 'incomes', 'rules', 'tags')
		ORDER BY 1`)
	require.NoError(t, err)
	for rows.Next() {
		var s string
		require.NoError(t, rows.Scan(&s))
		defaults = append(defaults, s)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, []string{
		"expense_categories uuidv7()", "expense_shares uuidv7()", "expenses uuidv7()",
		"income_categories uuidv7()", "incomes uuidv7()", "rules uuidv7()", "tags uuidv7()",
	}, defaults)

	// 200 tags in one statement: far more than fit in distinct milliseconds.
	rows, err = pool.Query(ctx, `
		INSERT INTO tags (user_id, name)
		SELECT $1, 'tag ' || lpad(n::text, 3, '0') FROM generate_series(1, 200) n
		RETURNING id, name`, owner)
	require.NoError(t, err)
	var ids []uuid.UUID
	var names []string
	for rows.Next() {
		var id uuid.UUID
		var name string
		require.NoError(t, rows.Scan(&id, &name))
		ids, names = append(ids, id), append(names, name)
	}
	require.NoError(t, rows.Err())
	require.Len(t, ids, 200)
	for i, id := range ids {
		assert.Equal(t, uuid.Version(7), id.Version(), id.String())
		assert.Equal(t, fmt.Sprintf("tag %03d", i+1), names[i])
		if i > 0 {
			assert.Less(t, ids[i-1].String(), id.String(), "ids keep creation order")
		}
	}
	assert.Less(t, before.String(), ids[0].String())
}
