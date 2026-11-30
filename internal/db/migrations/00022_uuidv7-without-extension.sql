-- +goose Up
-- UUIDv7 ids come from a plain SQL function instead of the pg_uuidv7
-- extension, so the database runs on any stock Postgres 13+: the official
-- image, CloudNativePG's standard image, Neon (coregateway ADR-0010). The
-- extension's uuid_generate_v7() was the only one of its functions in use,
-- as these seven id defaults. Same name, same output (RFC 9562 version 7).
--
-- The defaults are dropped first, so DROP EXTENSION (no CASCADE) fails
-- loudly if anything else still uses it. The extension may sit in the
-- coregateway schema (the gateway's first migration created it on installs
-- where the gateway migrated first); dropping it there is safe too, as
-- nothing in coregateway uses it.
ALTER TABLE expense_categories ALTER COLUMN id DROP DEFAULT;
ALTER TABLE expense_shares ALTER COLUMN id DROP DEFAULT;
ALTER TABLE expenses ALTER COLUMN id DROP DEFAULT;
ALTER TABLE income_categories ALTER COLUMN id DROP DEFAULT;
ALTER TABLE incomes ALTER COLUMN id DROP DEFAULT;
ALTER TABLE rules ALTER COLUMN id DROP DEFAULT;
ALTER TABLE tags ALTER COLUMN id DROP DEFAULT;
DROP EXTENSION IF EXISTS pg_uuidv7;

-- +goose StatementBegin
-- A random v4 with its first 48 bits replaced by the Unix time in
-- milliseconds and its version bits set to 7. Also in 00001, for fresh
-- installs, which never get the extension. A bridge: 00023 replaces it with
-- Postgres 18's built-in uuidv7() once the server is 18.
CREATE OR REPLACE FUNCTION uuid_generate_v7() RETURNS uuid
LANGUAGE sql VOLATILE PARALLEL SAFE AS $$
    SELECT encode(
        set_bit(set_bit(
            overlay(uuid_send(gen_random_uuid())
                    PLACING substring(int8send((extract(epoch FROM clock_timestamp()) * 1000)::bigint) FROM 3)
                    FROM 1 FOR 6),
            52, 1), 53, 1),
        'hex')::uuid
$$;
-- +goose StatementEnd

ALTER TABLE expense_categories ALTER COLUMN id SET DEFAULT uuid_generate_v7();
ALTER TABLE expense_shares ALTER COLUMN id SET DEFAULT uuid_generate_v7();
ALTER TABLE expenses ALTER COLUMN id SET DEFAULT uuid_generate_v7();
ALTER TABLE income_categories ALTER COLUMN id SET DEFAULT uuid_generate_v7();
ALTER TABLE incomes ALTER COLUMN id SET DEFAULT uuid_generate_v7();
ALTER TABLE rules ALTER COLUMN id SET DEFAULT uuid_generate_v7();
ALTER TABLE tags ALTER COLUMN id SET DEFAULT uuid_generate_v7();

-- +goose Down
-- Back to the extension: needs an image that has it (ghcr.io/fboulnois/pg_uuidv7).
ALTER TABLE expense_categories ALTER COLUMN id DROP DEFAULT;
ALTER TABLE expense_shares ALTER COLUMN id DROP DEFAULT;
ALTER TABLE expenses ALTER COLUMN id DROP DEFAULT;
ALTER TABLE income_categories ALTER COLUMN id DROP DEFAULT;
ALTER TABLE incomes ALTER COLUMN id DROP DEFAULT;
ALTER TABLE rules ALTER COLUMN id DROP DEFAULT;
ALTER TABLE tags ALTER COLUMN id DROP DEFAULT;
DROP FUNCTION IF EXISTS uuid_generate_v7();
CREATE EXTENSION IF NOT EXISTS pg_uuidv7;
ALTER TABLE expense_categories ALTER COLUMN id SET DEFAULT uuid_generate_v7();
ALTER TABLE expense_shares ALTER COLUMN id SET DEFAULT uuid_generate_v7();
ALTER TABLE expenses ALTER COLUMN id SET DEFAULT uuid_generate_v7();
ALTER TABLE income_categories ALTER COLUMN id SET DEFAULT uuid_generate_v7();
ALTER TABLE incomes ALTER COLUMN id SET DEFAULT uuid_generate_v7();
ALTER TABLE rules ALTER COLUMN id SET DEFAULT uuid_generate_v7();
ALTER TABLE tags ALTER COLUMN id SET DEFAULT uuid_generate_v7();
