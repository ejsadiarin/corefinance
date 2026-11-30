-- +goose Up
-- Postgres 18 makes UUIDv7 ids itself: the seven id defaults move from our
-- uuid_generate_v7() (00022, a bridge that also ran on 17) to the built-in
-- uuidv7(), and our function goes. The built-in also keeps ids from one
-- connection in creation order within a millisecond, where ours was random.
-- From here on corefinance needs Postgres 18 or newer (coregateway ADR-0010).

-- +goose StatementBegin
DO $$
BEGIN
  IF current_setting('server_version_num')::int < 180000 THEN
    RAISE EXCEPTION 'corefinance 00023 needs Postgres 18 or newer for uuidv7(); this is %',
      current_setting('server_version');
  END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE expense_categories ALTER COLUMN id SET DEFAULT uuidv7();
ALTER TABLE expense_shares ALTER COLUMN id SET DEFAULT uuidv7();
ALTER TABLE expenses ALTER COLUMN id SET DEFAULT uuidv7();
ALTER TABLE income_categories ALTER COLUMN id SET DEFAULT uuidv7();
ALTER TABLE incomes ALTER COLUMN id SET DEFAULT uuidv7();
ALTER TABLE rules ALTER COLUMN id SET DEFAULT uuidv7();
ALTER TABLE tags ALTER COLUMN id SET DEFAULT uuidv7();

-- No CASCADE: fails if anything still uses it.
DROP FUNCTION uuid_generate_v7();

-- +goose Down
-- +goose StatementBegin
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
