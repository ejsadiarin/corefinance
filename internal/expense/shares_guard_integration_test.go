package expense

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ejsadiarin/corefinance/internal/category"
	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/helper"
	"github.com/ejsadiarin/corefinance/internal/income"
	"github.com/ejsadiarin/corefinance/internal/rates"
	"github.com/ejsadiarin/corefinance/internal/testutil"
)

// paidDinner is a ₱100 dinner with Sam's ₱60 share marked paid, and the id
// of the reimbursement income that paid it.
func paidDinner(t *testing.T, h *Handler, owner uuid.UUID) (ExpenseView, uuid.UUID) {
	t.Helper()
	id := uuid.New()
	created := sendExpense(h, http.MethodPost, "/api/budget/expenses", expenseWithSharesBody(id.String(), 100,
		`[{"name":"Sam","amount":60}]`), owner)
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	v := decodeExpenseView(t, created)
	paid := sendExpense(h, http.MethodPut, "/api/budget/expenses/"+id.String()+"/shares/"+v.Shares[0].ID.String()+"/paid",
		`{"paid":true,"date":"2026-11-21"}`, owner)
	require.Equal(t, http.StatusOK, paid.Code, paid.Body.String())
	p := decodeExpenseView(t, paid)
	require.NotNil(t, p.Shares[0].IncomeID)
	return p, *p.Shares[0].IncomeID
}

func requireConflictNaming(t *testing.T, err error, name string) {
	t.Helper()
	var clientErr *helper.ClientError
	require.True(t, errors.As(err, &clientErr), "want a refusal, got %v", err)
	assert.Equal(t, http.StatusConflict, clientErr.Status)
	assert.Contains(t, clientErr.Message, name)
}

// The reimbursement that pays a share can't be re-filed, resized, skipped or
// deleted from the incomes side: the reports would count it twice or net
// money that never arrived. Its date and text stay editable.
func TestIncomeThatPaysAShare_RefusesChangesToItsMoney_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithTransactions(db.New(pool), pool, rates.PHPOnly{}))
	incomes := income.NewService(db.New(pool))
	ctx := context.Background()
	owner := uuid.New()
	_, incomeID := paidDinner(t, h, owner)

	edit := func(change func(*income.UpdateRequest)) error {
		req := income.UpdateRequest{
			CategoryID: ptr(category.Reimbursement.String()), Amount: 60, Currency: "PHP",
			Description: "Sam: reimbursement for dinner", Date: "2026-11-21", Priority: "want", Status: "posted",
		}
		change(&req)
		_, err := incomes.Update(ctx, incomeID, owner, req)
		return err
	}

	requireConflictNaming(t, edit(func(r *income.UpdateRequest) { r.CategoryID = ptr(category.IncomeOther.String()) }), "Sam")
	requireConflictNaming(t, edit(func(r *income.UpdateRequest) { r.Amount = 40 }), "Sam")
	requireConflictNaming(t, edit(func(r *income.UpdateRequest) { r.Status = "skipped" }), "Sam")
	requireConflictNaming(t, incomes.Skip(ctx, incomeID, owner), "Sam")
	requireConflictNaming(t, incomes.Delete(ctx, incomeID, owner), "Sam")

	require.NoError(t, edit(func(r *income.UpdateRequest) { r.Date = "2026-11-22"; r.Description = "Sam paid by GCash" }))

	var status string
	var linked int
	require.NoError(t, pool.QueryRow(ctx, `SELECT status FROM incomes WHERE id = $1`, incomeID).Scan(&status))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM expense_shares WHERE income_id = $1`, incomeID).Scan(&linked))
	assert.Equal(t, "posted", status)
	assert.Equal(t, 1, linked)
}

// An income that pays no share is edited and deleted as before.
func TestIncomeThatPaysNoShare_IsUnaffected_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	incomes := income.NewService(db.New(pool))
	ctx := context.Background()
	owner := uuid.New()
	created, _, err := incomes.Create(ctx, owner, income.CreateRequest{
		CategoryID: ptr(category.Reimbursement.String()), Amount: 60, Currency: "PHP",
		Description: "Sam paid me back", Date: "2026-11-21", Priority: "want", Status: "posted",
	})
	require.NoError(t, err)
	require.NoError(t, incomes.Skip(ctx, created.ID, owner))
	require.NoError(t, incomes.Delete(ctx, created.ID, owner))
}

// A write that carries only the shares still saves the record: the shares'
// edit time is kept, so an older edit replayed later can't drop them, and
// the entry counts as edited by the owner.
func TestUpdate_SharesOnlyEditIsKept_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithTransactions(db.New(pool), pool, rates.PHPOnly{}))
	ctx := context.Background()
	owner, id := uuid.New(), uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	create := strings.Replace(expenseWithSharesBody(id.String(), 100, `[]`), `{`,
		`{"edited_at":"`+now.Add(-time.Hour).Format(time.RFC3339)+`",`, 1)
	require.Equal(t, http.StatusCreated, sendExpense(h, http.MethodPost, "/api/budget/expenses", create, owner).Code)
	_, err := pool.Exec(ctx, `UPDATE expenses SET user_edited_at = NULL WHERE id = $1`, id)
	require.NoError(t, err)

	added := sendExpense(h, http.MethodPut, "/api/budget/expenses/"+id.String(),
		`{"edited_at":"`+now.Format(time.RFC3339)+`","shares":[{"name":"Sam","amount":40}]}`, owner)
	require.Equal(t, http.StatusOK, added.Code, added.Body.String())

	var edited bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT user_edited_at IS NOT NULL AND field_edited_at ? 'shares' FROM expenses WHERE id = $1`, id).Scan(&edited))
	assert.True(t, edited, "the shares edit is recorded on the expense")

	// An edit made on another device a minute earlier, carrying the shares
	// as it saw them (none), arrives late: its shares lose.
	stale := sendExpense(h, http.MethodPut, "/api/budget/expenses/"+id.String(),
		`{"edited_at":"`+now.Add(-time.Minute).Format(time.RFC3339)+`","description":"team dinner","shares":[]}`, owner)
	require.Equal(t, http.StatusOK, stale.Code, stale.Body.String())
	v := decodeExpenseView(t, stale)
	assert.Equal(t, "team dinner", v.Description)
	require.Len(t, v.Shares, 1)
	assert.Equal(t, "Sam", v.Shares[0].Name)
}

