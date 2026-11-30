-- Shares on an expense (#35): who owes what for a bill the owner fronted.
-- The write validates that they add up to no more than the expense; the
-- reads use expense_owner_costs.

-- name: ListExpenseShares :many
-- The shares of the owner's expenses among expense_ids, for the list and
-- detail responses.
SELECT s.*
FROM expense_shares s
JOIN expenses e ON e.id = s.expense_id
WHERE e.user_id = @user_id AND s.expense_id = ANY(@expense_ids::uuid[])
ORDER BY s.created_at, s.id;

-- name: ListExpenseSharesForExpense :many
SELECT s.*
FROM expense_shares s
JOIN expenses e ON e.id = s.expense_id
WHERE s.expense_id = @expense_id AND e.user_id = @user_id
ORDER BY s.created_at, s.id;

-- name: GetExpenseShare :one
SELECT s.*
FROM expense_shares s
JOIN expenses e ON e.id = s.expense_id
WHERE s.id = @id AND s.expense_id = @expense_id AND e.user_id = @user_id;

-- name: CreateExpenseShare :one
-- clock_timestamp, not now(): the shares one write adds keep the order they
-- were entered in, since they are listed by created_at.
INSERT INTO expense_shares (id, expense_id, name, amount, created_at)
VALUES (@id, @expense_id, @name, @amount, clock_timestamp())
RETURNING *;

-- name: UpdateExpenseShare :one
UPDATE expense_shares
SET name = @name, amount = @amount, updated_at = now()
WHERE id = @id AND expense_id = @expense_id
RETURNING *;

-- name: DeleteExpenseShare :exec
DELETE FROM expense_shares
WHERE id = @id AND expense_id = @expense_id;

-- name: SetExpenseShareIncome :one
UPDATE expense_shares
SET income_id = @income_id, updated_at = now()
WHERE id = @id AND expense_id = @expense_id
RETURNING *;

-- name: ListPaidExpenseShares :many
-- The paid shares that block deleting or skipping their expense; the error
-- names them, in the expense's currency.
SELECT s.*, e.currency
FROM expense_shares s
JOIN expenses e ON e.id = s.expense_id
WHERE s.expense_id = @expense_id AND e.user_id = @user_id AND s.income_id IS NOT NULL
ORDER BY s.created_at, s.id;

-- name: ListAllExpenseSharesByUser :many
SELECT s.*
FROM expense_shares s
JOIN expenses e ON e.id = s.expense_id
WHERE e.user_id = $1
ORDER BY s.expense_id, s.created_at, s.id;

-- name: ImportExpenseShare :execrows
INSERT INTO expense_shares (id, expense_id, name, amount, income_id, created_at)
VALUES (sqlc.arg(id), sqlc.arg(expense_id), sqlc.arg(name), sqlc.arg(amount), sqlc.narg(income_id),
        COALESCE(sqlc.narg(created_at)::timestamptz, now()))
ON CONFLICT DO NOTHING;

-- name: GetShareForIncome :one
-- The share a reimbursement income pays, if any: an income edit, skip or
-- delete that would change that money is refused while it is linked.
SELECT s.name, s.amount, e.currency
FROM expense_shares s
JOIN expenses e ON e.id = s.expense_id
WHERE s.income_id = @income_id AND e.user_id = @user_id;
