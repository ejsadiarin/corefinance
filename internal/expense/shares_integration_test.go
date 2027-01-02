package expense

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ejsadiarin/corefinance/internal/auth"
	"github.com/ejsadiarin/corefinance/internal/category"
	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/materialize"
	"github.com/ejsadiarin/corefinance/internal/rates"
	"github.com/ejsadiarin/corefinance/internal/testutil"
)

func sendExpense(h *Handler, method, path, body string, owner uuid.UUID) *httptest.ResponseRecorder {
	ctx := auth.WithTimezone(auth.WithUserID(context.Background(), owner), "Asia/Manila")
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	// The handlers read route parameters from chi; a bare request has none.
	rctx := chi.NewRouteContext()
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) >= 4 {
		rctx.URLParams.Add("id", parts[3])
	}
	if len(parts) >= 6 && parts[4] == "shares" {
		rctx.URLParams.Add("share_id", parts[5])
	}
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	rec := httptest.NewRecorder()
	switch {
	case path == "/api/budget/expenses" && method == http.MethodPost:
		h.Create(rec, req)
	case strings.HasSuffix(path, "/paid"):
		h.SetSharePaid(rec, req)
	case strings.HasSuffix(path, "/skip"):
		h.Skip(rec, req)
	case method == http.MethodDelete:
		h.Delete(rec, req)
	case method == http.MethodPut:
		h.Update(rec, req)
	default:
		panic("unsupported request " + method + " " + path)
	}
	return rec
}

func decodeExpenseView(t *testing.T, rec *httptest.ResponseRecorder) ExpenseView {
	t.Helper()
	var v ExpenseView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &v), rec.Body.String())
	return v
}

func shareNamed(t *testing.T, v ExpenseView, name string) Share {
	t.Helper()
	for _, sh := range v.Shares {
		if sh.Name == name {
			return sh
		}
	}
	t.Fatalf("no share named %q in %+v", name, v.Shares)
	return Share{}
}

func expenseWithSharesBody(id string, amount float64, shares string) string {
	return `{"id":"` + id + `","amount":` + decimal.NewFromFloat(amount).String() + `,"currency":"PHP",
		"description":"dinner","expense_date":"2026-11-20","priority":"want","status":"posted","shares":` + shares + `}`
}

func TestCreate_WithSharesReturnsThemAndTheOwnersCost_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithTransactions(db.New(pool), pool, rates.PHPOnly{}))
	owner := uuid.New()
	sam, alex := uuid.New(), uuid.New()

	rec := sendExpense(h, http.MethodPost, "/api/budget/expenses", expenseWithSharesBody(uuid.NewString(), 100,
		`[{"id":"`+sam.String()+`","name":" Sam ","amount":60},{"id":"`+alex.String()+`","name":"Alex","amount":20}]`), owner)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	v := decodeExpenseView(t, rec)
	require.Len(t, v.Shares, 2)
	samShare := shareNamed(t, v, "Sam")
	assert.Equal(t, sam, samShare.ID)
	assert.False(t, samShare.Paid)
	assert.True(t, decimal.NewFromInt(80).Equal(v.StillOwed))
	assert.True(t, decimal.Zero.Equal(v.PaidBack))
	assert.True(t, decimal.NewFromInt(100).Equal(v.OwnerCost))

	var count int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM expense_shares WHERE expense_id = $1`, v.ID).Scan(&count))
	assert.Equal(t, 2, count)
}

func TestCreate_RefusesSharesThatAddUpToMoreThanTheExpense_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithTransactions(db.New(pool), pool, rates.PHPOnly{}))
	owner, id := uuid.New(), uuid.New()

	rec := sendExpense(h, http.MethodPost, "/api/budget/expenses", expenseWithSharesBody(id.String(), 100,
		`[{"name":"Sam","amount":80},{"name":"Alex","amount":30}]`), owner)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "more than")

	var count int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM expenses WHERE id = $1`, id).Scan(&count))
	assert.Zero(t, count)
}

func TestCreate_ResendDoesNotDuplicateShares_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithTransactions(db.New(pool), pool, rates.PHPOnly{}))
	owner, id := uuid.New(), uuid.New()
	body := expenseWithSharesBody(id.String(), 100, `[{"name":"Sam","amount":40}]`)

	require.Equal(t, http.StatusCreated, sendExpense(h, http.MethodPost, "/api/budget/expenses", body, owner).Code)
	resend := sendExpense(h, http.MethodPost, "/api/budget/expenses", body, owner)
	require.Equal(t, http.StatusOK, resend.Code, resend.Body.String())
	v := decodeExpenseView(t, resend)
	require.Len(t, v.Shares, 1)
	assert.True(t, decimal.NewFromInt(40).Equal(v.StillOwed))
}