// An edit that reaches the expense while a payment is still being saved
// waits for it, then sees the share paid and refuses to drop it. Without the
// lock it read the share unpaid and deleted it, stranding the income.
func TestUpdate_WaitsForAPaymentInFlight_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithTransactions(db.New(pool), pool, rates.PHPOnly{}))
	ctx := context.Background()
	owner, id := uuid.New(), uuid.New()
	created := sendExpense(h, http.MethodPost, "/api/budget/expenses", expenseWithSharesBody(id.String(), 100,
		`[{"name":"Sam","amount":60}]`), owner)
	require.Equal(t, http.StatusCreated, created.Code)
	shareID := decodeExpenseView(t, created).Shares[0].ID

	// A payment holding the expense, as SetSharePaid does, not yet committed.
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx) //nolint:errcheck
	_, err = tx.Exec(ctx, `SELECT 1 FROM expenses WHERE id = $1 FOR UPDATE`, id)
	require.NoError(t, err)
	incomeID := uuid.New()
	_, err = tx.Exec(ctx, `INSERT INTO incomes (id, user_id, category_id, amount, currency, exchange_rate, amount_php, rate_date, description, date, priority, status)
		VALUES ($1, $2, $3, 60, 'PHP', 1, 60, '2026-11-21', 'Sam', '2026-11-21', 'want', 'posted')`, incomeID, owner, category.Reimbursement)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `UPDATE expense_shares SET income_id = $1 WHERE id = $2`, incomeID, shareID)
	require.NoError(t, err)

	done := make(chan int, 1)
	go func() {
		rec := sendExpense(h, http.MethodPut, "/api/budget/expenses/"+id.String(),
			`{"amount":100,"currency":"PHP","description":"dinner","expense_date":"2026-11-20","priority":"want","status":"posted","shares":[]}`, owner)
		done <- rec.Code
	}()
	select {
	case code := <-done:
		t.Fatalf("the edit finished (%d) while the payment held the expense", code)
	case <-time.After(300 * time.Millisecond):
	}
	require.NoError(t, tx.Commit(ctx))

	assert.Equal(t, http.StatusConflict, <-done)
	var linked int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM expense_shares WHERE id = $1 AND income_id = $2`, shareID, incomeID).Scan(&linked))
	assert.Equal(t, 1, linked)
}

func ptr[T any](v T) *T { return &v }
