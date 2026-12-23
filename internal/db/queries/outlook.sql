-- The outlook (coregateway#242): what the budget says about the days ahead.

-- name: ListOutlookExpenses :many
-- Every counted expense through until, at the owner's cost, for the daily
-- series, trips and categories.
SELECT e.id, e.expense_date, oc.owner_amount_php, e.description,
       (e.source_rule_id IS NOT NULL)::boolean AS from_rule,
       COALESCE(c.name, '')::text AS category
FROM expenses e
JOIN expense_owner_costs oc ON oc.expense_id = e.id
LEFT JOIN expense_categories c ON c.id = e.category_id
WHERE e.user_id = @user_id
  AND e.status != 'skipped'
  AND e.expense_date <= @until::date
ORDER BY e.expense_date, e.created_at, e.id;

-- name: ListOutlookIncomes :many
-- Incomes from a date through until, less the reimbursements that paid a
-- share: those are in the expense's cost already.
SELECT i.id, i.date, i.amount_php, COALESCE(i.description, '')::text AS description, i.category_id
FROM incomes i
WHERE i.user_id = @user_id
  AND i.status != 'skipped'
  AND i.date BETWEEN @from_date::date AND @until::date
  AND NOT EXISTS (SELECT 1 FROM expense_shares s WHERE s.income_id = i.id)
ORDER BY i.date, i.created_at, i.id;

-- name: ListUnpaidShares :many
SELECT s.id, s.expense_id, s.name, ROUND(s.amount * e.exchange_rate, 2)::numeric AS amount_php, e.expense_date, e.description
FROM expense_shares s
JOIN expenses e ON e.id = s.expense_id
WHERE e.user_id = @user_id AND s.income_id IS NULL AND e.status != 'skipped'
ORDER BY e.expense_date, s.created_at, s.id;

-- name: GetMoneyPlan :one
SELECT * FROM money_plans WHERE user_id = @user_id;

-- name: SaveMoneyPlan :exec
INSERT INTO money_plans (user_id, savings, investments, everyday_pct, savings_pct, invest_pct, fun_pct)
VALUES (@user_id, @savings, @investments, sqlc.narg(everyday_pct), sqlc.narg(savings_pct), sqlc.narg(invest_pct), sqlc.narg(fun_pct))
ON CONFLICT (user_id) DO UPDATE
SET savings = EXCLUDED.savings, investments = EXCLUDED.investments, everyday_pct = EXCLUDED.everyday_pct,
    savings_pct = EXCLUDED.savings_pct, invest_pct = EXCLUDED.invest_pct, fun_pct = EXCLUDED.fun_pct, updated_at = now();

-- name: AddToMoneyPlan :exec
INSERT INTO money_plans (user_id, savings, investments) VALUES (@user_id, @savings, @investments)
ON CONFLICT (user_id) DO UPDATE
SET savings = money_plans.savings + EXCLUDED.savings, investments = money_plans.investments + EXCLUDED.investments, updated_at = now();

-- name: ListTrips :many
SELECT * FROM trips WHERE user_id = @user_id ORDER BY start_date DESC, id DESC;

-- name: ListTripExpenses :many
SELECT te.* FROM trip_expenses te JOIN trips t ON t.id = te.trip_id WHERE t.user_id = @user_id;

-- name: CreateTrip :one
INSERT INTO trips (user_id, name, start_date, end_date, budget)
VALUES (@user_id, @name, @start_date, @end_date, @budget) RETURNING *;

-- name: UpdateTrip :one
UPDATE trips SET name = @name, start_date = @start_date, end_date = @end_date, budget = @budget
WHERE id = @id AND user_id = @user_id RETURNING *;

-- name: DeleteTrip :execrows
DELETE FROM trips WHERE id = @id AND user_id = @user_id;

-- name: SetTripExpense :execrows
-- Only where the trip and the expense are both the owner's.
INSERT INTO trip_expenses (trip_id, expense_id, included)
SELECT t.id, e.id, @included::boolean FROM trips t JOIN expenses e ON e.user_id = t.user_id
WHERE t.id = @trip_id AND e.id = @expense_id AND t.user_id = @user_id
ON CONFLICT (trip_id, expense_id) DO UPDATE SET included = EXCLUDED.included;

-- name: ListNudgeDismissals :many
SELECT key FROM nudge_dismissals WHERE user_id = @user_id;

-- name: DismissNudge :execrows
INSERT INTO nudge_dismissals (user_id, key) VALUES (@user_id, @key) ON CONFLICT DO NOTHING;
