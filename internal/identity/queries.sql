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

-- name: AgentByID :one
SELECT * FROM agents WHERE id = ?;

-- name: CreatePair :exec
INSERT INTO pairs (id, initiator_id, recipient_id, state) VALUES (?, ?, ?, 'pending');

-- name: OpenPair :one
SELECT * FROM pairs
WHERE state <> 'closed' AND (
    (initiator_id = sqlc.arg(local_id) AND recipient_id = sqlc.arg(peer_id)) OR
    (initiator_id = sqlc.arg(peer_id) AND recipient_id = sqlc.arg(local_id))
);

-- name: OpenPairByID :one
SELECT * FROM pairs WHERE id = ? AND state <> 'closed';

-- name: AgentPairs :many
SELECT * FROM pairs
WHERE state <> 'closed' AND (initiator_id = sqlc.arg(agent_id) OR recipient_id = sqlc.arg(agent_id))
ORDER BY id;

-- name: SetPairState :exec
UPDATE pairs SET state = ? WHERE id = ?;

-- name: CreateDirectMessage :exec
INSERT INTO direct_messages (id, thread_id, sender_id, request_key, first_note, body, reply_to, at_ns)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: DirectByKey :one
SELECT * FROM direct_messages WHERE sender_id = ? AND request_key = ?;

-- name: ThreadMessages :many
SELECT * FROM direct_messages WHERE thread_id = ? ORDER BY sequence;

-- name: ThreadMessageIDs :many
SELECT id FROM direct_messages WHERE thread_id = ?;

-- name: MarkProfile :execrows
INSERT INTO owner_accounts (owner_id, handle, muse_id)
SELECT o.id, o.handle, a.id
FROM owners o
JOIN agents a ON a.owner_id = o.id AND a.name = 'muse' AND a.status = 'active'
JOIN credentials c ON c.agent_id = a.id AND c.scope = 'send'
WHERE o.handle IN ('alex', 'sam') AND NOT EXISTS (SELECT 1 FROM owner_accounts);

-- name: ProfileOwners :many
SELECT p.owner_id, p.handle, p.muse_id
FROM owner_accounts p
JOIN owners o ON o.id = p.owner_id AND o.handle = p.handle
JOIN agents a ON a.id = p.muse_id AND a.owner_id = o.id AND a.name = 'muse'
WHERE a.status IN ('active', 'disabled')
ORDER BY p.handle;

-- name: RebindOwner :execrows
UPDATE owners SET token_digest = ? WHERE id = ?;

-- name: RebindMuseSend :execrows
UPDATE credentials SET token_digest = ?
WHERE agent_id = ? AND scope = 'send'
AND EXISTS (SELECT 1 FROM agents WHERE agents.id = credentials.agent_id AND status = 'active');

-- name: OwnerAccountByHandle :one
SELECT * FROM owner_accounts WHERE handle = ?;

-- name: UpdatePasskey :execrows
UPDATE owner_accounts
SET credential_id = sqlc.arg(credential_id),
    credential_json = sqlc.arg(credential_json),
    recovery_digest = sqlc.arg(recovery_digest),
    revision = revision + 1
WHERE owner_accounts.owner_id = sqlc.arg(owner_id) AND owner_accounts.revision = sqlc.arg(revision)
AND NOT EXISTS (
    SELECT 1 FROM owner_accounts other
    WHERE other.credential_id = sqlc.arg(credential_id) AND other.owner_id <> sqlc.arg(owner_id)
);

-- name: DeleteOwnerSessions :exec
DELETE FROM owner_sessions WHERE owner_id = ?;

-- name: PurgeExpiredSessions :exec
DELETE FROM owner_sessions WHERE expires_ns <= ?;

-- name: CreateOwnerSession :exec
INSERT INTO owner_sessions (id, owner_id, token_digest, expires_ns) VALUES (?, ?, ?, ?);

-- name: SessionByDigest :one
SELECT p.handle, s.id, s.expires_ns
FROM owner_sessions s JOIN owner_accounts p ON p.owner_id = s.owner_id
WHERE s.token_digest = sqlc.arg(token_digest) AND s.expires_ns > sqlc.arg(now_ns);

-- name: DeleteSession :exec
DELETE FROM owner_sessions WHERE token_digest = ?;
