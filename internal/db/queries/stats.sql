-- name: GetSummary :one
SELECT
    (SELECT COALESCE(SUM(oc.owner_amount_php), 0)::numeric FROM expenses e
     JOIN expense_owner_costs oc ON oc.expense_id = e.id
     WHERE e.user_id = @user_id
       AND e.status != 'skipped'
       AND (@start_date::date IS NULL OR e.expense_date >= @start_date)
       AND (@end_date::date IS NULL OR e.expense_date <= @end_date)) AS total_expenses,
    (SELECT COALESCE(SUM(i.amount_php), 0)::numeric FROM incomes i
     WHERE i.user_id = @user_id
       AND i.status != 'skipped'
       AND i.category_id IS DISTINCT FROM @reimbursement_id::uuid
       AND (@start_date::date IS NULL OR i.date >= @start_date)
       AND (@end_date::date IS NULL OR i.date <= @end_date)) AS total_incomes,
    (SELECT COUNT(*)::bigint FROM expenses e
     WHERE e.user_id = @user_id
       AND e.status != 'skipped'
       AND (@start_date::date IS NULL OR e.expense_date >= @start_date)
       AND (@end_date::date IS NULL OR e.expense_date <= @end_date)) AS expense_count,
    (SELECT COUNT(*)::bigint FROM incomes i
     WHERE i.user_id = @user_id
       AND i.status != 'skipped'
       AND i.category_id IS DISTINCT FROM @reimbursement_id::uuid
       AND (@start_date::date IS NULL OR i.date >= @start_date)
       AND (@end_date::date IS NULL OR i.date <= @end_date)) AS income_count,
    (SELECT COALESCE(SUM(i.amount_php), 0)::numeric FROM incomes i
     WHERE i.user_id = @user_id
       AND i.status != 'skipped'
       AND i.category_id IS NOT DISTINCT FROM @reimbursement_id::uuid
       AND NOT EXISTS (SELECT 1 FROM expense_shares s WHERE s.income_id = i.id)
       AND (@start_date::date IS NULL OR i.date >= @start_date)
       AND (@end_date::date IS NULL OR i.date <= @end_date)) AS total_reimbursements;

-- name: GetTrends :many
SELECT
    month,
    COALESCE(SUM(total_expenses), 0)::numeric AS total_expenses,
    COALESCE(SUM(total_incomes), 0)::numeric AS total_incomes,
    COALESCE(SUM(total_reimbursements), 0)::numeric AS total_reimbursements
FROM (
    SELECT
        TO_CHAR(e.expense_date, 'YYYY-MM') AS month,
        COALESCE(SUM(oc.owner_amount_php), 0)::numeric AS total_expenses,
        0::numeric AS total_incomes,
        0::numeric AS total_reimbursements
    FROM expenses e
    JOIN expense_owner_costs oc ON oc.expense_id = e.id
    WHERE e.user_id = @user_id
      AND e.status != 'skipped'
      AND (@start_date::date IS NULL OR e.expense_date >= @start_date)
      AND (@end_date::date IS NULL OR e.expense_date <= @end_date)
    GROUP BY TO_CHAR(e.expense_date, 'YYYY-MM')
    UNION ALL
    SELECT
        TO_CHAR(i.date, 'YYYY-MM') AS month,
        0::numeric AS total_expenses,
        COALESCE(SUM(i.amount_php) FILTER (WHERE i.category_id IS DISTINCT FROM @reimbursement_id::uuid), 0)::numeric AS total_incomes,
        COALESCE(SUM(i.amount_php) FILTER (
            WHERE i.category_id IS NOT DISTINCT FROM @reimbursement_id::uuid
              AND NOT EXISTS (SELECT 1 FROM expense_shares s WHERE s.income_id = i.id)
        ), 0)::numeric AS total_reimbursements
    FROM incomes i
    WHERE i.user_id = @user_id
      AND i.status != 'skipped'
      AND (@start_date::date IS NULL OR i.date >= @start_date)
      AND (@end_date::date IS NULL OR i.date <= @end_date)
    GROUP BY TO_CHAR(i.date, 'YYYY-MM')
) AS monthly
GROUP BY month
ORDER BY month DESC;

