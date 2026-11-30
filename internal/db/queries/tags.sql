-- name: CreateTag :one
INSERT INTO tags (user_id, name, color)
VALUES ($1, $2, $3)
RETURNING *;

-- name: CreateTagWithID :one
-- A create with the web's id (ADR-0004). An id already taken inserts
-- nothing and returns no row; the caller reads it back scoped to the owner
-- to tell a resend from another owner's id.
INSERT INTO tags (id, user_id, name, color)
VALUES ($1, $2, $3, $4)
ON CONFLICT (id) DO NOTHING
RETURNING *;

-- name: ListTags :many
SELECT * FROM tags
WHERE user_id = $1
ORDER BY name;

-- name: GetTag :one
SELECT * FROM tags
WHERE id = $1 AND user_id = $2;

-- name: UpdateTag :one
UPDATE tags
SET name = $3, color = $4
WHERE id = $1 AND user_id = $2
RETURNING *;

-- name: DeleteTag :exec
DELETE FROM tags
WHERE id = $1 AND user_id = $2;

-- name: GetTagByName :one
-- The owner's tag of this name, ignoring case and surrounding spaces: a
-- name is the owner's once (tags_owner_name_key).
SELECT * FROM tags
WHERE user_id = @user_id AND lower(btrim(name)) = lower(btrim(@name::text));
