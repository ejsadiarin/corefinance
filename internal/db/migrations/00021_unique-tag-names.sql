-- +goose Up
-- A tag name is the owner's once (ignoring case and surrounding spaces).
-- Two devices creating the same new tag offline, or a resent create from
-- before tag creates took the web's id, left owners with two tags of one
-- name. Each such pair is merged into its oldest tag: the records the
-- others were on move to it, then the others go.

CREATE TEMP TABLE tag_merges ON COMMIT DROP AS
SELECT id, keep FROM (
    SELECT id,
           first_value(id) OVER (PARTITION BY user_id, lower(btrim(name)) ORDER BY created_at, id) AS keep
    FROM tags
) ranked
WHERE id <> keep;

INSERT INTO expense_tags (expense_id, tag_id)
SELECT et.expense_id, m.keep FROM expense_tags et JOIN tag_merges m ON m.id = et.tag_id
ON CONFLICT DO NOTHING;

INSERT INTO income_tags (income_id, tag_id)
SELECT it.income_id, m.keep FROM income_tags it JOIN tag_merges m ON m.id = it.tag_id
ON CONFLICT DO NOTHING;

-- Their links go with them (ON DELETE CASCADE).
DELETE FROM tags WHERE id IN (SELECT id FROM tag_merges);

CREATE UNIQUE INDEX tags_owner_name_key ON tags (user_id, lower(btrim(name)));

-- +goose Down
DROP INDEX IF EXISTS tags_owner_name_key;
