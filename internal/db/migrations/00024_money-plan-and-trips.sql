-- +goose Up
-- What the owner sets aside and plans (coregateway#242). Spendable money is
-- money on hand less these balances. The split is how a salary is shared
-- out, in percent; null means the recommended one.
CREATE TABLE money_plans (
    user_id      uuid PRIMARY KEY,
    savings      numeric(14,2) NOT NULL DEFAULT 0 CHECK (savings >= 0),
    investments  numeric(14,2) NOT NULL DEFAULT 0 CHECK (investments >= 0),
    everyday_pct smallint CHECK (everyday_pct BETWEEN 0 AND 100),
    savings_pct  smallint CHECK (savings_pct BETWEEN 0 AND 100),
    invest_pct   smallint CHECK (invest_pct BETWEEN 0 AND 100),
    fun_pct      smallint CHECK (fun_pct BETWEEN 0 AND 100),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT money_plans_split CHECK (
        num_nulls(everyday_pct, savings_pct, invest_pct, fun_pct) = 4
        OR (num_nulls(everyday_pct, savings_pct, invest_pct, fun_pct) = 0
            AND everyday_pct + savings_pct + invest_pct + fun_pct = 100))
);

-- A trip has a budget of its own. It holds the expenses dated within it,
-- recurring ones aside, unless trip_expenses says otherwise.
CREATE TABLE trips (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id    uuid NOT NULL,
    name       text NOT NULL CHECK (btrim(name) <> ''),
    start_date date NOT NULL,
    end_date   date NOT NULL,
    budget     numeric(14,2) NOT NULL CHECK (budget > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT trips_dates CHECK (end_date >= start_date)
);
CREATE INDEX idx_trips_user ON trips (user_id, start_date);

CREATE TABLE trip_expenses (
    trip_id    uuid NOT NULL REFERENCES trips(id) ON DELETE CASCADE,
    expense_id uuid NOT NULL REFERENCES expenses(id) ON DELETE CASCADE,
    included   boolean NOT NULL,
    PRIMARY KEY (trip_id, expense_id)
);
CREATE INDEX idx_trip_expenses_expense ON trip_expenses (expense_id);

-- A nudge the owner has dismissed, on every device. Its key names the one
-- occasion, so the next one shows again.
CREATE TABLE nudge_dismissals (
    user_id      uuid NOT NULL,
    key          text NOT NULL,
    dismissed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, key)
);

-- +goose Down
DROP TABLE nudge_dismissals;
DROP TABLE trip_expenses;
DROP TABLE trips;
DROP TABLE money_plans;
