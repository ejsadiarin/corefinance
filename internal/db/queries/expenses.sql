-- name: CreateExpense :one
INSERT INTO expenses (user_id, category_id, amount, currency, exchange_rate, amount_php, rate_date, description, notes, expense_date, priority, status, is_debt, source_rule_id, occurred_at, field_edited_at, own_rate)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, COALESCE(sqlc.narg(field_edited_at)::jsonb, '{}'::jsonb), @own_rate)
RETURNING *;

-- name: CreateExpenseWithID :one
-- A create with the web's id (ADR-0004). An id already taken inserts
-- nothing and returns no row; the caller reads it back scoped to the owner
-- to tell a resend from another owner's id.
INSERT INTO expenses (id, user_id, category_id, amount, currency, exchange_rate, amount_php, rate_date, description, notes, expense_date, priority, status, is_debt, source_rule_id, occurred_at, field_edited_at, own_rate)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, COALESCE(sqlc.narg(field_edited_at)::jsonb, '{}'::jsonb), @own_rate)
ON CONFLICT (id) DO NOTHING
RETURNING *;

-- name: GetOwnExpense :one
SELECT * FROM expenses
WHERE id = $1 AND user_id = $2;

-- name: GetOwnExpenseForUpdate :one
-- Locks the expense while a write settles its shares, so a payment and a
-- delete/skip cannot cross.
SELECT * FROM expenses
WHERE id = $1 AND user_id = $2
FOR UPDATE;

-- name: GetExpense :one
SELECT e.*, ec.name AS category_name, ec.color AS category_color, ec.icon AS category_icon
FROM expenses e
LEFT JOIN expense_categories ec ON e.category_id = ec.id
WHERE e.id = $1 AND e.user_id = $2;

-- name: ListExpenses :many
SELECT e.*, ec.name AS category_name, ec.color AS category_color, ec.icon AS category_icon
FROM expenses e
LEFT JOIN expense_categories ec ON e.category_id = ec.id
WHERE e.user_id = @user_id
  AND (@start_date::date IS NULL OR e.expense_date >= @start_date)
  AND (@end_date::date IS NULL OR e.expense_date <= @end_date)
  AND ('00000000-0000-0000-0000-000000000000' = @category_id::uuid OR e.category_id = @category_id)
  AND ('' = @priority OR e.priority = @priority)
  AND ('' = @status OR e.status = @status)
ORDER BY e.expense_date DESC, e.occurred_at DESC NULLS LAST, e.created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: SearchExpenses :many
SELECT e.*, ec.name AS category_name, ec.color AS category_color, ec.icon AS category_icon
FROM expenses e
LEFT JOIN expense_categories ec ON e.category_id = ec.id
WHERE e.user_id = @user_id
  AND (e.description ILIKE '%' || @query || '%' OR e.notes ILIKE '%' || @query || '%')
ORDER BY e.expense_date DESC, e.occurred_at DESC NULLS LAST, e.created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: UpdateExpense :one
-- Applies a merged edit (ADR-0004) only if the record is still as the
-- merge read it: the same edit times, and no other write since (every
-- writer stamps updated_at, the worker's skips too). No row means it
-- moved or is gone.
UPDATE expenses
SET category_id = @category_id, amount = @amount, currency = @currency,
    exchange_rate = @exchange_rate, amount_php = @amount_php, rate_date = @rate_date, own_rate = @own_rate,
    description = @description, notes = @notes, expense_date = @expense_date,
    priority = @priority, status = @status,
    is_debt = @is_debt, source_rule_id = @source_rule_id, occurred_at = @occurred_at,
    updated_at = now(), user_edited_at = now(),
    field_edited_at = @field_edited_at
WHERE id = @id AND user_id = @user_id
  AND field_edited_at = @read_field_edited_at
  AND updated_at IS NOT DISTINCT FROM @read_updated_at
RETURNING *;

-- name: DeleteExpense :exec
DELETE FROM expenses
WHERE id = $1 AND user_id = $2;

-- name: SkipExpense :exec
-- A status edit made at @edited_at, the service's clock like every other
-- edit time (ADR-0004).
UPDATE expenses
SET status = 'skipped', updated_at = now(), user_edited_at = now(),
    field_edited_at = field_edited_at || jsonb_build_object('status', @edited_at::timestamptz)
WHERE id = @id AND user_id = @user_id;

-- name: CheckSkippedExpense :one
SELECT EXISTS (
    SELECT 1 FROM expenses
    WHERE user_id = $1
      AND expense_date >= $2
      AND expense_date <= $3
      AND status = 'skipped'
) AS is_skipped;

-- name: GetExpenseStatsByCategory :many
SELECT
    ec.id AS category_id,
    ec.name AS category_name,
    ec.color AS category_color,
    COUNT(e.id) AS expense_count,
    COALESCE(SUM(oc.owner_amount_php), 0)::numeric AS total_amount
FROM expense_categories ec
LEFT JOIN expenses e ON ec.id = e.category_id
    AND e.user_id = @user_id
    AND (@start_date::date IS NULL OR e.expense_date >= @start_date)
    AND (@end_date::date IS NULL OR e.expense_date <= @end_date)
    AND e.status != 'skipped'
LEFT JOIN expense_owner_costs oc ON oc.expense_id = e.id
WHERE ec.user_id IS NULL AND ec.is_active = true
GROUP BY ec.id, ec.name, ec.color
ORDER BY total_amount DESC;

-- name: GetTotalExpensesByDateRange :one
SELECT COALESCE(SUM(oc.owner_amount_php), 0)::numeric AS total
FROM expenses e
JOIN expense_owner_costs oc ON oc.expense_id = e.id
WHERE e.user_id = $1
  AND e.expense_date >= $2
  AND e.expense_date <= $3
  AND e.status != 'skipped';

-- name: ListAllExpensesByUser :many
SELECT * FROM expenses
WHERE user_id = $1
ORDER BY expense_date DESC, occurred_at DESC NULLS LAST, created_at DESC;

-- name: ListExpensesByIDs :many
-- The caller's expenses among the given ids; ids that don't exist or
-- belong to someone else are simply absent.
SELECT e.*, ec.name AS category_name, ec.color AS category_color, ec.icon AS category_icon
FROM expenses e
LEFT JOIN expense_categories ec ON e.category_id = ec.id
WHERE e.user_id = @user_id AND e.id = ANY(@ids::uuid[])
ORDER BY e.expense_date DESC, e.occurred_at DESC NULLS LAST, e.created_at DESC;
