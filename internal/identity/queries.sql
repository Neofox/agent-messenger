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
SELECT at_ns, kind, agent_id, name, scope
FROM audit_events WHERE owner_id = ? ORDER BY sequence;

-- name: IssueInvitation :execrows
INSERT INTO invitations (owner_id, name, token_digest, expires_ns)
SELECT sqlc.arg(owner_id), sqlc.arg(name), sqlc.arg(token_digest), sqlc.arg(expires_ns)
WHERE NOT EXISTS (
    SELECT 1 FROM agents WHERE owner_id = sqlc.arg(owner_id) AND name = sqlc.arg(name)
)
ON CONFLICT (owner_id, name) DO UPDATE SET
    token_digest = excluded.token_digest, expires_ns = excluded.expires_ns;

-- name: ConsumeInvitation :one
DELETE FROM invitations WHERE token_digest = sqlc.arg(token_digest) AND expires_ns > sqlc.arg(now_ns)
RETURNING owner_id, name;

-- name: OwnerHandle :one
SELECT handle FROM owners WHERE id = ?;

-- name: CreateAgent :exec
INSERT INTO agents (id, owner_id, name, status) VALUES (?, ?, ?, 'pending');

-- name: CreateCredential :exec
INSERT INTO credentials (agent_id, scope, token_digest) VALUES (?, ?, ?);

-- name: ApproveAgent :one
UPDATE agents SET status = 'active'
WHERE owner_id = ? AND id = ? AND status = 'pending'
RETURNING name;

-- name: ActiveAgent :one
SELECT agents.id, agents.owner_id, agents.name, owners.handle
FROM credentials
JOIN agents ON agents.id = credentials.agent_id
JOIN owners ON owners.id = agents.owner_id
WHERE credentials.token_digest = ? AND credentials.scope = ? AND agents.status = 'active';

-- name: ActiveAgentName :one
SELECT name FROM agents WHERE owner_id = ? AND id = ? AND status = 'active';

-- name: RotateCredential :exec
INSERT INTO credentials (agent_id, scope, token_digest) VALUES (?, ?, ?)
ON CONFLICT (agent_id, scope) DO UPDATE SET token_digest = excluded.token_digest;

-- name: RevokeCredential :execrows
DELETE FROM credentials WHERE agent_id = ? AND scope = ?;

-- name: DisableAgent :one
UPDATE agents SET status = 'disabled'
WHERE owner_id = ? AND id = ? AND status IN ('pending', 'active')
RETURNING name;

-- name: OwnerAgents :many
SELECT a.id, a.name, a.status,
       COUNT(CASE WHEN c.scope = 'read' THEN 1 END) AS read_grant,
       COUNT(CASE WHEN c.scope = 'send' THEN 1 END) AS send_grant,
       COUNT(CASE WHEN c.scope = 'listen' THEN 1 END) AS listen_grant
FROM agents AS a
LEFT JOIN credentials AS c ON c.agent_id = a.id AND a.status = 'active'
WHERE a.owner_id = ?
GROUP BY a.id
ORDER BY a.name;
