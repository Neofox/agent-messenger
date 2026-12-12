-- name: InsertMessage :one
INSERT INTO messages (sender, recipient, request_key, body)
VALUES (?, ?, ?, ?)
ON CONFLICT (sender, request_key) DO NOTHING
RETURNING id;

-- name: GetMessageByRequestKey :one
SELECT id, recipient, body
FROM messages
WHERE sender = ? AND request_key = ?;
