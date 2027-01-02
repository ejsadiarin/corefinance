-- +goose Up
-- Whether a record's rate and PHP amount are the owner's own (what a money
-- changer gave, what a card charged) rather than the provider's (ADR-0007).
-- Every existing record used the provider's. Additive: a pod from before this
-- migration inserts without the column.
ALTER TABLE expenses ADD COLUMN own_rate boolean NOT NULL DEFAULT false;
ALTER TABLE incomes ADD COLUMN own_rate boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE incomes DROP COLUMN own_rate;
ALTER TABLE expenses DROP COLUMN own_rate;