func TestUpdate_ReplacesUnpaidSharesAndKeepsPaidOnes_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithTransactions(db.New(pool), pool, rates.PHPOnly{}))
	owner, id := uuid.New(), uuid.New()
	created := sendExpense(h, http.MethodPost, "/api/budget/expenses", expenseWithSharesBody(id.String(), 100,
		`[{"name":"Sam","amount":40},{"name":"Alex","amount":20}]`), owner)
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	v := decodeExpenseView(t, created)
	samID := shareNamed(t, v, "Sam").ID

	updated := sendExpense(h, http.MethodPut, "/api/budget/expenses/"+id.String(),
		`{"amount":100,"currency":"PHP","description":"dinner","expense_date":"2026-11-20","priority":"want","status":"posted",
		 "shares":[{"id":"`+samID.String()+`","name":"Sam","amount":50},{"name":"Kim","amount":10}]}`, owner)
	require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
	u := decodeExpenseView(t, updated)
	require.Len(t, u.Shares, 2)
	assert.Equal(t, samID, shareNamed(t, u, "Sam").ID)
	assert.True(t, decimal.NewFromInt(60).Equal(u.StillOwed))
}

func TestUpdate_RefusesToLoseAPaidShare_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithTransactions(db.New(pool), pool, rates.PHPOnly{}))
	owner, id := uuid.New(), uuid.New()
	created := sendExpense(h, http.MethodPost, "/api/budget/expenses", expenseWithSharesBody(id.String(), 100,
		`[{"name":"Sam","amount":40}]`), owner)
	require.Equal(t, http.StatusCreated, created.Code)
	v := decodeExpenseView(t, created)

	paid := sendExpense(h, http.MethodPut, "/api/budget/expenses/"+id.String()+"/shares/"+v.Shares[0].ID.String()+"/paid",
		`{"paid":true,"date":"2026-11-21"}`, owner)
	require.Equal(t, http.StatusOK, paid.Code, paid.Body.String())

	updated := sendExpense(h, http.MethodPut, "/api/budget/expenses/"+id.String(),
		`{"amount":100,"currency":"PHP","description":"dinner","expense_date":"2026-11-20","priority":"want","status":"posted","shares":[]}`, owner)
	assert.Equal(t, http.StatusConflict, updated.Code, updated.Body.String())
	assert.Contains(t, updated.Body.String(), "Sam")
}

func TestSetSharePaid_CreatesAndDeletesTheReimbursement_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithTransactions(db.New(pool), pool, rates.PHPOnly{}))
	owner, id := uuid.New(), uuid.New()
	created := sendExpense(h, http.MethodPost, "/api/budget/expenses", expenseWithSharesBody(id.String(), 100,
		`[{"name":"Sam","amount":60}]`), owner)
	require.Equal(t, http.StatusCreated, created.Code)
	v := decodeExpenseView(t, created)
	shareID := v.Shares[0].ID

	paid := sendExpense(h, http.MethodPut, "/api/budget/expenses/"+id.String()+"/shares/"+shareID.String()+"/paid",
		`{"paid":true,"date":"2026-11-21"}`, owner)
	require.Equal(t, http.StatusOK, paid.Code, paid.Body.String())
	p := decodeExpenseView(t, paid)
	require.Len(t, p.Shares, 1)
	assert.True(t, p.Shares[0].Paid)
	require.NotNil(t, p.Shares[0].IncomeID)
	assert.True(t, decimal.NewFromInt(60).Equal(p.PaidBack))
	assert.True(t, decimal.NewFromInt(40).Equal(p.OwnerCost))

	var income db.Income
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT * FROM incomes WHERE id = $1`, *p.Shares[0].IncomeID).Scan(
		&income.ID, &income.UserID, &income.CategoryID, &income.Amount, &income.Currency, &income.Description,
		&income.Notes, &income.Date, &income.Priority, &income.Status, &income.SourceRuleID, &income.CreatedAt,
		&income.UpdatedAt, &income.UserEditedAt, &income.Txid, &income.ExchangeRate, &income.AmountPhp,
		&income.RateDate, &income.OccurredAt, &income.FieldEditedAt, &income.OwnRate))
	assert.Equal(t, category.Reimbursement, uuid.UUID(income.CategoryID.Bytes))
	assert.True(t, decimal.NewFromInt(60).Equal(income.Amount))
	assert.Equal(t, "2026-11-21", income.Date.Time.Format("2006-01-02"))
	assert.Contains(t, income.Description, "Sam")
	assert.Contains(t, income.Description, "dinner")

	unpaid := sendExpense(h, http.MethodPut, "/api/budget/expenses/"+id.String()+"/shares/"+shareID.String()+"/paid",
		`{"paid":false}`, owner)
	require.Equal(t, http.StatusOK, unpaid.Code, unpaid.Body.String())
	u := decodeExpenseView(t, unpaid)
	assert.False(t, u.Shares[0].Paid)
	assert.Nil(t, u.Shares[0].IncomeID)
	var incomes int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM incomes WHERE id = $1`, *p.Shares[0].IncomeID).Scan(&incomes))
	assert.Zero(t, incomes)
}

