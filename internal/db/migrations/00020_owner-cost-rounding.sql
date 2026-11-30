-- +goose Up
-- A fully paid share left ₱0.01 on a foreign-currency bill (#35): amount_php
-- is the rounded bill, and subtracting the unrounded paid part at the same
-- rate could round to a centavo. A bill with nothing paid keeps amount_php
-- exactly, a fully paid one costs the owner nothing, and only a partly paid
-- one is rounded.
CREATE OR REPLACE VIEW expense_owner_costs AS
SELECT e.id AS expense_id,
       COALESCE(paid.amount, 0::numeric)::numeric AS paid_amount,
       (e.amount - COALESCE(paid.amount, 0::numeric))::numeric AS owner_amount,
       (CASE
            WHEN paid.amount IS NULL THEN e.amount_php
            WHEN paid.amount >= e.amount THEN 0::numeric
            ELSE ROUND(e.amount_php - paid.amount * e.exchange_rate, 2)
        END)::numeric AS owner_amount_php
FROM expenses e
LEFT JOIN (
    SELECT s.expense_id, SUM(s.amount) AS amount
    FROM expense_shares s
    WHERE s.income_id IS NOT NULL
    GROUP BY s.expense_id
) paid ON paid.expense_id = e.id;

-- +goose Down
CREATE OR REPLACE VIEW expense_owner_costs AS
SELECT e.id AS expense_id,
       COALESCE(paid.amount, 0::numeric)::numeric AS paid_amount,
       (e.amount - COALESCE(paid.amount, 0::numeric))::numeric AS owner_amount,
       ROUND(e.amount_php - COALESCE(paid.amount, 0::numeric) * e.exchange_rate, 2)::numeric AS owner_amount_php
FROM expenses e
LEFT JOIN (
    SELECT s.expense_id, SUM(s.amount) AS amount
    FROM expense_shares s
    WHERE s.income_id IS NOT NULL
    GROUP BY s.expense_id
) paid ON paid.expense_id = e.id;
