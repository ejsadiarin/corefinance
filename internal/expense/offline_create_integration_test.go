package expense

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ejsadiarin/corefinance/internal/auth"
	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/rates"
	"github.com/ejsadiarin/corefinance/internal/testutil"
)

// countingRates answers every lookup with one rate and counts the lookups.
type countingRates struct {
	mu    sync.Mutex
	calls int
	down  bool
}

func (c *countingRates) Rate(_ context.Context, _ string, date time.Time) (rates.Rate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if c.down {
		return rates.Rate{}, rates.ErrRateUnavailable
	}
	return rates.Rate{Value: decimal.RequireFromString("58"), Date: date}, nil
}

func postExpense(h *Handler, owner uuid.UUID, body string) *httptest.ResponseRecorder {
	ctx := auth.WithTimezone(auth.WithUserID(context.Background(), owner), "Asia/Manila")
	req := httptest.NewRequest(http.MethodPost, "/api/budget/expenses", strings.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()
	h.Create(rec, req)
	return rec
}

func expenseBody(id, description string) string {
	return `{"id": "` + id + `", "amount": 10, "currency": "USD", "description": "` + description +
		`", "expense_date": "2026-11-20", "priority": "want", "status": "posted"}`
}

// The web picks the id (ADR-0004): a bad one is the client's mistake.
func TestCreate_RejectsAnIDThatIsNotAUsableUUID_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	owner := uuid.New()

	for _, bad := range []string{"not-a-uuid", "00000000-0000-0000-0000-000000000000"} {
		rec := postExpense(h, owner, expenseBody(bad, "lunch"))
		assert.Equal(t, http.StatusBadRequest, rec.Code, bad)
	}
	var count int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM expenses WHERE user_id = $1`, owner).Scan(&count))
	assert.Equal(t, 0, count)
}

// A create with the web's id keeps it; a resend of it answers 200 with the
// record as first saved, and fetches no new rate.
func TestCreate_ResendWithTheSameIDReturnsTheRecordUnchanged_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	provider := &countingRates{}
	h := NewHandler(NewServiceWithRates(db.New(pool), provider))
	owner, id := uuid.New(), uuid.New()

	first := postExpense(h, owner, expenseBody(id.String(), "lunch"))
	require.Equal(t, http.StatusCreated, first.Code, first.Body.String())
	var created db.Expense
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &created))
	assert.Equal(t, id, created.ID)
	callsAfterCreate := provider.calls

	resend := postExpense(h, owner, expenseBody(id.String(), "changed on resend"))
	require.Equal(t, http.StatusOK, resend.Code, resend.Body.String())
	var again db.Expense
	require.NoError(t, json.Unmarshal(resend.Body.Bytes(), &again))
	assert.Equal(t, id, again.ID)
	assert.Equal(t, "lunch", again.Description)
	assert.Equal(t, callsAfterCreate, provider.calls, "a resend fetches no rate")

	var count int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM expenses WHERE user_id = $1`, owner).Scan(&count))
	assert.Equal(t, 1, count)
}

// Another owner's id is a plain 409 that says nothing about their record,
// and leaves it as it was.
func TestCreate_AnotherOwnersIDIsAConflict_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	them, me, id := uuid.New(), uuid.New(), uuid.New()

	require.Equal(t, http.StatusCreated, postExpense(h, them, expenseBody(id.String(), "their secret dinner")).Code)

	rec := postExpense(h, me, expenseBody(id.String(), "mine"))
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.NotContains(t, rec.Body.String(), "secret")
	assert.NotContains(t, rec.Body.String(), them.String())

	var owner uuid.UUID
	var description string
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT user_id, description FROM expenses WHERE id = $1`, id).Scan(&owner, &description))
	assert.Equal(t, them, owner)
	assert.Equal(t, "their secret dinner", description)
}

// With the rate provider down, a create with the web's id still writes
// nothing (ADR-0003); the web's retry then saves it.
func TestCreate_WithIDAndNoRateWritesNothing_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	provider := &countingRates{down: true}
	h := NewHandler(NewServiceWithRates(db.New(pool), provider))
	owner, id := uuid.New(), uuid.New()

	rec := postExpense(h, owner, expenseBody(id.String(), "lunch"))
	assert.Equal(t, http.StatusBadGateway, rec.Code)
	var count int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM expenses WHERE id = $1`, id).Scan(&count))
	assert.Equal(t, 0, count)

	provider.down = false
	assert.Equal(t, http.StatusCreated, postExpense(h, owner, expenseBody(id.String(), "lunch")).Code)
}

// Resends racing each other make one record: one answer is 201, the rest 200.
func TestCreate_ConcurrentResendsMakeOneRecord_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	owner, id := uuid.New(), uuid.New()

	const n = 8
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = postExpense(h, owner, expenseBody(id.String(), "lunch")).Code
		}()
	}
	wg.Wait()

	created := 0
	for _, c := range codes {
		require.Contains(t, []int{http.StatusCreated, http.StatusOK}, c)
		if c == http.StatusCreated {
			created++
		}
	}
	assert.Equal(t, 1, created)
	var count int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM expenses WHERE id = $1`, id).Scan(&count))
	assert.Equal(t, 1, count)
}

// Without an id the service picks one, as before.
func TestCreate_WithoutIDPicksOne_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	rec := postExpense(h, uuid.New(), `{"amount": 10, "currency": "PHP", "description": "x", "expense_date": "2026-11-20", "priority": "want", "status": "posted"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var created db.Expense
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	assert.NotEqual(t, uuid.Nil, created.ID)
}