func TestSetSharePaid_DateDefaultsToTodayInTheOwnersZone_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithTransactions(db.New(pool), pool, rates.PHPOnly{}))
	owner, id := uuid.New(), uuid.New()
	created := sendExpense(h, http.MethodPost, "/api/budget/expenses", expenseWithSharesBody(id.String(), 100,
		`[{"name":"Sam","amount":60}]`), owner)
	require.Equal(t, http.StatusCreated, created.Code)
	v := decodeExpenseView(t, created)

	before := time.Now()
	paid := sendExpense(h, http.MethodPut, "/api/budget/expenses/"+id.String()+"/shares/"+v.Shares[0].ID.String()+"/paid",
		`{"paid":true}`, owner)
	require.Equal(t, http.StatusOK, paid.Code, paid.Body.String())
	var date time.Time
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT date FROM incomes WHERE id = $1`, *decodeExpenseView(t, paid).Shares[0].IncomeID).Scan(&date))
	loc := materialize.LoadZone("Asia/Manila")
	assert.Equal(t, materialize.DateIn(before, loc).Format("2006-01-02"), date.Format("2006-01-02"))
}

func TestDeleteAndSkip_AreBlockedWhileAShareIsPaid_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithTransactions(db.New(pool), pool, rates.PHPOnly{}))
	owner, id := uuid.New(), uuid.New()
	created := sendExpense(h, http.MethodPost, "/api/budget/expenses", expenseWithSharesBody(id.String(), 100,
		`[{"name":"Sam","amount":60},{"name":"Alex","amount":10}]`), owner)
	require.Equal(t, http.StatusCreated, created.Code)
	v := decodeExpenseView(t, created)
	samShare := shareNamed(t, v, "Sam")
	paid := sendExpense(h, http.MethodPut, "/api/budget/expenses/"+id.String()+"/shares/"+samShare.ID.String()+"/paid",
		`{"paid":true,"date":"2026-11-21"}`, owner)
	require.Equal(t, http.StatusOK, paid.Code, paid.Body.String())

	del := sendExpense(h, http.MethodDelete, "/api/budget/expenses/"+id.String(), ``, owner)
	assert.Equal(t, http.StatusConflict, del.Code, del.Body.String())
	assert.Contains(t, del.Body.String(), "Sam")
	assert.Contains(t, del.Body.String(), "marked paid")

	skip := sendExpense(h, http.MethodPost, "/api/budget/expenses/skip", `{"id":"`+id.String()+`"}`, owner)
	assert.Equal(t, http.StatusConflict, skip.Code, skip.Body.String())
	assert.Contains(t, skip.Body.String(), "Sam")

	// The web skips by saving status "skipped" on the record, not through
	// /expenses/skip; that path is blocked too.
	skipUpdate := sendExpense(h, http.MethodPut, "/api/budget/expenses/"+id.String(),
		`{"amount":100,"currency":"PHP","description":"dinner","expense_date":"2026-11-20","priority":"want","status":"skipped"}`, owner)
	assert.Equal(t, http.StatusConflict, skipUpdate.Code, skipUpdate.Body.String())
	assert.Contains(t, skipUpdate.Body.String(), "Sam")

	// Unmark, and the delete goes through; the unpaid share goes with it.
	unpaid := sendExpense(h, http.MethodPut, "/api/budget/expenses/"+id.String()+"/shares/"+samShare.ID.String()+"/paid",
		`{"paid":false}`, owner)
	require.Equal(t, http.StatusOK, unpaid.Code)
	del = sendExpense(h, http.MethodDelete, "/api/budget/expenses/"+id.String(), ``, owner)
	assert.Equal(t, http.StatusNoContent, del.Code, del.Body.String())
	var shares int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM expense_shares WHERE expense_id = $1`, id).Scan(&shares))
	assert.Zero(t, shares)
}

func TestGetAndList_IncludeShares_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithTransactions(db.New(pool), pool, rates.PHPOnly{}))
	owner, id := uuid.New(), uuid.New()
	require.Equal(t, http.StatusCreated, sendExpense(h, http.MethodPost, "/api/budget/expenses",
		expenseWithSharesBody(id.String(), 100, `[{"name":"Sam","amount":40}]`), owner).Code)

	ctx := auth.WithUserID(context.Background(), owner)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", id.String())
	ctx = context.WithValue(ctx, chi.RouteCtxKey, rctx)
	rec := httptest.NewRecorder()
	h.Get(rec, httptest.NewRequest(http.MethodGet, "/api/budget/expenses/"+id.String(), nil).WithContext(ctx))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	got := decodeExpenseView(t, rec)
	require.Len(t, got.Shares, 1)
	assert.Equal(t, "Sam", got.Shares[0].Name)

	rec = httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/budget/expenses", nil).WithContext(ctx))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var list []ExpenseView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	require.Len(t, list, 1)
	require.Len(t, list[0].Shares, 1)
}