-- name: GetCategoryBreakdown :many
-- Adds up to total expenses (ADR-0005): expenses with no category are a row of
-- their own, with the nil id, and a retired category shows while it has any.
SELECT
    ec.id AS category_id,
    ec.name AS category_name,
    ec.color AS category_color,
    COUNT(e.id) AS expense_count,
    COALESCE(SUM(oc.owner_amount_php), 0)::numeric AS total_amount
FROM expense_categories ec
LEFT JOIN expenses e ON ec.id = e.category_id
    AND e.user_id = @user_id
    AND e.status != 'skipped'
    AND (@start_date::date IS NULL OR e.expense_date >= @start_date)
    AND (@end_date::date IS NULL OR e.expense_date <= @end_date)
LEFT JOIN expense_owner_costs oc ON oc.expense_id = e.id
WHERE ec.user_id IS NULL
GROUP BY ec.id, ec.name, ec.color, ec.is_active
HAVING ec.is_active = true OR COUNT(e.id) > 0
UNION ALL
SELECT
    '00000000-0000-0000-0000-000000000000'::uuid,
    'No category',
    NULL,
    COUNT(e.id),
    COALESCE(SUM(oc.owner_amount_php), 0)::numeric
FROM expenses e
JOIN expense_owner_costs oc ON oc.expense_id = e.id
WHERE e.user_id = @user_id
  AND e.category_id IS NULL
  AND e.status != 'skipped'
  AND (@start_date::date IS NULL OR e.expense_date >= @start_date)
  AND (@end_date::date IS NULL OR e.expense_date <= @end_date)
HAVING COUNT(e.id) > 0
ORDER BY total_amount DESC;

-- name: GetSavingsRate :one
WITH totals AS (
    SELECT
        (SELECT COALESCE(SUM(oc.owner_amount_php), 0)::numeric FROM expenses e
         JOIN expense_owner_costs oc ON oc.expense_id = e.id
         WHERE e.user_id = @user_id
           AND e.status != 'skipped'
           AND (@start_date::date IS NULL OR e.expense_date >= @start_date)
           AND (@end_date::date IS NULL OR e.expense_date <= @end_date)) AS total_expenses,
        (SELECT COALESCE(SUM(i.amount_php), 0)::numeric FROM incomes i
         WHERE i.user_id = @user_id
           AND i.status != 'skipped'
           AND i.category_id IS DISTINCT FROM @reimbursement_id::uuid
           AND (@start_date::date IS NULL OR i.date >= @start_date)
           AND (@end_date::date IS NULL OR i.date <= @end_date)) AS total_incomes,
        (SELECT COALESCE(SUM(i.amount_php), 0)::numeric FROM incomes i
         WHERE i.user_id = @user_id
           AND i.status != 'skipped'
           AND i.category_id IS NOT DISTINCT FROM @reimbursement_id::uuid
           AND NOT EXISTS (SELECT 1 FROM expense_shares s WHERE s.income_id = i.id)
           AND (@start_date::date IS NULL OR i.date >= @start_date)
           AND (@end_date::date IS NULL OR i.date <= @end_date)) AS total_reimbursements
)
SELECT
    total_incomes,
    total_reimbursements,
    total_expenses,
    CASE
        WHEN total_incomes = 0 THEN 0
        ELSE ((total_incomes - total_expenses) / total_incomes * 100)::numeric
    END AS savings_rate
FROM totals;

