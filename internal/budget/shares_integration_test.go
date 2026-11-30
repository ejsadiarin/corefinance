package budget

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ejsadiarin/corefinance/internal/category"
	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/testutil"
)

func seedSharedExpense(t *testing.T, pool *pgxpool.Pool, owner uuid.UUID) (expenseID, paidShareID, unpaidShareID, incomeID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	food, _ := category.ByName(category.Expenses, "food")
	expenseID, paidShareID, unpaidShareID, incomeID = uuid.New(), uuid.New(), uuid.New(), uuid.New()
	_, err := pool.Exec(ctx, `INSERT INTO expenses
		(id, user_id, category_id, amount, currency, exchange_rate, amount_php, rate_date, description,
		 expense_date, priority, status)
		VALUES ($1, $2, $3, 3000, 'PHP', 1, 3000, '2026-11-10', 'dinner', '2026-11-10', 'want', 'posted')`,
		expenseID, owner, food.ID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO incomes
		(id, user_id, category_id, amount, currency, exchange_rate, amount_php, rate_date, description,
		 date, priority, status)
		VALUES ($1, $2, $3, 2000, 'PHP', 1, 2000, '2026-11-12', 'Sam paid back dinner', '2026-11-12', 'want', 'posted')`,
		incomeID, owner, category.Reimbursement)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO expense_shares (id, expense_id, name, amount, income_id)
		VALUES ($1, $2, 'Sam', 2000, $3), ($4, $2, 'Alex', 500, NULL)`,
		paidShareID, expenseID, incomeID, unpaidShareID)
	require.NoError(t, err)
	return
}

func TestBudgetPart_CarriesSharesAndTheirPaybacks_Integration(t *testing.T) {
	ctx := context.Background()
	pool := testutil.SetupTestDB(t)
	svc := NewServiceWithRates(db.New(pool), pool, importRates{})
	source, target := uuid.New(), uuid.New()
	expenseID, paidShareID, _, incomeID := seedSharedExpense(t, pool, source)

	part, err := svc.Export(ctx, source)
	require.NoError(t, err)
	require.Len(t, part.Data.Expenses, 1)
	require.Len(t, part.Data.Expenses[0].Shares, 2)
	var paidPart, unpaidPart *PartShare
	for i := range part.Data.Expenses[0].Shares {
		if part.Data.Expenses[0].Shares[i].Name == "Sam" {
			paidPart = &part.Data.Expenses[0].Shares[i]
		} else {
			unpaidPart = &part.Data.Expenses[0].Shares[i]
		}
	}
	require.NotNil(t, paidPart)
	require.NotNil(t, unpaidPart)
	assert.Equal(t, paidShareID, paidPart.ID)
	require.NotNil(t, paidPart.IncomeID)
	assert.Equal(t, incomeID, *paidPart.IncomeID)
	assert.Nil(t, unpaidPart.IncomeID)

	// The published schema accepts the shares too.
	file, err := json.Marshal(part)
	require.NoError(t, err)
	schemaFile, err := os.ReadFile("../../schemas/budget.v1.json")
	require.NoError(t, err)
	schemaDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaFile))
	require.NoError(t, err)
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	require.NoError(t, c.AddResource(PartSchema, schemaDoc))
	schema, err := c.Compile(PartSchema)
	require.NoError(t, err)
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(file))
	require.NoError(t, err)
	require.NoError(t, schema.Validate(inst))

	data, version := writeAndRead(t, part)
	res := importOK(t, svc, target, data, version)
	assert.Equal(t, ImportCount{Created: 2}, *res.Counts["shares"])

	var shares, paid int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*), count(income_id) FROM expense_shares s
		JOIN expenses e ON e.id = s.expense_id WHERE e.user_id = $1`, target).Scan(&shares, &paid))
	assert.Equal(t, 2, shares)
	assert.Equal(t, 1, paid)

	var linkedExpense, linkedIncome uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `SELECT s.expense_id, s.income_id FROM expense_shares s
		JOIN expenses e ON e.id = s.expense_id WHERE e.user_id = $1 AND s.income_id IS NOT NULL`, target).
		Scan(&linkedExpense, &linkedIncome))
	assert.Equal(t, DeriveID(target, expenseID), linkedExpense)
	assert.Equal(t, DeriveID(target, incomeID), linkedIncome)

	// Importing it again adds nothing and does not re-point the payment.
	again := importOK(t, svc, target, data, version)
	for entity, c := range again.Counts {
		assert.Zero(t, c.Created, entity)
	}
	var relinked uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `SELECT income_id FROM expense_shares WHERE id = $1`, DeriveID(target, paidShareID)).Scan(&relinked))
	assert.Equal(t, DeriveID(target, incomeID), relinked)
}

func TestBudgetPart_RefusesSharesThatAddUpToMoreThanTheExpense_Integration(t *testing.T) {
	ctx := context.Background()
	pool := testutil.SetupTestDB(t)
	svc := NewServiceWithRates(db.New(pool), pool, importRates{})
	owner := uuid.New()
	seedSharedExpense(t, pool, owner)

	part, err := svc.Export(ctx, owner)
	require.NoError(t, err)
	part.Data.Expenses[0].Shares[0].Amount = decimal.NewFromInt(9999)
	data, version := writeAndRead(t, part)
	res, err := svc.Import(ctx, uuid.New(), data, version, false)
	require.NoError(t, err)
	assert.Equal(t, StatusFailed, res.Status)
	require.NotEmpty(t, res.Errors)
	assert.Contains(t, res.Errors[0].Reason, "shares add up to more")
}

// A file whose paid shares point at an income that can't pay them — one
// that is no reimbursement, or one another share already has — imports
// those shares unpaid instead of failing.
func TestBudgetPart_ImportsAShareWithABadPaymentLinkAsUnpaid_Integration(t *testing.T) {
	ctx := context.Background()
	pool := testutil.SetupTestDB(t)
	svc := NewServiceWithRates(db.New(pool), pool, importRates{})
	owner := uuid.New()
	_, _, _, incomeID := seedSharedExpense(t, pool, owner)

	countPaid := func(user uuid.UUID) (shares, paid int) {
		t.Helper()
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*), count(income_id) FROM expense_shares s
			JOIN expenses e ON e.id = s.expense_id WHERE e.user_id = $1`, user).Scan(&shares, &paid))
		return
	}

	// Both shares claim Sam's payment.
	part, err := svc.Export(ctx, owner)
	require.NoError(t, err)
	for i := range part.Data.Expenses[0].Shares {
		part.Data.Expenses[0].Shares[i].IncomeID = &incomeID
	}
	data, version := writeAndRead(t, part)
	twice := uuid.New()
	importOK(t, svc, twice, data, version)
	shares, paid := countPaid(twice)
	assert.Equal(t, 2, shares)
	assert.Equal(t, 1, paid)

	// The payment is filed as salary, not a reimbursement.
	part, err = svc.Export(ctx, owner)
	require.NoError(t, err)
	salary := "salary"
	part.Data.Incomes[0].Category = &salary
	data, version = writeAndRead(t, part)
	notReimbursement := uuid.New()
	importOK(t, svc, notReimbursement, data, version)
	shares, paid = countPaid(notReimbursement)
	assert.Equal(t, 2, shares)
	assert.Zero(t, paid)
}
