-- name: InsertMessage :one
INSERT INTO messages (sender, recipient, request_key, body)
VALUES (?, ?, ?, ?)
ON CONFLICT (sender, request_key) DO NOTHING
RETURNING id;

-- name: GetMessageByRequestKey :one
SELECT id, recipient, body
FROM messages
WHERE sender = ? AND request_key = ?;

-- name: ListPending :many
SELECT id, sender
FROM messages
WHERE recipient = ? AND acked = 0
ORDER BY id
LIMIT 20;

-- name: ReadMessage :one
SELECT id, sender, body
FROM messages
WHERE recipient = ? AND id = ?;

-- name: AckMessage :one
UPDATE messages
SET acked = 1
WHERE recipient = ? AND id = ?
RETURNING id;
