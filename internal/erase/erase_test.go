package erase

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ejsadiarin/corefinance/internal/auth"
	"github.com/ejsadiarin/corefinance/internal/testutil"
)

// fingerprint is every row of every table, so it changes with any row.
func fingerprint(t *testing.T, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	ctx := context.Background()
	rows, err := pool.Query(ctx, `SELECT table_name FROM information_schema.tables
		WHERE table_schema = 'corefinance' AND table_type = 'BASE TABLE' AND table_name <> 'goose_db_version'`)
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, name := range names {
		var all string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(string_agg(x::text, E'\n' ORDER BY x::text), '') FROM corefinance.`+name+` x`).Scan(&all); err != nil {
			t.Fatal(err)
		}
		out[name] = all
	}
	return out
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// Every table that names a user is on a list here, so one added later can't
// be forgotten when a user is deleted.
func TestEveryTableWithAUserIsListed(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	rows, err := pool.Query(context.Background(), `SELECT DISTINCT c.table_name FROM information_schema.columns c
		JOIN information_schema.tables t USING (table_schema, table_name)
		WHERE c.table_schema = 'corefinance' AND t.table_type = 'BASE TABLE' AND c.column_name IN ('owner_id', 'user_id') ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	inSchema, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	listed := slices.Concat(tables, kept)
	slices.Sort(listed)
	if !slices.Equal(inSchema, listed) {
		t.Errorf("tables naming a user: %v\nlisted in erase.go:      %v", inSchema, listed)
	}
}

func erase(t *testing.T, pool *pgxpool.Pool, ctx context.Context) int {
	t.Helper()
	rec := httptest.NewRecorder()
	(&Handler{Pool: pool}).ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/", nil).WithContext(ctx))
	return rec.Code
}

func TestErasingAUserLeavesNothingOfThemAndEverythingElse(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	gone, stays := uuid.New(), uuid.New()
	seed(t, pool, stays)
	before := fingerprint(t, pool)
	seed(t, pool, gone)
	for name, was := range before {
		if fingerprint(t, pool)[name] == was && name != "expense_categories" && name != "income_categories" {
			t.Errorf("the test puts nothing in %s, so it can't show it is erased", name)
		}
	}

	if code := erase(t, pool, auth.WithScopes(auth.WithUserID(context.Background(), gone), []string{Scope})); code != http.StatusNoContent {
		t.Fatalf("status = %d", code)
	}
	after := fingerprint(t, pool)
	for name, was := range before {
		if after[name] != was {
			t.Errorf("%s isn't as it was before the erased user:\nwas  %s\nis   %s", name, was, after[name])
		}
	}
	if code := erase(t, pool, auth.WithScopes(auth.WithUserID(context.Background(), gone), []string{Scope})); code != http.StatusNoContent {
		t.Errorf("a second time: status = %d", code)
	}
}

func TestOnlyTheGatewayErases(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	owner, other := uuid.New(), uuid.New()
	seed(t, pool, owner)
	before := fingerprint(t, pool)
	for name, ctx := range map[string]context.Context{
		"nobody":                  context.Background(),
		"the user's own session":  auth.WithScopes(auth.WithUserID(context.Background(), owner), nil),
		"an admin":                auth.WithScopes(auth.WithUserID(context.Background(), owner), []string{"admin"}),
		"acting for another user": auth.WithActAs(auth.WithScopes(auth.WithUserID(context.Background(), other), []string{Scope}), owner),
	} {
		if code := erase(t, pool, ctx); code != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", name, code)
		}
	}
	for name, now := range fingerprint(t, pool) {
		if now != before[name] {
			t.Errorf("%s changed", name)
		}
	}
}

// seed puts a row of owner's in every table.
func seed(t *testing.T, pool *pgxpool.Pool, owner uuid.UUID) {
	t.Helper()
	expense, income, tag, trip, rule := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec(t, pool, `INSERT INTO rules (id, kind, user_id, description, amount, recurring_type, start_date) VALUES ($1, 'expense', $2, 'rent', 10, 'monthly', '2026-12-01')`, rule, owner)
	exec(t, pool, `INSERT INTO expenses (id, user_id, amount, description, expense_date, exchange_rate, amount_php, rate_date) VALUES ($1, $2, 10, 'lunch', '2026-12-01', 1, 10, '2026-12-01')`, expense, owner)
	exec(t, pool, `INSERT INTO incomes (id, user_id, amount, description, date, exchange_rate, amount_php, rate_date) VALUES ($1, $2, 10, 'pay', '2026-12-01', 1, 10, '2026-12-01')`, income, owner)
	exec(t, pool, `INSERT INTO expense_shares (expense_id, name, amount) VALUES ($1, 'Ana', 5)`, expense)
	exec(t, pool, `INSERT INTO tags (id, user_id, name) VALUES ($1, $2, $3)`, tag, owner, "t"+tag.String()[:8])
	exec(t, pool, `INSERT INTO expense_tags (expense_id, tag_id) VALUES ($1, $2)`, expense, tag)
	exec(t, pool, `INSERT INTO income_tags (income_id, tag_id) VALUES ($1, $2)`, income, tag)
	exec(t, pool, `INSERT INTO trips (id, user_id, name, start_date, end_date, budget) VALUES ($1, $2, 'Baguio', '2026-12-01', '2026-12-03', 100)`, trip, owner)
	exec(t, pool, `INSERT INTO trip_expenses (trip_id, expense_id, included) VALUES ($1, $2, true)`, trip, expense)
	exec(t, pool, `INSERT INTO money_plans (user_id) VALUES ($1)`, owner)
	exec(t, pool, `INSERT INTO nudge_dismissals (user_id, key) VALUES ($1, 'k')`, owner)
	exec(t, pool, `INSERT INTO user_timezones (user_id, timezone) VALUES ($1, 'Asia/Manila')`, owner)
}