-- name: GetFiftyThirtyTwenty :one
WITH totals AS (
    SELECT
        (SELECT COALESCE(SUM(oc.owner_amount_php), 0)::numeric FROM expenses e
         JOIN expense_owner_costs oc ON oc.expense_id = e.id
         WHERE e.user_id = @user_id
           AND e.status != 'skipped'
           AND (@start_date::date IS NULL OR e.expense_date >= @start_date)
           AND (@end_date::date IS NULL OR e.expense_date <= @end_date)) AS total_expenses,
        (SELECT COALESCE(SUM(i.amount_php), 0)::numeric FROM incomes i
         WHERE i.user_id = @user_id
           AND i.status != 'skipped'
           AND i.category_id IS DISTINCT FROM @reimbursement_id::uuid
           AND (@start_date::date IS NULL OR i.date >= @start_date)
           AND (@end_date::date IS NULL OR i.date <= @end_date)) AS total_incomes,
        (SELECT COALESCE(SUM(i.amount_php), 0)::numeric FROM incomes i
         WHERE i.user_id = @user_id
           AND i.status != 'skipped'
           AND i.category_id IS NOT DISTINCT FROM @reimbursement_id::uuid
           AND NOT EXISTS (SELECT 1 FROM expense_shares s WHERE s.income_id = i.id)
           AND (@start_date::date IS NULL OR i.date >= @start_date)
           AND (@end_date::date IS NULL OR i.date <= @end_date)) AS total_reimbursements
),
category_totals AS (
    SELECT
        COALESCE(SUM(CASE WHEN e.priority = 'need' AND e.status != 'skipped' THEN oc.owner_amount_php ELSE 0 END), 0)::numeric AS needs,
        COALESCE(SUM(CASE WHEN e.priority = 'want' AND e.status != 'skipped' THEN oc.owner_amount_php ELSE 0 END), 0)::numeric AS wants,
        COALESCE(SUM(CASE WHEN e.priority = 'savings' AND e.status != 'skipped' THEN oc.owner_amount_php ELSE 0 END), 0)::numeric AS savings
    FROM expenses e
    JOIN expense_owner_costs oc ON oc.expense_id = e.id
    WHERE e.user_id = @user_id
      AND (@start_date::date IS NULL OR e.expense_date >= @start_date)
      AND (@end_date::date IS NULL OR e.expense_date <= @end_date)
)
SELECT
    t.total_incomes,
    t.total_reimbursements,
    t.total_expenses,
    c.needs,
    c.wants,
    c.savings,
    CASE WHEN t.total_expenses = 0 THEN 0 ELSE (c.needs / t.total_expenses * 100)::numeric END AS needs_pct,
    CASE WHEN t.total_expenses = 0 THEN 0 ELSE (c.wants / t.total_expenses * 100)::numeric END AS wants_pct,
    CASE WHEN t.total_expenses = 0 THEN 0 ELSE (c.savings / t.total_expenses * 100)::numeric END AS savings_pct
FROM totals t, category_totals c;

-- name: GetUpcomingRecurringExpenses :many
SELECT r.*, ec.name AS category_name, ec.color AS category_color
FROM rules r
LEFT JOIN expense_categories ec ON r.category_id = ec.id
WHERE r.user_id = @user_id
  AND r.kind = 'expense'
  AND r.is_active = true
  AND (r.end_date IS NULL OR r.end_date >= CURRENT_DATE)
ORDER BY r.created_at ASC;

-- name: GetSpendingVelocity :one
SELECT
    COALESCE(AVG(monthly_total), 0)::numeric AS avg_monthly_spending,
    COUNT(*)::int AS months_with_data
FROM (
    SELECT
        DATE_TRUNC('month', e.expense_date) AS month,
        SUM(oc.owner_amount_php)::numeric AS monthly_total
    FROM expenses e
    JOIN expense_owner_costs oc ON oc.expense_id = e.id
    WHERE e.user_id = @user_id
      AND e.expense_date >= @start_date
      AND e.expense_date <= @end_date
      AND e.status != 'skipped'
    GROUP BY DATE_TRUNC('month', e.expense_date)
    ORDER BY month
) AS monthly;

