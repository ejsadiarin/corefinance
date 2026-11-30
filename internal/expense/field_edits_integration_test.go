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

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ejsadiarin/corefinance/internal/auth"
	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/testutil"
)

// Device edit times, all in the past so the cap at now leaves them alone.
const (
	t0 = "2026-11-01T10:00:00Z"
	t1 = "2026-11-01T11:00:00Z"
	t2 = "2026-11-01T12:00:00Z"
)

func putExpense(h *Handler, owner, id uuid.UUID, body string) *httptest.ResponseRecorder {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", id.String())
	ctx := context.WithValue(auth.WithTimezone(auth.WithUserID(context.Background(), owner), "Asia/Manila"), chi.RouteCtxKey, rctx)
	req := httptest.NewRequest(http.MethodPut, "/api/budget/expenses/"+id.String(), strings.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()
	h.Update(rec, req)
	return rec
}

func decodeExpense(t *testing.T, rec *httptest.ResponseRecorder) db.Expense {
	t.Helper()
	var e db.Expense
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &e), rec.Body.String())
	return e
}

// seedAt creates a PHP expense the way the web does, made at t0.
func seedAt(t *testing.T, h *Handler, owner uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	rec := postExpense(h, owner, `{"id": "`+id.String()+`", "edited_at": "`+t0+`", "amount": 100, "currency": "PHP",
		"description": "lunch", "notes": "with team", "expense_date": "2026-11-20", "time": "12:30",
		"priority": "want", "status": "posted"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	return id
}

// Two devices change different fields; the older edit arrives last. Both
// changes stay, and the fields neither carried are untouched.
func TestUpdate_OutOfOrderEditsToDifferentFieldsBothApply_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	owner := uuid.New()
	id := seedAt(t, h, owner)

	laptop := putExpense(h, owner, id, `{"edited_at": "`+t2+`", "amount": 120}`)
	require.Equal(t, http.StatusOK, laptop.Code, laptop.Body.String())

	phone := putExpense(h, owner, id, `{"edited_at": "`+t1+`", "description": "team lunch"}`)
	require.Equal(t, http.StatusOK, phone.Code, phone.Body.String())

	got := decodeExpense(t, phone)
	assert.True(t, decimal.NewFromInt(120).Equal(got.Amount), got.Amount.String())
	assert.True(t, decimal.NewFromInt(120).Equal(got.AmountPhp))
	assert.Equal(t, "team lunch", got.Description)
	assert.Equal(t, "with team", got.Notes.String)
	assert.Equal(t, "2026-11-20", got.ExpenseDate.Time.Format("2006-01-02"))
	require.True(t, got.OccurredAt.Valid, "time not carried, so kept")
	assert.Equal(t, time.Date(2026, 11, 20, 4, 30, 0, 0, time.UTC), got.OccurredAt.Time.UTC())
	assert.True(t, got.UserEditedAt.Valid)
}

// An older edit to a field a newer edit already changed is ignored; an
// equal one applies.
func TestUpdate_OlderEditToAFieldIsIgnored_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	owner := uuid.New()
	id := seedAt(t, h, owner)

	require.Equal(t, http.StatusOK, putExpense(h, owner, id, `{"edited_at": "`+t2+`", "amount": 120}`).Code)

	stale := putExpense(h, owner, id, `{"edited_at": "`+t1+`", "amount": 90, "notes": null}`)
	require.Equal(t, http.StatusOK, stale.Code, stale.Body.String())
	got := decodeExpense(t, stale)
	assert.True(t, decimal.NewFromInt(120).Equal(got.Amount), "older amount loses")
	assert.False(t, got.Notes.Valid, "notes were last edited at t0, so the t1 clear wins")

	tie := putExpense(h, owner, id, `{"edited_at": "`+t2+`", "amount": 130}`)
	require.Equal(t, http.StatusOK, tie.Code)
	assert.True(t, decimal.NewFromInt(130).Equal(decodeExpense(t, tie).Amount), "an equal edit time applies")
}

// A device clock ahead of the service's is capped at now, so it can't
// shut out every later edit.
func TestUpdate_FutureEditTimeIsCappedAtNow_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	owner := uuid.New()
	id := seedAt(t, h, owner)

	future := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	require.Equal(t, http.StatusOK, putExpense(h, owner, id, `{"edited_at": "`+future+`", "amount": 120}`).Code)

	later := time.Now().Add(time.Second).UTC().Format(time.RFC3339Nano)
	time.Sleep(1100 * time.Millisecond)
	rec := putExpense(h, owner, id, `{"edited_at": "`+later+`", "amount": 140}`)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, decimal.NewFromInt(140).Equal(decodeExpense(t, rec).Amount))
}

// A write without edit times (scripts, older clients) is a whole-record
// edit made now: it wins every field, and an omitted time or note clears it
// as before.
func TestUpdate_WithoutEditTimeIsAFullEditMadeNow_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	owner := uuid.New()
	id := seedAt(t, h, owner)
	require.Equal(t, http.StatusOK, putExpense(h, owner, id, `{"edited_at": "`+t2+`", "amount": 120}`).Code)

	rec := putExpense(h, owner, id, `{"amount": 80, "currency": "PHP", "description": "dinner",
		"expense_date": "2026-11-21", "priority": "need", "status": "posted"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	got := decodeExpense(t, rec)
	assert.True(t, decimal.NewFromInt(80).Equal(got.Amount))
	assert.Equal(t, "dinner", got.Description)
	assert.False(t, got.Notes.Valid)
	assert.False(t, got.OccurredAt.Valid)

	// It also rejects a partial body as before: the date is required.
	assert.Equal(t, http.StatusBadRequest, putExpense(h, owner, id, `{"description": "x"}`).Code)
}

// The conversion follows the fields that win (ADR-0003): a winning
// currency change fetches a rate, a losing one keeps the stored rate.
func TestUpdate_ConversionFollowsTheWinningFields_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	provider := &countingRates{}
	h := NewHandler(NewServiceWithRates(db.New(pool), provider))
	owner := uuid.New()
	id := seedAt(t, h, owner)

	usd := putExpense(h, owner, id, `{"edited_at": "`+t2+`", "currency": "USD"}`)
	require.Equal(t, http.StatusOK, usd.Code, usd.Body.String())
	got := decodeExpense(t, usd)
	assert.Equal(t, "USD", got.Currency)
	assert.True(t, decimal.RequireFromString("5800").Equal(got.AmountPhp), got.AmountPhp.String())
	calls := provider.calls

	stale := putExpense(h, owner, id, `{"edited_at": "`+t1+`", "currency": "PHP", "amount": 50}`)
	require.Equal(t, http.StatusOK, stale.Code, stale.Body.String())
	got = decodeExpense(t, stale)
	assert.Equal(t, "USD", got.Currency, "older currency change loses")
	assert.True(t, decimal.RequireFromString("58").Equal(got.ExchangeRate))
	assert.True(t, decimal.RequireFromString("2900").Equal(got.AmountPhp), "amount won, at the stored rate")
	assert.Equal(t, calls, provider.calls, "no new rate for an amount-only win")
}

// A winning date with no time carried keeps the record's wall-clock time
// on the new day.
func TestUpdate_WinningDateKeepsTheTimeOfDay_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	owner := uuid.New()
	id := seedAt(t, h, owner)

	rec := putExpense(h, owner, id, `{"edited_at": "`+t1+`", "expense_date": "2026-11-22"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	got := decodeExpense(t, rec)
	assert.Equal(t, "2026-11-22", got.ExpenseDate.Time.Format("2006-01-02"))
	assert.Equal(t, time.Date(2026, 11, 22, 4, 30, 0, 0, time.UTC), got.OccurredAt.Time.UTC())
}

// A delete wins: an edit to a record that is gone is 404.
func TestUpdate_DeletedRecordIsNotFound_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	q := db.New(pool)
	h := NewHandler(NewServiceWithRates(q, &countingRates{}))
	owner := uuid.New()
	id := seedAt(t, h, owner)
	require.NoError(t, q.DeleteExpense(context.Background(), db.DeleteExpenseParams{ID: id, UserID: owner}))

	rec := putExpense(h, owner, id, `{"edited_at": "`+t1+`", "amount": 5}`)
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())

	// Another owner's record is just as gone.
	theirs := seedAt(t, h, uuid.New())
	assert.Equal(t, http.StatusNotFound, putExpense(h, owner, theirs, `{"edited_at": "`+t1+`", "amount": 5}`).Code)
}

// Skipping is a status edit made now: an older status edit can't undo it.
func TestSkip_IsAStatusEditMadeNow_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	svc := NewServiceWithRates(db.New(pool), &countingRates{})
	h := NewHandler(svc)
	owner := uuid.New()
	id := seedAt(t, h, owner)
	require.NoError(t, svc.Skip(context.Background(), id, owner))

	rec := putExpense(h, owner, id, `{"edited_at": "`+t1+`", "status": "posted"}`)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "skipped", decodeExpense(t, rec).Status)
}

func TestUpdate_RejectsBadEditTimesAndFields_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	owner := uuid.New()
	id := seedAt(t, h, owner)

	for _, body := range []string{
		`{"edited_at": "yesterday", "amount": 5}`,
		`{"edited_at": "` + t1 + `", "amount": -5}`,
		`{"edited_at": "` + t1 + `", "priority": "maybe"}`,
		`{"edited_at": "` + t1 + `", "expense_date": "20/11/2026"}`,
	} {
		assert.Equal(t, http.StatusBadRequest, putExpense(h, owner, id, body).Code, body)
	}
	assert.Equal(t, http.StatusBadRequest, postExpense(h, owner, `{"edited_at": "soon", "amount": 1, "currency": "PHP",
		"description": "x", "expense_date": "2026-11-20", "priority": "want", "status": "posted"}`).Code)
}

// Edits racing each other on different fields all land: a merge that loses
// the race reads the record again and merges onto it.
func TestUpdate_ConcurrentEditsToDifferentFieldsAllApply_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	owner := uuid.New()
	id := seedAt(t, h, owner)

	bodies := []string{
		`{"edited_at": "` + t1 + `", "amount": 120}`,
		`{"edited_at": "` + t1 + `", "description": "team lunch"}`,
		`{"edited_at": "` + t1 + `", "notes": "paid by card"}`,
		`{"edited_at": "` + t1 + `", "priority": "need"}`,
	}
	var wg sync.WaitGroup
	for _, b := range bodies {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.Equal(t, http.StatusOK, putExpense(h, owner, id, b).Code)
		}()
	}
	wg.Wait()

	got, err := db.New(pool).GetOwnExpense(context.Background(), db.GetOwnExpenseParams{ID: id, UserID: owner})
	require.NoError(t, err)
	assert.True(t, decimal.NewFromInt(120).Equal(got.Amount))
	assert.Equal(t, "team lunch", got.Description)
	assert.Equal(t, "paid by card", got.Notes.String)
	assert.Equal(t, "need", got.Priority)
}

// raceOnRead runs between once, right after the merge first reads the
// expense, as if another writer landed in between.
type raceOnRead struct {
	*db.Queries
	between func()
}

func (r *raceOnRead) GetOwnExpense(ctx context.Context, arg db.GetOwnExpenseParams) (db.Expense, error) {
	e, err := r.Queries.GetOwnExpense(ctx, arg)
	if r.between != nil {
		r.between()
		r.between = nil
	}
	return e, err
}

// GetOwnExpenseForUpdate is the read Update makes; the race lands after it
// the same way.
func (r *raceOnRead) GetOwnExpenseForUpdate(ctx context.Context, arg db.GetOwnExpenseForUpdateParams) (db.Expense, error) {
	e, err := r.Queries.GetOwnExpenseForUpdate(ctx, arg)
	if r.between != nil {
		r.between()
		r.between = nil
	}
	return e, err
}

// A rule's reconcile skipping the entry mid-merge is not undone by an
// edit that didn't carry the status.
func TestUpdate_DoesNotUndoAReconcileSkipThatLandsMidMerge_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	q := db.New(pool)
	owner := uuid.New()
	id := seedAt(t, NewHandler(NewServiceWithRates(q, &countingRates{})), owner)
	racer := &raceOnRead{Queries: q, between: func() {
		require.NoError(t, q.SkipExpenseEntries(context.Background(), db.SkipExpenseEntriesParams{UserID: owner, Ids: []uuid.UUID{id}}))
	}}
	h := NewHandler(NewServiceWithRates(racer, &countingRates{}))

	rec := putExpense(h, owner, id, `{"edited_at": "`+t1+`", "notes": "paid by card"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	got := decodeExpense(t, rec)
	assert.Equal(t, "skipped", got.Status)
	assert.Equal(t, "paid by card", got.Notes.String)
}

// An edit where every field loses changes nothing, not even the mark that
// the owner edited the record (ADR-0001).
func TestUpdate_AnEditThatWinsNothingWritesNothing_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	owner := uuid.New()
	id := uuid.New()
	require.Equal(t, http.StatusCreated, postExpense(h, owner, `{"id": "`+id.String()+`", "edited_at": "`+t2+`",
		"amount": 100, "currency": "PHP", "description": "lunch", "expense_date": "2026-11-20",
		"priority": "want", "status": "posted"}`).Code)

	rec := putExpense(h, owner, id, `{"edited_at": "`+t1+`", "amount": 90, "description": "old"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	got := decodeExpense(t, rec)
	assert.True(t, decimal.NewFromInt(100).Equal(got.Amount))
	assert.False(t, got.UserEditedAt.Valid)
}

// A blank currency keeps the stored one, so it is no currency edit and
// can't shut out a real one made earlier.
func TestUpdate_BlankCurrencyIsNoCurrencyEdit_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	owner := uuid.New()
	id := seedAt(t, h, owner)

	require.Equal(t, http.StatusOK, putExpense(h, owner, id, `{"edited_at": "`+t2+`", "currency": "", "amount": 120}`).Code)
	rec := putExpense(h, owner, id, `{"edited_at": "`+t1+`", "currency": "USD"}`)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "USD", decodeExpense(t, rec).Currency)
}

// Field names match as encoding/json matches them, case aside.
func TestUpdate_FieldNamesIgnoreCase_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	owner := uuid.New()
	id := seedAt(t, h, owner)

	rec := putExpense(h, owner, id, `{"edited_at": "`+t1+`", "Amount": 55}`)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, decimal.NewFromInt(55).Equal(decodeExpense(t, rec).Amount))
}
