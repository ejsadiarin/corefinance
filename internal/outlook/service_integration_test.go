package outlook

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ejsadiarin/corefinance/internal/auth"
	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/helper"
	"github.com/ejsadiarin/corefinance/internal/stats"
	"github.com/ejsadiarin/corefinance/internal/testutil"
)

func service(pool *pgxpool.Pool) *Service {
	q := db.New(pool)
	return NewService(q, pool, stats.NewService(q))
}

func today() time.Time {
	y, m, d := time.Now().UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func addExpense(t *testing.T, pool *pgxpool.Pool, user uuid.UUID, amount string, d time.Time) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	require.NoError(t, pool.QueryRow(context.Background(), `INSERT INTO expenses
		(user_id, amount, currency, exchange_rate, amount_php, rate_date, description, expense_date, priority, status)
		VALUES ($1, $2::numeric, 'PHP', 1, $2::numeric, $3::date, 'thing', $3::date, 'want', 'posted') RETURNING id`, user, amount, d).Scan(&id))
	return id
}

func addSalary(t *testing.T, pool *pgxpool.Pool, user uuid.UUID, amount string, d time.Time) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	require.NoError(t, pool.QueryRow(context.Background(), `INSERT INTO incomes
		(user_id, category_id, amount, currency, exchange_rate, amount_php, rate_date, description, date, priority, status)
		VALUES ($1, $4, $2::numeric, 'PHP', 1, $2::numeric, $3::date, 'pay', $3::date, 'need', 'posted') RETURNING id`, user, amount, d, salaryID).Scan(&id))
	return id
}

// Until the owner runs the migration the outlook still answers, without a
// plan, and a write says what is missing.
func TestWithoutTheMigration_Integration(t *testing.T) {
	pool := testutil.SetupTestDBThrough(t, "00023")
	s, user, ctx := service(pool), uuid.New(), context.Background()
	addSalary(t, pool, user, "5000", today())
	o, err := s.Outlook(ctx, user, time.Monday)
	require.NoError(t, err)
	assert.Equal(t, 5000.0, o.Money.Spendable)
	assert.Len(t, o.Nudges, 1)
	assert.True(t, noTable(s.SavePlan(ctx, user, PlanRequest{})))
}

func TestPlanTripsAndNudges_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	s, user, other, ctx := service(pool), uuid.New(), uuid.New(), context.Background()
	salary := addSalary(t, pool, user, "15000", today())
	addSalary(t, pool, other, "99", today())
	spent := addExpense(t, pool, user, "1200", today())
	planned := addExpense(t, pool, user, "500", today().AddDate(0, 0, 3))
	outlook := func() Outlook {
		t.Helper()
		o, err := s.Outlook(ctx, user, time.Monday)
		require.NoError(t, err)
		return o
	}

	o := outlook()
	assert.Equal(t, 13800.0, o.Money.Spendable)
	assert.Equal(t, 500.0, o.Money.Bills)
	assert.True(t, o.NeedsPlan)
	require.NotNil(t, o.Plan.Salary)

	// Moving the salary adds to the balances once, however often it is sent.
	move := SalaryRequest{IncomeID: salary, Savings: decimal.NewFromInt(3750), Investments: decimal.NewFromInt(750)}
	require.NoError(t, s.MoveSalary(ctx, user, move))
	require.NoError(t, s.MoveSalary(ctx, user, move))
	o = outlook()
	assert.Equal(t, 3750.0, o.Money.Savings)
	assert.Equal(t, 750.0, o.Money.Investments)
	assert.Equal(t, 9300.0, o.Money.Spendable)
	assert.Nil(t, o.Plan.Salary)
	assert.Error(t, s.MoveSalary(ctx, other, move))

	require.NoError(t, s.SavePlan(ctx, user, PlanRequest{Savings: decimal.RequireFromString("6781.05"), Split: &Split{40, 30, 20, 10}}))
	o = outlook()
	assert.Equal(t, 6781.05, o.Plan.Savings)
	assert.Equal(t, Split{40, 30, 20, 10}, o.Plan.Split)
	assert.Error(t, s.SavePlan(ctx, user, PlanRequest{Split: &Split{40, 30, 20, 20}}))
	assert.Error(t, s.SavePlan(ctx, user, PlanRequest{Savings: decimal.NewFromInt(-1)}))

	req := TripRequest{Name: " Elyu ", StartDate: day(today()), EndDate: day(today().AddDate(0, 0, 4)), Budget: decimal.NewFromInt(1000)}
	id, err := s.CreateTrip(ctx, user, req)
	require.NoError(t, err)
	o = outlook()
	require.Len(t, o.Trips, 1)
	assert.Equal(t, "Elyu", o.Trips[0].Name)
	assert.Equal(t, 1700.0, o.Trips[0].Spent)
	assert.Zero(t, o.Money.Bills, "the planned expense is the trip's")
	assert.Equal(t, "trip_over", o.Nudges[0].Kind)

	require.NoError(t, s.SetTripExpense(ctx, user, id, spent, false))
	assert.Equal(t, 500.0, outlook().Trips[0].Spent)
	require.NoError(t, s.SetTripExpense(ctx, user, id, spent, true))
	require.NoError(t, s.Dismiss(ctx, user, "trip-over:"+id.String()))
	assert.Empty(t, outlook().Nudges)
	assert.ErrorIs(t, s.SetTripExpense(ctx, other, id, planned, true), helper.ErrNotFound)
	assert.ErrorIs(t, s.UpdateTrip(ctx, other, id, req), helper.ErrNotFound)
	assert.ErrorIs(t, s.DeleteTrip(ctx, other, id), helper.ErrNotFound)
	req.EndDate = "2020-01-01"
	assert.Error(t, s.UpdateTrip(ctx, user, id, req))
	require.NoError(t, s.DeleteTrip(ctx, user, id))
	assert.Empty(t, outlook().Trips)
}

func TestHandlerAnswers_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h, user := NewHandler(service(pool)), uuid.New()
	r := chi.NewRouter()
	r.Get("/outlook", h.Get)
	r.Put("/plan", h.SavePlan)
	r.Delete("/trips/{id}", h.DeleteTrip)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req.WithContext(auth.WithUserID(req.Context(), user)))
		return rec
	}
	rec := do(http.MethodGet, "/outlook?week_start=sunday", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var o map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &o))
	assert.Equal(t, []any{}, o["trips"])
	assert.Equal(t, http.StatusBadRequest, do(http.MethodGet, "/outlook?week_start=friday", "").Code)
	assert.Equal(t, http.StatusNoContent, do(http.MethodPut, "/plan", `{"savings": 100.5, "investments": 0}`).Code)
	assert.Equal(t, http.StatusBadRequest, do(http.MethodPut, "/plan", `{`).Code)
	assert.Equal(t, http.StatusNotFound, do(http.MethodDelete, "/trips/"+uuid.NewString(), "").Code)
}
