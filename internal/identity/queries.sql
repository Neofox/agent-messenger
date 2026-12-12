-- name: CountOwners :one
SELECT COUNT(*) FROM owners;

-- name: CreateOwner :exec
INSERT INTO owners (id, handle, token_digest) VALUES (?, ?, ?);

-- name: OwnerByDigest :one
SELECT id, handle FROM owners WHERE token_digest = ?;

-- name: AppendEvent :exec
INSERT INTO audit_events (owner_id, at_ns, kind, agent_id, name, scope)
VALUES (?, ?, ?, ?, ?, ?);

-- name: OwnerEvents :many
SELECT sequence, at_ns, kind, agent_id, name, scope
FROM audit_events WHERE owner_id = ? ORDER BY sequence;
