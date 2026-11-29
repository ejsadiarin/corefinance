-- +goose Up
-- Shares on an expense (#35): who owes what for a bill the owner fronted.
-- A share is paid when income_id names the reimbursement income that paid
-- it. Unpaid shares are part of the owner's cost; paid ones are netted out
-- of reports on the expense's own date.

CREATE TABLE expense_shares (
    id uuid DEFAULT uuid_generate_v7() NOT NULL,
    expense_id uuid NOT NULL REFERENCES expenses(id) ON DELETE CASCADE,
    name text NOT NULL,
    amount numeric(10,2) NOT NULL,
    income_id uuid REFERENCES incomes(id) ON DELETE SET NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT expense_shares_pkey PRIMARY KEY (id),
    CONSTRAINT expense_shares_amount_check CHECK (amount > 0),
    CONSTRAINT expense_shares_name_check CHECK (btrim(name) <> '')
);

CREATE INDEX idx_expense_shares_expense ON expense_shares USING btree (expense_id);
-- One payment per share in v1, and one share per reimbursement.
CREATE UNIQUE INDEX idx_expense_shares_income ON expense_shares USING btree (income_id)
    WHERE income_id IS NOT NULL;

-- expense_owner_costs is the owner's share of each expense: its amount less
-- the shares marked paid, in the expense's currency and in PHP. Paid shares
-- are converted at the expense's own fixed rate, so a later reimbursement
-- corrects the bill's period and never reaches into the period it arrived
-- in.
CREATE VIEW expense_owner_costs AS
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

-- +goose Down
DROP VIEW IF EXISTS expense_owner_costs;
DROP TABLE IF EXISTS expense_shares CASCADE;