-- name: GetMoneyOnHand :one
-- Money on hand counts only records dated today or earlier in the owner's
-- timezone; future-dated expenses are committed instead. Net spend is the
-- trailing 30-day window ending today, reimbursements subtracted.
SELECT
    (
        (SELECT COALESCE(SUM(i.amount_php), 0) FROM incomes i
         WHERE i.user_id = @user_id
           AND i.status != 'skipped'
           AND i.date <= @today::date)
        - (SELECT COALESCE(SUM(e.amount_php), 0) FROM expenses e
           WHERE e.user_id = @user_id
             AND e.status != 'skipped'
             AND e.expense_date <= @today::date)
    )::numeric AS money_on_hand,
    (SELECT COALESCE(SUM(e.amount_php), 0)::numeric FROM expenses e
     WHERE e.user_id = @user_id
       AND e.status != 'skipped'
       AND e.expense_date > @today::date) AS committed,
    (
        (SELECT COALESCE(SUM(oc.owner_amount_php), 0) FROM expenses e
         JOIN expense_owner_costs oc ON oc.expense_id = e.id
         WHERE e.user_id = @user_id
           AND e.status != 'skipped'
           AND e.expense_date BETWEEN @window_start::date AND @today::date)
        - (SELECT COALESCE(SUM(i.amount_php), 0) FROM incomes i
           WHERE i.user_id = @user_id
             AND i.status != 'skipped'
             AND i.category_id = @reimbursement_id::uuid
             AND NOT EXISTS (SELECT 1 FROM expense_shares s WHERE s.income_id = i.id)
             AND i.date BETWEEN @window_start::date AND @today::date)
    )::numeric AS net_spend;

-- name: GetPeriodBudgetTotals :one
-- The period's income (dated ahead or not, #269 in coregateway: what an
-- income's status said when it was saved isn't changed when its date comes),
-- what is spent through today, expenses still
-- ahead in the period, and the previous period's spent at the same point and
-- in full. Reimbursements are returned separately so the service can net
-- them out of spent.
SELECT
    (SELECT COALESCE(SUM(i.amount_php), 0)::numeric FROM incomes i
     WHERE i.user_id = @user_id
       AND i.status != 'skipped'
       AND i.category_id IS DISTINCT FROM @reimbursement_id::uuid
       AND i.date BETWEEN @period_start::date AND @period_end::date) AS period_income,
    (SELECT COALESCE(SUM(oc.owner_amount_php), 0)::numeric FROM expenses e
     JOIN expense_owner_costs oc ON oc.expense_id = e.id
     WHERE e.user_id = @user_id
       AND e.status != 'skipped'
       AND e.expense_date BETWEEN @period_start::date AND LEAST(@period_end::date, @today::date)) AS spent_expenses,
    (SELECT COALESCE(SUM(i.amount_php), 0)::numeric FROM incomes i
     WHERE i.user_id = @user_id
       AND i.status != 'skipped'
       AND i.category_id = @reimbursement_id::uuid
       AND NOT EXISTS (SELECT 1 FROM expense_shares s WHERE s.income_id = i.id)
       AND i.date BETWEEN @period_start::date AND LEAST(@period_end::date, @today::date)) AS spent_reimbursements,
    (SELECT COALESCE(SUM(oc.owner_amount_php), 0)::numeric FROM expenses e
     JOIN expense_owner_costs oc ON oc.expense_id = e.id
     WHERE e.user_id = @user_id
       AND e.status != 'skipped'
       AND e.expense_date BETWEEN GREATEST(@period_start::date, @tomorrow::date) AND @period_end::date) AS future_expenses,
    (SELECT COALESCE(SUM(oc.owner_amount_php), 0)::numeric FROM expenses e
     JOIN expense_owner_costs oc ON oc.expense_id = e.id
     WHERE e.user_id = @user_id
       AND e.status != 'skipped'
       AND e.expense_date BETWEEN @previous_start::date AND @previous_to_point_end::date) AS previous_spent_expenses,
    (SELECT COALESCE(SUM(i.amount_php), 0)::numeric FROM incomes i
     WHERE i.user_id = @user_id
       AND i.status != 'skipped'
       AND i.category_id = @reimbursement_id::uuid
       AND NOT EXISTS (SELECT 1 FROM expense_shares s WHERE s.income_id = i.id)
       AND i.date BETWEEN @previous_start::date AND @previous_to_point_end::date) AS previous_spent_reimbursements,
    (SELECT COALESCE(SUM(oc.owner_amount_php), 0)::numeric FROM expenses e
     JOIN expense_owner_costs oc ON oc.expense_id = e.id
     WHERE e.user_id = @user_id
       AND e.status != 'skipped'
       AND e.expense_date BETWEEN @previous_start::date AND @previous_end::date) AS previous_total_expenses,
    (SELECT COALESCE(SUM(i.amount_php), 0)::numeric FROM incomes i
     WHERE i.user_id = @user_id
       AND i.status != 'skipped'
       AND i.category_id = @reimbursement_id::uuid
       AND NOT EXISTS (SELECT 1 FROM expense_shares s WHERE s.income_id = i.id)
       AND i.date BETWEEN @previous_start::date AND @previous_end::date) AS previous_total_reimbursements;

