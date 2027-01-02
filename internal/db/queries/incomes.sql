-- name: CreateIncome :one
INSERT INTO incomes (user_id, category_id, amount, currency, exchange_rate, amount_php, rate_date, description, notes, date, priority, status, source_rule_id, occurred_at, field_edited_at, own_rate)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, COALESCE(sqlc.narg(field_edited_at)::jsonb, '{}'::jsonb), @own_rate)
RETURNING *;

-- name: CreateIncomeWithID :one
-- A create with the web's id (ADR-0004). An id already taken inserts
-- nothing and returns no row; the caller reads it back scoped to the owner
-- to tell a resend from another owner's id.
INSERT INTO incomes (id, user_id, category_id, amount, currency, exchange_rate, amount_php, rate_date, description, notes, date, priority, status, source_rule_id, occurred_at, field_edited_at, own_rate)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, COALESCE(sqlc.narg(field_edited_at)::jsonb, '{}'::jsonb), @own_rate)
ON CONFLICT (id) DO NOTHING
RETURNING *;

-- name: GetOwnIncome :one
SELECT * FROM incomes
WHERE id = $1 AND user_id = $2;

-- name: GetIncome :one
SELECT i.*, ic.name AS category_name, ic.color AS category_color, ic.icon AS category_icon
FROM incomes i
LEFT JOIN income_categories ic ON i.category_id = ic.id
WHERE i.id = $1 AND i.user_id = $2;

-- name: ListIncomes :many
SELECT i.*, ic.name AS category_name, ic.color AS category_color, ic.icon AS category_icon
FROM incomes i
LEFT JOIN income_categories ic ON i.category_id = ic.id
WHERE i.user_id = @user_id
  AND (@start_date::date IS NULL OR i.date >= @start_date)
  AND (@end_date::date IS NULL OR i.date <= @end_date)
  AND ('00000000-0000-0000-0000-000000000000' = @category_id::uuid OR i.category_id = @category_id)
  AND ('' = @status OR i.status = @status)
ORDER BY i.date DESC, i.occurred_at DESC NULLS LAST, i.created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: UpdateIncome :one
-- Applies a merged edit (ADR-0004) only if the record is still as the
-- merge read it: the same edit times, and no other write since (every
-- writer stamps updated_at, the worker's skips too). No row means it
-- moved or is gone.
UPDATE incomes
SET category_id = @category_id, amount = @amount, currency = @currency,
    exchange_rate = @exchange_rate, amount_php = @amount_php, rate_date = @rate_date, own_rate = @own_rate,
    description = @description, notes = @notes, date = @date,
    priority = @priority, status = @status,
    source_rule_id = @source_rule_id, occurred_at = @occurred_at,
    updated_at = now(), user_edited_at = now(),
    field_edited_at = @field_edited_at
WHERE id = @id AND user_id = @user_id
  AND field_edited_at = @read_field_edited_at
  AND updated_at IS NOT DISTINCT FROM @read_updated_at
RETURNING *;

-- name: DeleteIncome :exec
DELETE FROM incomes
WHERE id = $1 AND user_id = $2;

-- name: SkipIncome :exec
-- A status edit made at @edited_at, the service's clock like every other
-- edit time (ADR-0004).
UPDATE incomes
SET status = 'skipped', updated_at = now(), user_edited_at = now(),
    field_edited_at = field_edited_at || jsonb_build_object('status', @edited_at::timestamptz)
WHERE id = @id AND user_id = @user_id;

-- name: CheckSkippedIncome :one
SELECT EXISTS (
    SELECT 1 FROM incomes
    WHERE user_id = $1
      AND date >= $2
      AND date <= $3
      AND status = 'skipped'
) AS is_skipped;

-- name: GetIncomeOccurrences :many
-- Incomes a recurring rule created. The worker stamps them one-time with
-- source_rule_id set, so the link, not the type, marks an occurrence.
SELECT * FROM incomes
WHERE user_id = @user_id
  AND source_rule_id IS NOT NULL
  AND (@start_date::date IS NULL OR date >= @start_date)
  AND (@end_date::date IS NULL OR date <= @end_date)
ORDER BY date DESC, occurred_at DESC NULLS LAST, created_at DESC;

-- name: GetTotalIncomesByDateRange :one
SELECT COALESCE(SUM(amount_php), 0)::numeric AS total
FROM incomes
WHERE user_id = $1
  AND date >= $2
  AND date <= $3
  AND status != 'skipped';

-- name: ListAllIncomesByUser :many
SELECT * FROM incomes
WHERE user_id = $1
ORDER BY date DESC, occurred_at DESC NULLS LAST, created_at DESC;

-- name: ListIncomesByIDs :many
-- The caller's incomes among the given ids; ids that don't exist or
-- belong to someone else are simply absent.
SELECT i.*, ic.name AS category_name, ic.color AS category_color, ic.icon AS category_icon
FROM incomes i
LEFT JOIN income_categories ic ON i.category_id = ic.id
WHERE i.user_id = @user_id AND i.id = ANY(@ids::uuid[])
ORDER BY i.date DESC, i.occurred_at DESC NULLS LAST, i.created_at DESC;
