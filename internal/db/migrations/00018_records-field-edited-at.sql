-- +goose Up
-- Per-field edit times for offline writes (ADR-0004). Each key is a field's
-- API name ("amount", "notes", "time", ...) and its value the RFC 3339 edit
-- time of the last write that changed it: the device's time, capped at the
-- service's now. A write applies only to the fields where its edit time is
-- at least the stored one. A field with no key (every record before this,
-- rule entries, imports) has no edit time yet, so any write to it applies.
-- Not part of the records' JSON or the budget export.

ALTER TABLE expenses ADD COLUMN field_edited_at jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE incomes ADD COLUMN field_edited_at jsonb NOT NULL DEFAULT '{}'::jsonb;

-- +goose Down
ALTER TABLE incomes DROP COLUMN field_edited_at;
ALTER TABLE expenses DROP COLUMN field_edited_at;