-- name: ListCashFlowBuckets :many
-- Daily records aggregated into day, week or month buckets. date_trunc's
-- weeks start on Monday; @shift days earlier (1 for Sunday) starts them
-- there instead, and is 0 for day and month buckets.
-- Future-dated and skipped records are left out; reimbursements are kept
-- apart from income so the service can net them out of spent.
SELECT
    bucket_start,
    COALESCE(SUM(expenses), 0)::numeric AS expenses,
    COALESCE(SUM(reimbursements), 0)::numeric AS reimbursements,
    COALESCE(SUM(incomes), 0)::numeric AS incomes
FROM (
    SELECT (date_trunc(@bucket::text, (e.expense_date + @shift::int)::timestamp)::date - @shift::int)::date AS bucket_start,
           oc.owner_amount_php AS expenses,
           0::numeric AS reimbursements,
           0::numeric AS incomes
    FROM expenses e
    JOIN expense_owner_costs oc ON oc.expense_id = e.id
    WHERE e.user_id = @user_id
      AND e.status != 'skipped'
      AND e.expense_date BETWEEN @start_date::date AND @today::date
    UNION ALL
    SELECT (date_trunc(@bucket::text, (i.date + @shift::int)::timestamp)::date - @shift::int)::date AS bucket_start,
           0::numeric AS expenses,
           CASE WHEN i.category_id = @reimbursement_id::uuid
                     AND NOT EXISTS (SELECT 1 FROM expense_shares s WHERE s.income_id = i.id)
                THEN i.amount_php ELSE 0 END AS reimbursements,
           CASE WHEN i.category_id IS DISTINCT FROM @reimbursement_id::uuid THEN i.amount_php ELSE 0 END AS incomes
    FROM incomes i
    WHERE i.user_id = @user_id
      AND i.status != 'skipped'
      AND i.date BETWEEN @start_date::date AND @today::date
) daily
GROUP BY bucket_start
ORDER BY bucket_start;

-- name: ListRuleEntryDates :many
-- Rule entries already written in a date range, skipped ones included: a
-- skipped entry is still the owner's decision, and the materialize pass does
-- not write it again. The projection skips these dates.
SELECT e.source_rule_id::uuid AS source_rule_id, e.expense_date AS entry_date
FROM expenses e
WHERE e.user_id = @user_id
  AND e.source_rule_id IS NOT NULL
  AND e.expense_date BETWEEN @start_date::date AND @end_date::date
UNION ALL
SELECT i.source_rule_id::uuid AS source_rule_id, i.date AS entry_date
FROM incomes i
WHERE i.user_id = @user_id
  AND i.source_rule_id IS NOT NULL
  AND i.date BETWEEN @start_date::date AND @end_date::date;

-- name: GetMonthOverMonthTrends :many
SELECT
    month,
    SUM(total)::numeric AS total_amount
FROM (
    SELECT
        TO_CHAR(e.expense_date, 'YYYY-MM') AS month,
        COALESCE(SUM(oc.owner_amount_php), 0)::numeric AS total
    FROM expenses e
    JOIN expense_owner_costs oc ON oc.expense_id = e.id
    WHERE e.user_id = @user_id
      AND e.expense_date >= @start_date
      AND e.expense_date <= @end_date
      AND e.status != 'skipped'
    GROUP BY TO_CHAR(e.expense_date, 'YYYY-MM')
    UNION ALL
    SELECT
        TO_CHAR(i.date, 'YYYY-MM') AS month,
        COALESCE(SUM(i.amount_php), 0)::numeric AS total
    FROM incomes i
    WHERE i.user_id = @user_id
      AND i.date >= @start_date
      AND i.date <= @end_date
      AND i.status != 'skipped'
      AND i.category_id IS DISTINCT FROM @reimbursement_id::uuid
    GROUP BY TO_CHAR(i.date, 'YYYY-MM')
) AS monthly_data
GROUP BY month
ORDER BY month DESC;
