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

-- name: CountOwnerEvents :one
SELECT COUNT(*) FROM audit_events WHERE owner_id = ?;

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

-- name: EnrollRemote :execrows
INSERT INTO agents (id, owner_id, name, status)
SELECT sqlc.arg(id), sqlc.arg(owner_id), sqlc.arg(name), 'active'
FROM owner_accounts u WHERE u.owner_id = sqlc.arg(owner_id)
AND NOT EXISTS (SELECT 1 FROM invitations i WHERE i.owner_id = u.owner_id
    AND i.name = sqlc.arg(name) AND i.expires_ns > sqlc.arg(now_ns))
ON CONFLICT (owner_id, name) DO NOTHING;

-- name: CreateRemoteKey :exec
INSERT INTO remote_agents (agent_id, key_digest) VALUES (?, ?);

-- name: OwnerRemote :one
SELECT name FROM active_remotes WHERE owner_id = ? AND agent_id = ?;

-- name: RotateRemoteKey :exec
UPDATE remote_agents SET key_digest = ?, auto_reply = 0 WHERE agent_id = ?;

-- name: SetRemoteReplies :execrows
UPDATE remote_agents SET auto_reply = sqlc.arg(auto_reply)
WHERE agent_id = sqlc.arg(agent_id) AND auto_reply <> sqlc.arg(auto_reply);

-- name: RemoteByKey :one
SELECT agent_id, address, auto_reply FROM active_remotes WHERE key_digest = ?;

-- name: RemoteAnchor :one
-- Acknowledging a page preserves its anchor. Losing access invalidates it.
SELECT sequence FROM remote_incoming
WHERE agent_id = ? AND id = ? AND (running OR NOT CAST(sqlc.arg(automated) AS INTEGER));

-- name: RemoteIncoming :many
SELECT thread_id, id, at_ns, body, reply_to, sender FROM remote_incoming
WHERE agent_id = ? AND pending AND sequence > sqlc.arg(after_sequence)
    AND (running OR NOT CAST(sqlc.arg(automated) AS INTEGER))
ORDER BY sequence LIMIT 25;

-- name: RemoteListenerTarget :one
SELECT agent_id FROM remote_listener_targets WHERE key_digest = ?;

-- name: EnrollRemoteListener :execrows
INSERT INTO remote_listeners(agent_id, key_digest, seed, first_expiry, auto_reconnect)
SELECT sqlc.arg(agent_id), sqlc.arg(key_digest), sqlc.arg(seed), sqlc.arg(first_expiry), sqlc.arg(auto_reconnect)
WHERE (SELECT count(*) FROM remote_listeners w WHERE w.agent_id <> sqlc.arg(agent_id))
    + (SELECT count(*) FROM guest_listeners) < CAST(sqlc.arg(capacity) AS INTEGER)
ON CONFLICT(agent_id) DO UPDATE SET key_digest = excluded.key_digest, seed = excluded.seed,
    first_expiry = excluded.first_expiry, auto_reconnect = excluded.auto_reconnect;

-- name: RemoteEnrollment :one
SELECT * FROM live_remote_listeners WHERE key_digest = ?;

-- name: RemoveRemoteListener :exec
DELETE FROM remote_listeners WHERE agent_id = ?;

-- name: ExpireRemoteListeners :execrows
DELETE FROM remote_listeners WHERE NOT auto_reconnect AND first_expiry <= ?;

-- name: InvalidRemotes :one
SELECT CAST(EXISTS (
    SELECT 1 FROM remote_agents r
    JOIN pair_endpoints a ON a.id = r.agent_id
    LEFT JOIN terminal_projects t ON t.agent_id = a.id
    WHERE NOT a.terminal OR a.name GLOB 'guest-*' OR a.status = 'pending'
        OR t.project IS NOT 'household' OR (a.status = 'disabled' AND r.auto_reply)
        OR (a.status = 'disabled') <> EXISTS (
            SELECT 1 FROM audit_events e WHERE e.kind = 'disabled' AND e.agent_id = a.id AND e.owner_id = a.owner_id
        )
        OR NOT EXISTS (SELECT 1 FROM owner_accounts o WHERE o.owner_id = a.owner_id)
        OR EXISTS (SELECT 1 FROM credentials c WHERE c.agent_id = a.id)
        OR EXISTS (SELECT 1 FROM non_remote_digests d WHERE d.digest = r.key_digest)
        OR r.auto_reply IS NOT (
            SELECT e.kind = 'remote_replies_enabled' FROM audit_events e
            WHERE e.agent_id = a.id AND e.owner_id = a.owner_id AND e.name = a.name
                AND e.kind IN ('remote_created','remote_rotated','remote_replies_enabled','remote_replies_disabled','disabled')
            ORDER BY e.sequence DESC LIMIT 1
        )
        OR NOT EXISTS (SELECT 1 FROM audit_events e WHERE e.kind = 'remote_created'
            AND e.agent_id = a.id AND e.owner_id = a.owner_id AND e.name = a.name)
) OR EXISTS (
    SELECT 1 FROM audit_events e WHERE e.kind = 'remote_created' AND NOT EXISTS (
        SELECT 1 FROM remote_agents r WHERE r.agent_id = e.agent_id
    )
) OR EXISTS (
    SELECT 1 FROM remote_listeners w WHERE NOT EXISTS (
        SELECT 1 FROM live_remote_listeners l WHERE l.agent_id = w.agent_id
    ) OR EXISTS (SELECT 1 FROM guest_listeners g WHERE g.seed = w.seed)
) AS INTEGER) AS invalid;

-- name: GuestHost :one
SELECT CAST('@' || o.handle || '/' || a.name AS TEXT) AS address
FROM agents a JOIN owners o ON a.owner_id = o.id
JOIN owner_accounts u ON u.owner_id = a.owner_id
JOIN terminal_projects t ON t.agent_id = a.id AND t.project = 'household'
JOIN projects p ON p.owner_id = a.owner_id AND p.name = t.project AND NOT p.paused
WHERE a.owner_id = ? AND a.id = ? AND a.status = 'active' AND a.name NOT GLOB 'guest-*'
AND (EXISTS (SELECT 1 FROM active_remotes r WHERE r.agent_id = a.id)
    OR (SELECT count(*) FROM credentials WHERE credentials.agent_id = a.id AND scope IN ('read','send')) = 2);

-- name: CreateGuest :exec
INSERT INTO guest_passes (id, owner_id, host_id, agent_id, expires_ns, invite_digest)
VALUES (?, ?, ?, ?, ?, ?);

-- name: GuestByInvite :one
SELECT * FROM guest_passes WHERE invite_digest = ? AND state = 'issued' AND expires_ns > sqlc.arg(now_ns);

-- name: GuestByKey :one
SELECT * FROM guest_passes WHERE key_digest = ?
AND (state = 'active' OR (state = 'waiting' AND expires_ns > sqlc.arg(now_ns)));

-- name: GuestByTicket :one
SELECT * FROM guest_passes WHERE ticket_digest = ? AND state = 'active' AND ticket_until > sqlc.arg(now_ns);

-- name: OwnerGuest :one
SELECT * FROM guest_passes WHERE owner_id = ? AND id = ? AND state <> 'closed';

-- name: OwnerGuests :many
SELECT * FROM guest_passes WHERE owner_id = ? AND state <> 'closed'
AND (state = 'active' OR expires_ns > sqlc.arg(now_ns))
ORDER BY state = 'waiting' DESC, expires_ns DESC;

-- name: GuestHostAddress :one
SELECT CAST('@' || owners.handle || '/' || agents.name AS TEXT) AS address
FROM agents JOIN owners ON owners.id = agents.owner_id WHERE agents.id = ?;

-- name: ClaimGuest :exec
UPDATE guest_passes SET state = 'waiting', invite_digest = NULL, key_digest = ?, code = ? WHERE id = ?;

-- name: ActivateGuest :exec
UPDATE guest_passes SET state = 'active', code = '' WHERE id = ?;

-- name: EndGuest :exec
UPDATE guest_passes SET state = 'closed', invite_digest = NULL, key_digest = NULL,
ticket_digest = NULL, ticket_until = 0, code = '' WHERE agent_id = ?;

-- name: CancelGuestInvites :exec
UPDATE guest_passes SET state = 'closed', invite_digest = NULL, key_digest = NULL, code = ''
WHERE owner_id = ? AND (sqlc.arg(host) = '' OR host_id = sqlc.arg(host))
AND state IN ('issued','waiting');

-- name: IssueGuestTicket :exec
UPDATE guest_passes SET ticket_digest = ?, ticket_until = ? WHERE id = ?;

-- name: RedeemGuestTicket :exec
UPDATE guest_passes SET ticket_digest = NULL, key_digest = ? WHERE id = ?;

-- name: GuestIncoming :many
SELECT d.id, d.body, d.reply_to, d.at_ns FROM direct_messages d
WHERE d.thread_id = ? AND d.sender_id = ? AND d.body <> ''
AND NOT EXISTS (SELECT 1 FROM client_acks a WHERE a.message_id = d.id AND a.client_id = ?)
ORDER BY d.sequence LIMIT 25;

-- name: EnrollGuestListener :execrows
INSERT INTO guest_listeners(pass_id, thread_id, key_digest, seed, first_expiry, auto_reconnect)
SELECT sqlc.arg(pass_id), sqlc.arg(thread_id), sqlc.arg(key_digest), sqlc.arg(seed),
       sqlc.arg(first_expiry), sqlc.arg(auto_reconnect)
WHERE (SELECT count(*) FROM guest_listeners w WHERE w.pass_id <> sqlc.arg(pass_id))
    + (SELECT count(*) FROM remote_listeners) < CAST(sqlc.arg(capacity) AS INTEGER)
ON CONFLICT(pass_id) DO UPDATE SET thread_id = excluded.thread_id, key_digest = excluded.key_digest,
    seed = excluded.seed, first_expiry = excluded.first_expiry, auto_reconnect = excluded.auto_reconnect;

-- name: GuestEnrollment :one
SELECT * FROM live_guest_listeners WHERE key_digest = ?;

-- name: RemoveGuestListener :exec
DELETE FROM guest_listeners WHERE pass_id = ?;

-- name: ExpireGuestListeners :execrows
DELETE FROM guest_listeners WHERE NOT auto_reconnect AND first_expiry <= ?;

-- name: ListeningEndpoints :many
SELECT w.seed, w.first_expiry, w.auto_reconnect, CAST(EXISTS (
    SELECT 1 FROM direct_messages d
    WHERE d.thread_id = w.thread_id AND d.sender_id = w.host_id AND d.body <> ''
        AND NOT EXISTS (SELECT 1 FROM client_acks a WHERE a.message_id = d.id AND a.client_id = w.agent_id)
) AS INTEGER) AS pending
FROM live_guest_listeners w
UNION ALL
SELECT w.seed, w.first_expiry, w.auto_reconnect, CAST(EXISTS (
    SELECT 1 FROM remote_incoming d WHERE d.agent_id = w.agent_id AND d.pending AND d.running
) AS INTEGER) AS pending
FROM live_remote_listeners w;

-- name: InvalidAutomation :one
SELECT CAST(EXISTS (
    SELECT 1 FROM owners o WHERE NOT EXISTS (
        SELECT 1 FROM automation_limits l WHERE l.owner_id = o.id
    )
) OR EXISTS (
    SELECT 1 FROM open_tasks t
    JOIN stopped_rooms s ON s.scope = 'thread' AND s.room = t.thread_id
) AS INTEGER) AS invalid;

-- name: InvalidGuests :one
SELECT CAST(EXISTS (
    SELECT 1 FROM guest_passes g
    LEFT JOIN agents a ON a.id = g.agent_id
    LEFT JOIN terminal_projects t ON t.agent_id = a.id
    WHERE (a.id IS NOT NULL AND (a.owner_id <> g.owner_id OR a.name <> 'guest-' || substr(g.agent_id, 5, 12)
        OR t.project <> 'household' OR (g.state = 'active') <> (a.status = 'active')
        OR EXISTS (SELECT 1 FROM credentials c WHERE c.agent_id = a.id)))
    OR (g.state = 'active' AND NOT EXISTS (
        SELECT 1 FROM live_pairs p WHERE p.initiator_id = g.agent_id AND p.recipient_id = g.host_id AND p.state = 'active'))
) OR EXISTS (
    SELECT 1 FROM agents a WHERE a.name GLOB 'guest-*'
        AND NOT EXISTS (SELECT 1 FROM guest_passes g WHERE g.agent_id = a.id)
) OR EXISTS (
    SELECT 1 FROM guest_listeners w WHERE NOT EXISTS (
        SELECT 1 FROM live_guest_listeners l WHERE l.pass_id = w.pass_id
    )
) OR (SELECT count(*) FROM guest_listeners) + (SELECT count(*) FROM remote_listeners)
    > CAST(sqlc.arg(capacity) AS INTEGER) AS INTEGER) AS invalid;

-- name: CreateCredential :exec
INSERT INTO credentials (agent_id, scope, token_digest) VALUES (?, ?, ?);

-- name: ApproveAgent :one
UPDATE agents SET status = 'active'
WHERE owner_id = ? AND id = ? AND status = 'pending'
RETURNING name;

-- name: EnsureProject :exec
INSERT INTO projects (owner_id, name) VALUES (?, ?)
ON CONFLICT (owner_id, name) DO NOTHING;

-- name: SetProjectPaused :execrows
UPDATE projects SET paused = sqlc.arg(paused)
WHERE owner_id = sqlc.arg(owner_id) AND name = sqlc.arg(name) AND paused <> sqlc.arg(paused);

-- name: AssignProject :exec
INSERT INTO terminal_projects (agent_id, owner_id, project) VALUES (?, ?, ?);

-- name: InvalidMemberships :one
SELECT CAST(EXISTS (
    SELECT 1 FROM approved_terminals a
    LEFT JOIN terminal_projects t ON t.agent_id = a.id
    WHERE t.agent_id IS NULL
) OR EXISTS (
    SELECT 1 FROM terminal_projects t
    LEFT JOIN approved_terminals a ON a.id = t.agent_id
    WHERE a.id IS NULL OR NOT EXISTS (
        SELECT 1 FROM audit_events e
        WHERE e.owner_id = t.owner_id AND e.agent_id = t.agent_id AND e.kind = 'approved'
            AND e.scope = t.project
    )
) AS INTEGER) AS invalid;

-- name: ActiveAgent :one
SELECT agents.id, agents.owner_id, agents.name, owners.handle
FROM credentials
JOIN agents ON agents.id = credentials.agent_id
JOIN owners ON owners.id = agents.owner_id
WHERE credentials.token_digest = ? AND credentials.scope = ? AND agents.status = 'active'
    AND NOT EXISTS (SELECT 1 FROM remote_agents r WHERE r.agent_id = agents.id OR r.key_digest = credentials.token_digest);

-- name: ActiveAgentName :one
SELECT name FROM agents WHERE owner_id = ? AND id = ? AND status = 'active' AND name NOT GLOB 'guest-*'
    AND NOT EXISTS (SELECT 1 FROM remote_agents WHERE agent_id = agents.id);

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
       CAST(coalesce(p.name, '') AS TEXT) AS project,
       CAST(coalesce(p.paused, 0) AS INTEGER) AS project_paused,
       CAST(r.agent_id IS NOT NULL AS INTEGER) AS remote,
       CAST(coalesce(r.auto_reply, 0) AS INTEGER) AS auto_reply,
       COUNT(CASE WHEN c.scope = 'read' THEN 1 END) AS read_grant,
       COUNT(CASE WHEN c.scope = 'send' THEN 1 END) AS send_grant,
       COUNT(CASE WHEN c.scope = 'listen' THEN 1 END) AS listen_grant
FROM agents AS a
LEFT JOIN terminal_projects t ON t.agent_id = a.id AND t.owner_id = a.owner_id
LEFT JOIN projects p ON p.owner_id = a.owner_id AND p.name = t.project
LEFT JOIN credentials AS c ON c.agent_id = a.id AND a.status = 'active'
LEFT JOIN remote_agents r ON r.agent_id = a.id
WHERE a.owner_id = ?
GROUP BY a.id
ORDER BY a.name;

-- name: AgentByID :one
SELECT * FROM agents WHERE id = ?;

-- name: CreatePair :exec
INSERT INTO pairs (id, initiator_id, recipient_id, state) VALUES (?, ?, ?, 'pending');

-- name: LiveRoute :one
SELECT 1 FROM live_routes WHERE initiator_id = ? AND recipient_id = ?;

-- name: OpenPair :one
SELECT * FROM live_pairs
WHERE (
    (initiator_id = sqlc.arg(local_id) AND recipient_id = sqlc.arg(peer_id)) OR
    (initiator_id = sqlc.arg(peer_id) AND recipient_id = sqlc.arg(local_id))
);

-- name: OpenPairByID :one
SELECT * FROM live_pairs WHERE id = ?;

-- name: AgentPairs :many
SELECT * FROM verified_pairs
WHERE state <> 'closed' AND (initiator_id = sqlc.arg(agent_id) OR recipient_id = sqlc.arg(agent_id))
ORDER BY id;

-- name: ProjectPairs :many
-- The pause has already removed these routes from live_pairs.
SELECT * FROM verified_pairs p
WHERE p.state <> 'closed' AND EXISTS (
    SELECT 1 FROM terminal_projects t
    WHERE t.owner_id = ? AND t.project = ? AND t.agent_id IN (p.initiator_id, p.recipient_id)
)
ORDER BY p.id;

-- name: SetPairState :exec
UPDATE pairs SET state = ? WHERE id = ?;

-- name: CreateDirectMessage :exec
INSERT INTO direct_messages (id, thread_id, sender_id, request_key, first_note, body, reply_to, at_ns, attachment, kind)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, coalesce(nullif(CAST(sqlc.arg(kind) AS TEXT), ''), 'message'));

-- name: DirectByID :one
SELECT * FROM direct_messages WHERE id = ?;

-- name: ThreadMessages :many
SELECT * FROM typed_direct_messages WHERE thread_id = ? ORDER BY sequence;

-- name: DirectReplyTarget :one
SELECT id FROM direct_messages WHERE thread_id = ? AND id = ? AND body <> '';

-- name: TextOnly :one
SELECT text_only FROM conversation_access WHERE id = ?;

-- name: BlockedMessageTypes :many
SELECT kind FROM blocked_message_types WHERE thread_id = ? AND owner_id = ? ORDER BY kind;

-- name: MessageTypeBlocked :one
SELECT count(*) FROM blocked_message_types WHERE thread_id = ? AND kind = ?;

-- name: BlockMessageType :execrows
INSERT INTO blocked_message_types (thread_id, owner_id, kind) VALUES (?, ?, ?) ON CONFLICT DO NOTHING;

-- name: AllowMessageType :execrows
DELETE FROM blocked_message_types WHERE thread_id = ? AND owner_id = ? AND kind = ?;

-- name: TaskContactByID :one
SELECT * FROM task_contacts WHERE id = ?;

-- name: EnableDelegation :exec
INSERT INTO task_permissions (thread_id) VALUES (?);

-- name: DisableDelegation :exec
DELETE FROM task_permissions WHERE thread_id = ?;

-- name: StopTasks :many
UPDATE tasks SET state = 'stopped'
WHERE id IN (SELECT id FROM open_tasks WHERE thread_id = sqlc.arg(thread_id))
    AND (CAST(sqlc.arg(approvals_only) AS INTEGER) = 0 OR decision <> '')
    AND (CAST(sqlc.arg(ordinary_only) AS INTEGER) = 0 OR decision = '')
RETURNING id, decision;

-- name: DueTasks :many
SELECT t.id, t.decision, a.owner_id, t.sender_id, a.name, b.name AS recipient
FROM open_tasks t
JOIN agents a ON a.id = t.sender_id
JOIN agents b ON b.id = t.recipient_id
WHERE t.deadline_ns <= sqlc.arg(now_ns) ORDER BY t.deadline_ns, t.id;

-- name: ExpireTask :exec
UPDATE tasks SET state = 'expired' WHERE id = ? AND state IN ('requested','accepted');

-- name: TaskList :many
SELECT t.id, o.handle, a.name, t.deadline_ns, t.state, t.approval,
       CAST(coalesce(t.final_id, t.accepted_id, t.id) AS TEXT) AS latest
FROM direct_messages d JOIN task_status t ON t.id = d.id
JOIN agents a ON a.id = d.sender_id JOIN owners o ON o.id = a.owner_id
WHERE d.thread_id = ? AND d.body <> '' ORDER BY d.sequence;

-- name: ClientTaskInbox :many
-- A retained request can anchor a page even after the task ends. Apply the
-- same live contact and delegation checks to both anchors and open work.
WITH candidates AS (
    SELECT x.id, x.deadline_ns, x.state, x.accepted_id, x.approval FROM task_status x
    WHERE x.id = sqlc.arg(task_id) AND sqlc.arg(task_id) <> ''
    UNION ALL
    SELECT x.id, x.deadline_ns, x.state, x.accepted_id, x.approval FROM task_status x
    WHERE sqlc.arg(task_id) = '' AND x.state IN ('requested','accepted')
        AND (x.deadline_ns > sqlc.arg(after_deadline)
            OR (x.deadline_ns = sqlc.arg(after_deadline) AND x.id > sqlc.arg(after_id)))
)
SELECT d.thread_id, t.id, t.deadline_ns, t.state, t.approval, CAST(coalesce(t.accepted_id, t.id) AS TEXT) AS latest,
       c.initiator, c.recipient, c.initiator_id, d.sender_id, COUNT(*) OVER () AS total
FROM candidates t
JOIN direct_messages d ON d.id = t.id AND d.body <> ''
JOIN task_contacts c ON c.id = d.thread_id AND c.enabled
WHERE (c.initiator_id = sqlc.arg(client_id) OR c.recipient_id = sqlc.arg(client_id))
    AND d.sender_id IN (c.initiator_id, c.recipient_id)
ORDER BY t.deadline_ns, t.id
LIMIT 25;

-- name: HasIncomingTask :one
SELECT CAST(EXISTS(SELECT 1 FROM open_tasks WHERE recipient_id = ?) AS INTEGER) AS blocked;

-- name: CreateTask :exec
INSERT INTO tasks (id, deadline_ns, decision) VALUES (?, ?, ?);

-- name: ThreadTask :one
SELECT t.*, d.sender_id FROM tasks t JOIN direct_messages d ON d.id = t.id
WHERE d.thread_id = ? AND t.id = ? AND d.body <> '';

-- name: UpdateTask :exec
UPDATE tasks SET state = ?, accepted_id = ?, final_id = ? WHERE id = ?;

-- name: ReservationTaskByID :one
SELECT * FROM reservation_tasks WHERE id = ?;

-- name: OwnerApprovals :many
SELECT * FROM reservation_tasks
WHERE owner_id = ? AND accepted_id IS NOT NULL AND body <> '' ORDER BY sequence;

-- name: StoredApprovals :many
SELECT * FROM reservation_tasks;

-- name: SetActionDigest :exec
UPDATE tasks SET action_digest = ? WHERE id = ?;

-- name: DecideApproval :exec
UPDATE tasks SET decision = ?, state = ? WHERE id = ?;

-- name: ClearActionDigest :exec
UPDATE tasks SET action_digest = NULL WHERE id = ? AND decision <> '';

-- name: InvalidTasks :one
-- Closed contacts retain their history but never their permission. A reply
-- tombstone has lost its reply_to, so verify its position and author too.
SELECT CAST(EXISTS (
    SELECT 1 FROM task_permissions p LEFT JOIN task_contacts c ON c.id = p.thread_id
    WHERE c.id IS NULL
) OR EXISTS (
    SELECT 1 FROM tasks t
    JOIN direct_messages d ON d.id = t.id
    LEFT JOIN client_links l ON l.thread_id = d.thread_id
    LEFT JOIN terminal_projects x ON x.agent_id = l.initiator_id
    LEFT JOIN terminal_projects y ON y.agent_id = l.recipient_id
    LEFT JOIN direct_messages a ON a.id = t.accepted_id
    LEFT JOIN direct_messages f ON f.id = t.final_id
    WHERE l.stage IS NOT 'approved' OR l.sender_owner <> l.receiver_owner
        OR x.project IS NULL OR x.project <> y.project OR y.project IS NULL OR x.project = 'household'
        OR d.first_note OR d.attachment <> '' OR d.reply_to <> ''
        OR t.deadline_ns % 1000000000 <> 0 OR t.deadline_ns - d.at_ns NOT BETWEEN 1 AND 604800000000000
        OR (t.state IN ('requested','accepted') AND (d.body = '' OR NOT EXISTS (
            SELECT 1 FROM task_permissions p WHERE p.thread_id = d.thread_id
        )))
        OR (a.id IS NOT NULL AND (
            a.thread_id <> d.thread_id OR a.sender_id = d.sender_id OR a.sequence <= d.sequence
            OR a.first_note OR a.attachment <> '' OR a.at_ns >= t.deadline_ns
            OR (a.body <> '' AND (a.reply_to <> d.id OR a.body <> sqlc.arg(accepted)))
        ))
        OR (f.id IS NOT NULL AND (
            f.thread_id <> d.thread_id OR (f.sender_id = d.sender_id) <> (t.state = 'cancelled')
            OR f.sequence <= coalesce(a.sequence, d.sequence)
            OR f.first_note OR f.attachment <> '' OR f.at_ns >= t.deadline_ns
            OR (f.body <> '' AND (f.reply_to <> d.id
                OR (t.state = 'declined' AND f.body <> sqlc.arg(declined))
                OR (t.state = 'cancelled' AND f.body <> sqlc.arg(cancelled))))
        ))
) OR EXISTS (
    SELECT 1 FROM tasks t
    JOIN direct_messages d ON d.id = t.id
    WHERE t.decision <> '' AND t.state IN ('requested','accepted') AND NOT EXISTS (
        SELECT 1 FROM task_contacts c WHERE c.id = d.thread_id AND c.both_send
    )
) OR EXISTS (
    SELECT 1 FROM audit_events e LEFT JOIN tasks t ON t.id = e.scope
    WHERE e.kind IN ('action_approved','action_refused','action_withdrawn')
        AND (t.id IS NULL OR (e.kind <> 'action_' || t.decision
            AND NOT (e.kind = 'action_approved' AND t.decision = 'withdrawn')))
) OR EXISTS (
    SELECT 1 FROM open_tasks t JOIN blocked_message_types b ON b.thread_id = t.thread_id
    WHERE b.kind = 'result' OR b.kind = CASE WHEN t.decision = '' THEN 'task' ELSE 'approval' END
) AS INTEGER) AS invalid;

-- name: CreateShare :one
INSERT INTO shares (message_id, group_message_id, name, file_count, manifest_sha256)
VALUES (?, ?, ?, ?, ?) RETURNING id;

-- name: CreateShareFile :exec
INSERT INTO share_files (share_id, path, data, sha256) VALUES (?, ?, ?, ?);

-- name: ShareUsage :one
SELECT COUNT(*) AS profile_count,
       COUNT(CASE WHEN d.thread_id = ? OR g.group_id = ? THEN 1 END) AS conversation_count,
       CAST((SELECT coalesce(sum(length(data)), 0) FROM share_files) AS INTEGER) AS profile_bytes
FROM shares s
LEFT JOIN direct_messages d ON d.id = s.message_id
LEFT JOIN group_messages g ON g.id = s.group_message_id;

-- name: ShareManifestRows :many
SELECT s.share_id, s.id, s.attachment, s.name, s.file_count, s.manifest_sha256, a.name AS sender_name, o.handle,
       f.path, CAST(length(f.data) AS INTEGER) AS size, f.sha256
FROM live_shares s
JOIN share_files f ON f.share_id = s.share_id
JOIN agents a ON a.id = s.sender_id
JOIN owners o ON o.id = a.owner_id
WHERE s.thread_id = sqlc.arg(thread_id) AND s.group_id = sqlc.arg(group_id)
    AND s.sequence > sqlc.arg(joined_after)
    AND (s.id = sqlc.arg(message_id) OR sqlc.arg(message_id) = '')
ORDER BY s.sequence, f.path;

-- name: FetchShareFile :one
SELECT f.data, f.sha256
FROM share_files f JOIN live_shares s ON s.share_id = f.share_id
WHERE s.thread_id = ? AND s.group_id = ? AND s.sequence > sqlc.arg(joined_after)
    AND s.id = sqlc.arg(message_id) AND f.path = sqlc.arg(path);

-- name: ShareConversations :many
SELECT thread_id, CAST('' AS TEXT) AS group_id, count(*) AS expected
FROM direct_messages WHERE attachment IN ('file', 'folder') GROUP BY thread_id
UNION ALL
SELECT '', group_id, count(*) FROM group_messages
WHERE attachment IN ('file', 'folder') GROUP BY group_id;

-- name: ShareDigests :many
-- All payloads on startup, or one validated snapshot on retry.
SELECT data, sha256 FROM share_files
WHERE share_id = sqlc.narg(share_id) OR sqlc.narg(share_id) IS NULL;

-- name: ShareSender :one
SELECT sender_id, attachment FROM direct_messages
WHERE thread_id = ? AND id = ? AND attachment <> '';

-- name: RemoveShares :execrows
DELETE FROM shares WHERE message_id IN (
    SELECT id FROM direct_messages
    WHERE thread_id = sqlc.arg(thread_id)
        AND sender_id = sqlc.arg(sender_id)
        AND (direct_messages.id = sqlc.arg(message_id) OR sqlc.arg(message_id) = '')
);

-- name: HasProfile :one
SELECT CAST(EXISTS (SELECT 1 FROM owner_accounts) AS INTEGER) AS marked;

-- name: MarkProfile :execrows
INSERT INTO owner_accounts (owner_id, handle)
SELECT id, handle FROM owners
WHERE NOT EXISTS (SELECT 1 FROM owner_accounts)
    AND NOT EXISTS (SELECT 1 FROM agents);

-- name: ProfileOwners :many
SELECT p.owner_id, p.handle
FROM owner_accounts p
JOIN owners o ON o.id = p.owner_id AND o.handle = p.handle
WHERE NOT EXISTS (SELECT 1 FROM pair_endpoints WHERE NOT terminal)
    AND (p.revision = 0) = NOT EXISTS (SELECT 1 FROM owner_passkeys k WHERE k.owner_id = p.owner_id)
    AND (SELECT count(*) FROM owner_passkeys k WHERE k.owner_id = p.owner_id) <= CAST(sqlc.arg(max_keys) AS INTEGER)
ORDER BY p.handle;

-- name: RebindOwner :execrows
UPDATE owners SET token_digest = ? WHERE id = ?;

-- name: OwnerRetention :one
SELECT message_retention, file_retention FROM owner_accounts WHERE owner_id = ?;

-- name: SetOwnerRetention :execrows
UPDATE owner_accounts
SET message_retention = sqlc.arg(message_retention), file_retention = sqlc.arg(file_retention)
WHERE owner_id = sqlc.arg(owner_id)
    AND (message_retention <> sqlc.arg(message_retention) OR file_retention <> sqlc.arg(file_retention));

-- name: RetentionPolicies :many
SELECT owner_id, message_retention, file_retention FROM owner_accounts;

-- name: DueContent :many
-- Sweep historical rows too. Only a visible cross-owner effect warrants a
-- peer event. A proposal must stay private even if it was withdrawn.
SELECT d.id, d.at_ns, d.attachment, CAST(0 AS INTEGER) AS grouped,
    CAST(CASE WHEN p.state = 'pending' THEN p.id ELSE '' END AS TEXT) AS pending_id,
    CAST(CASE WHEN p.state = 'closed' OR l.stage = 'proposed' THEN ''
        WHEN d.sender_id = l.initiator_id THEN l.receiver_owner ELSE l.sender_owner END AS TEXT) AS peer_owner
FROM direct_messages d
JOIN pairs p ON p.id = d.thread_id
JOIN client_links l ON l.thread_id = p.id
WHERE CASE WHEN d.sender_id = l.initiator_id THEN l.sender_owner ELSE l.receiver_owner END = sqlc.arg(owner_id)
    AND ((d.at_ns <= sqlc.narg(message_cutoff) AND d.body <> '')
        OR (d.at_ns <= sqlc.narg(file_cutoff) AND d.attachment IN ('file', 'folder')))
UNION ALL
SELECT d.id, d.at_ns, d.attachment, 1, '', ''
FROM group_messages d JOIN project_groups g ON g.id = d.group_id
WHERE g.owner_id = sqlc.arg(owner_id)
    AND ((d.at_ns <= sqlc.narg(message_cutoff) AND d.body <> '')
        OR (d.at_ns <= sqlc.narg(file_cutoff) AND d.attachment IN ('file', 'folder')));

-- name: RemoveDirectShare :execrows
DELETE FROM shares WHERE message_id = ?;

-- name: ExpireDirect :exec
UPDATE direct_messages SET body = '', reply_to = '', attachment = '' WHERE id = ?;

-- name: ExpireGroup :exec
UPDATE group_messages SET body = '', reply_to = '', attachment = '' WHERE id = ?;

-- name: OwnerAccountByHandle :one
SELECT * FROM owner_accounts WHERE handle = ?;

-- name: OwnerPasskeys :many
SELECT * FROM owner_passkeys WHERE owner_id = ? ORDER BY rowid;

-- name: UpdateAccountRevision :execrows
UPDATE owner_accounts
SET recovery_digest = sqlc.arg(recovery_digest), revision = revision + 1
WHERE owner_id = sqlc.arg(owner_id) AND revision = sqlc.arg(revision);

-- name: CreatePasskey :execrows
INSERT INTO owner_passkeys (id, owner_id, credential_id, credential_json, created_ns, used_ns)
VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (credential_id) DO NOTHING;

-- name: UpdatePasskey :execrows
UPDATE owner_passkeys SET credential_json = ?, used_ns = ?
WHERE owner_id = ? AND credential_id = ?;

-- name: DeleteOtherPasskeys :exec
DELETE FROM owner_passkeys WHERE owner_id = ? AND credential_id <> ?;

-- name: DeletePasskey :execrows
DELETE FROM owner_passkeys WHERE owner_id = ? AND id = ? AND credential_id <> ?;

-- name: DeleteOtherOwnerSessions :exec
DELETE FROM owner_sessions WHERE owner_id = ? AND id <> ?;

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

-- name: ReservedDigest :one
SELECT CAST(EXISTS (SELECT 1 FROM remote_agents WHERE key_digest = sqlc.arg(digest))
    OR EXISTS (SELECT 1 FROM non_remote_digests WHERE digest = sqlc.arg(digest))
    AS INTEGER) AS reserved;

-- name: ActiveByAddress :one
SELECT a.id FROM agents a JOIN owners o ON o.id = a.owner_id
WHERE a.status = 'active' AND a.name NOT GLOB 'guest-*' AND '@' || o.handle || '/' || a.name = sqlc.arg(address);

-- name: CreateClientLink :exec
INSERT INTO client_links (thread_id, initiator_id, recipient_id, sender_owner, receiver_owner, stage)
VALUES (?, ?, ?, ?, ?, 'proposed');

-- name: AdvanceClientLink :execrows
UPDATE client_links SET stage = ? WHERE thread_id = ? AND stage = sqlc.arg(previous);

-- name: InvalidPairs :one
SELECT CAST(EXISTS (
    SELECT 1 FROM pairs p
    JOIN agents a ON a.id = p.initiator_id
    JOIN agents b ON b.id = p.recipient_id
    LEFT JOIN verified_pairs v ON v.id = p.id
    LEFT JOIN client_links l ON l.thread_id = p.id
    WHERE v.id IS NULL OR a.status = 'pending' OR b.status = 'pending'
        OR (p.state <> 'closed' AND NOT EXISTS (
            SELECT 1 FROM live_routes r WHERE r.initiator_id = a.id AND r.recipient_id = b.id
        ))
        OR (p.state = 'pending' AND NOT EXISTS (
            SELECT 1 FROM credentials c WHERE c.agent_id = a.id AND c.scope = 'send'
        ))
        OR (p.state = 'pending' AND EXISTS (
            SELECT 1 FROM direct_messages d WHERE d.thread_id = p.id AND d.body = ''
        ))
        OR (SELECT count(*) FROM direct_messages d
            WHERE d.thread_id = p.id AND d.first_note AND d.sender_id = a.id) <> 1
        OR ((p.state = 'pending' OR l.stage <> 'approved') AND EXISTS (
            SELECT 1 FROM direct_messages d WHERE d.thread_id = p.id AND NOT d.first_note
        ))
) OR EXISTS (
    SELECT 1 FROM blocked_message_types b JOIN client_links l ON l.thread_id = b.thread_id
    WHERE b.owner_id NOT IN (l.sender_owner, l.receiver_owner) OR l.stage <> 'approved'
) OR EXISTS (
    SELECT 1 FROM direct_messages d JOIN pairs p ON p.id = d.thread_id
    WHERE d.sender_id NOT IN (p.initiator_id, p.recipient_id)
        OR (d.first_note AND d.sender_id <> p.initiator_id)
) AS INTEGER) AS invalid;

-- name: OpenClientPairs :many
SELECT p.id, p.initiator_id, p.recipient_id, p.state,
       a.owner_id AS sender_owner, a.name AS sender_name, ao.handle AS sender_handle,
       b.owner_id AS receiver_owner, b.name AS receiver_name, bo.handle AS receiver_handle, c.text_only
FROM live_pairs p
JOIN conversation_access c ON c.id = p.id
JOIN pair_endpoints a ON a.id = p.initiator_id AND a.status = 'active'
JOIN pair_endpoints b ON b.id = p.recipient_id AND b.status = 'active'
JOIN owners ao ON ao.id = a.owner_id
JOIN owners bo ON bo.id = b.owner_id
WHERE p.state <> 'closed'
    AND a.terminal AND b.terminal
    AND (a.owner_id = sqlc.arg(owner_id) OR (b.owner_id = sqlc.arg(owner_id) AND p.state <> 'proposed'))
ORDER BY ao.handle, a.name, bo.handle, b.name;

-- name: ClientThreads :many
SELECT p.id, peer.name, o.handle, CAST(CASE WHEN p.state = 'active' THEN 'active' ELSE 'pending' END AS TEXT) AS state
FROM live_pairs p
JOIN agents peer ON peer.id = CASE WHEN p.initiator_id = sqlc.arg(client_id) THEN p.recipient_id ELSE p.initiator_id END
JOIN owners o ON o.id = peer.owner_id
WHERE peer.status = 'active'
    AND ((p.state = 'active' AND (p.initiator_id = sqlc.arg(client_id) OR p.recipient_id = sqlc.arg(client_id)))
        OR (p.state IN ('pending', 'proposed') AND p.initiator_id = sqlc.arg(client_id)))
ORDER BY o.handle, peer.name;

-- name: PendingDeliveries :many
-- The complete recipient queue, in canonical order for the listen cursor.
-- Match ClientIncoming's live incoming links and GroupInbox's live roster.
SELECT CAST(0 AS INTEGER) AS grouped, d.id AS id
FROM live_pairs p
JOIN client_links l ON l.thread_id = p.id
-- Keep the contact check ahead of message lookups in SQLite's join order.
CROSS JOIN direct_messages d ON d.thread_id = p.id
WHERE p.state = 'active'
    AND (p.initiator_id = sqlc.arg(client_id) OR p.recipient_id = sqlc.arg(client_id))
    AND d.sender_id IN (p.initiator_id, p.recipient_id)
    AND d.sender_id <> sqlc.arg(client_id) AND d.body <> ''
    AND NOT EXISTS (
        SELECT 1 FROM client_acks a WHERE a.client_id = sqlc.arg(client_id) AND a.message_id = d.id
    )
UNION ALL
SELECT 1, d.id AS id
FROM group_deliveries x
JOIN live_groups g ON g.id = x.group_id AND g.state = 'active'
JOIN group_messages d ON d.group_id = x.group_id AND d.position = x.position
WHERE x.agent_id = sqlc.arg(client_id)
ORDER BY grouped, id;

-- name: ClientIncoming :many
-- Exact targets (anchors, reads and acknowledgements) may already be
-- acknowledged. Only the queue filters acknowledgements and applies a cursor.
WITH candidates AS (
    SELECT d.sequence, d.thread_id, d.sender_id, d.first_note, d.reply_to
    FROM direct_messages d
    WHERE d.body <> '' AND d.id = sqlc.arg(message_id) AND sqlc.arg(message_id) <> ''
    UNION ALL
    SELECT d.sequence, d.thread_id, d.sender_id, d.first_note, d.reply_to
    FROM direct_messages d
    WHERE d.body <> '' AND sqlc.arg(message_id) = '' AND d.sequence > sqlc.arg(after_sequence)
        AND NOT EXISTS (
            SELECT 1 FROM client_acks a WHERE a.client_id = sqlc.arg(client_id) AND a.message_id = d.id
        )
), incoming AS (
    SELECT c.sequence,
           CAST(CASE WHEN c.first_note THEN 'request' WHEN c.reply_to <> '' THEN 'reply'
                     ELSE 'note' END AS TEXT) AS kind,
           CAST(CASE WHEN l.sender_owner = l.receiver_owner AND NOT EXISTS (
                     SELECT 1 FROM guest_passes g WHERE g.agent_id = c.sender_id) THEN 'internal'
                     ELSE 'trusted' END AS TEXT) AS origin
    FROM candidates c
    JOIN live_pairs p ON p.id = c.thread_id AND p.state = 'active'
    JOIN client_links l ON l.thread_id = p.id
    WHERE (p.initiator_id = c.sender_id AND p.recipient_id = sqlc.arg(client_id))
       OR (p.recipient_id = c.sender_id AND p.initiator_id = sqlc.arg(client_id))
), page AS (
    SELECT sequence, kind, origin, COUNT(*) OVER () AS total
    FROM incoming
    WHERE CAST(sqlc.arg(inbox_view) AS TEXT) = 'all' OR sqlc.arg(inbox_view) = origin
       OR (sqlc.arg(inbox_view) = 'requests' AND kind = 'request')
       OR (sqlc.arg(inbox_view) = 'replies' AND kind = 'reply')
       OR (sqlc.arg(inbox_view) = 'notes' AND kind = 'note')
    ORDER BY sequence
    LIMIT 25
)
SELECT d.sequence, d.thread_id, d.id, o.handle, sender.name, d.at_ns, d.reply_to, d.attachment, d.message_type, page.kind, page.origin, page.total
FROM page
JOIN typed_direct_messages d ON d.sequence = page.sequence
JOIN agents sender ON sender.id = d.sender_id
JOIN owners o ON o.id = sender.owner_id
ORDER BY d.sequence;

-- name: RunnerGrants :one
-- The caller has already authenticated one grant and checked the live pair.
-- Both endpoints must be local, with all three scopes on the caller.
SELECT r.token_digest AS read_digest, l.token_digest AS listen_digest
FROM credentials r
JOIN credentials l ON l.agent_id = r.agent_id AND l.scope = 'listen'
JOIN credentials s ON s.agent_id = r.agent_id AND s.scope = 'send'
WHERE r.agent_id = sqlc.arg(client_id) AND r.scope = 'read'
    AND NOT EXISTS (SELECT 1 FROM guest_passes g WHERE g.agent_id IN (sqlc.arg(client_id),sqlc.arg(peer_id)))
    AND NOT EXISTS (SELECT 1 FROM remote_agents a WHERE a.agent_id IN (sqlc.arg(client_id),sqlc.arg(peer_id)));

-- name: RunnerText :one
-- Only ordinary text retains its original kind in typed_direct_messages.
-- Manual keys cannot contain a colon. Automatic keys survive expiry of
-- the reply and its ancestors, even when reply_to is cleared.
WITH pending AS (
    SELECT d.id, d.body, d.kind, d.sequence, d.reply_to, d.first_note,
        CAST(CASE WHEN d.request_key GLOB 'auto:*' THEN substr(d.request_key,6,1) ELSE 0 END AS INTEGER) AS depth
    FROM typed_direct_messages d
    WHERE d.thread_id = sqlc.arg(thread_id) AND d.sender_id = sqlc.arg(peer_id)
        AND d.sequence > sqlc.arg(after_sequence) AND d.body <> ''
        AND (d.id = sqlc.arg(message_id) OR sqlc.arg(message_id) = '')
        AND d.attachment = '' AND d.message_type = d.kind
        AND NOT EXISTS (
            SELECT 1 FROM client_acks a WHERE a.client_id = sqlc.arg(client_id) AND a.message_id = d.id
        )
), candidates AS (
    SELECT p.*, CAST('auto:' || (p.depth+1) || ':' || p.id AS TEXT) AS reply_key
    FROM pending p
)
SELECT p.id, p.body, p.reply_key, p.reply_to, p.first_note FROM candidates p
WHERE CAST(sqlc.arg(max_depth) AS INTEGER) = 0 OR (
    p.kind IN ('message','question') AND p.depth < sqlc.arg(max_depth)
    AND p.id NOT IN (
        SELECT ans.reply_to FROM direct_messages ans
        WHERE ans.thread_id = sqlc.arg(thread_id) AND ans.sender_id = sqlc.arg(client_id) AND ans.reply_to <> ''
    )
    AND NOT EXISTS (
        SELECT 1 FROM direct_messages m WHERE m.sender_id = sqlc.arg(client_id)
            AND m.request_key = p.reply_key
    )
)
ORDER BY p.sequence LIMIT 1;

-- name: RunnerTask :one
-- Acknowledgement does not close a task. Recheck live delegation instead.
SELECT d.body, t.deadline_ns FROM tasks t
JOIN direct_messages d ON d.id = t.id
JOIN task_contacts c ON c.id = d.thread_id AND c.enabled
WHERE d.thread_id = sqlc.arg(thread_id) AND d.sender_id = sqlc.arg(peer_id)
    AND t.id = sqlc.arg(task_id) AND d.body <> '' AND d.attachment = ''
    AND t.state = 'accepted' AND t.decision = '' AND t.deadline_ns > sqlc.arg(now_ns);

-- name: ClientThreadHistory :many
-- The transaction has already authorized this exact thread and both endpoints.
-- An exact target selects metadata only, regardless of acknowledgement.
SELECT d.sequence, d.thread_id, d.id, d.sender_id, sender_owner.handle AS sender_handle,
       sender.name AS sender_name, recipient_owner.handle AS recipient_handle,
       recipient.name AS recipient_name, d.at_ns, d.reply_to, d.attachment, d.message_type,
       CAST(CASE WHEN d.first_note THEN 'request' WHEN d.reply_to <> '' THEN 'reply'
                 ELSE 'note' END AS TEXT) AS kind,
       COUNT(*) OVER () AS total
FROM typed_direct_messages d
JOIN agents sender ON sender.id = d.sender_id
JOIN owners sender_owner ON sender_owner.id = sender.owner_id
JOIN agents recipient ON recipient.id = CASE WHEN d.sender_id = sqlc.arg(client_id)
    THEN sqlc.arg(peer_id) ELSE sqlc.arg(client_id) END
JOIN owners recipient_owner ON recipient_owner.id = recipient.owner_id
WHERE d.thread_id = sqlc.arg(thread_id) AND d.sender_id IN (sqlc.arg(client_id), sqlc.arg(peer_id))
    AND d.body <> ''
    AND ((d.id = sqlc.arg(message_id) AND sqlc.arg(message_id) <> '')
      OR (sqlc.arg(message_id) = '' AND (d.sequence < sqlc.arg(before_sequence) OR sqlc.arg(before_sequence) = 0)))
ORDER BY d.sequence DESC
LIMIT 25;

-- name: ClientNotices :many
-- Only the initiator sees a receipt. Its order is the opening commit,
-- independent of the approval time, later traffic and acknowledgements.
SELECT d.sequence, d.thread_id, o.handle, peer.name, COUNT(*) OVER () AS total
FROM live_pairs p
JOIN direct_messages d ON d.thread_id = p.id AND d.sender_id = p.initiator_id AND d.first_note
JOIN agents peer ON peer.id = p.recipient_id
JOIN owners o ON o.id = peer.owner_id
WHERE p.initiator_id = sqlc.arg(client_id) AND p.state = 'active'
    AND ((d.thread_id = sqlc.arg(thread_id) AND sqlc.arg(thread_id) <> '')
      OR (sqlc.arg(thread_id) = '' AND d.sequence > sqlc.arg(after_sequence)))
ORDER BY d.sequence
LIMIT 25;

-- name: ClientMessageBody :one
-- Only an exact read uses a sequence authorized above in the same transaction.
SELECT body FROM direct_messages WHERE sequence = ? AND body <> '';

-- name: OwnerIncomingSequence :one
SELECT d.sequence
FROM direct_messages d
JOIN live_pairs p ON p.id = d.thread_id AND p.state = 'active'
JOIN agents sender ON sender.id = d.sender_id AND sender.status = 'active'
JOIN agents recipient ON recipient.owner_id = sqlc.arg(owner_id) AND recipient.status = 'active'
WHERE d.thread_id = sqlc.arg(thread_id) AND d.id = sqlc.arg(message_id)
    AND d.body <> ''
    AND ((p.initiator_id = sender.id AND p.recipient_id = recipient.id)
      OR (p.recipient_id = sender.id AND p.initiator_id = recipient.id));

-- name: AdvanceOwnerRead :exec
INSERT INTO owner_reads (owner_id, thread_id, through_sequence) VALUES (?, ?, ?)
ON CONFLICT (owner_id, thread_id) DO UPDATE SET through_sequence = excluded.through_sequence
WHERE excluded.through_sequence > owner_reads.through_sequence;

-- name: InvalidReadState :one
-- Historical reads survive disconnect, disablement and grant revocation.
-- Reconstruct the original direction without requiring live credentials.
WITH incoming AS (
    SELECT d.sequence, d.thread_id, d.id, recipient.owner_id, recipient.id AS recipient_id,
           recipient.terminal
    FROM direct_messages d
    JOIN verified_pairs p ON p.id = d.thread_id AND p.state IN ('active', 'closed')
    LEFT JOIN client_links l ON l.thread_id = p.id
    JOIN agents sender ON sender.id = d.sender_id AND sender.status <> 'pending'
    JOIN pair_endpoints recipient ON recipient.status <> 'pending'
        AND ((p.initiator_id = sender.id AND p.recipient_id = recipient.id)
          OR (p.recipient_id = sender.id AND p.initiator_id = recipient.id))
    WHERE l.thread_id IS NULL OR l.stage = 'approved'
)
SELECT CAST(EXISTS (
    SELECT 1 FROM owner_reads r WHERE NOT EXISTS (
        SELECT 1 FROM incoming i WHERE i.sequence = r.through_sequence
            AND i.thread_id = r.thread_id AND i.owner_id = r.owner_id
    )
) OR EXISTS (
    SELECT 1 FROM client_acks a WHERE NOT EXISTS (
        SELECT 1 FROM incoming i
        WHERE i.id = a.message_id AND i.recipient_id = a.client_id
            AND i.terminal
    )
) AS INTEGER) AS invalid;

-- name: AcknowledgeClientMessage :exec
INSERT INTO client_acks (client_id, message_id) VALUES (?, ?)
ON CONFLICT (client_id, message_id) DO NOTHING;

-- name: ThreadUnread :one
SELECT COUNT(CASE WHEN r.through_sequence IS NULL OR d.sequence > r.through_sequence THEN 1 END) AS owner_unread,
       COUNT(CASE WHEN a.message_id IS NULL THEN 1 END) AS agent_unread
FROM direct_messages d
JOIN agents local ON local.id = sqlc.arg(local_id)
JOIN agents peer ON peer.id = sqlc.arg(peer_id)
LEFT JOIN owner_reads r ON r.owner_id = local.owner_id AND r.thread_id = d.thread_id
LEFT JOIN client_acks a ON a.client_id = CASE WHEN d.sender_id = peer.id THEN local.id ELSE peer.id END AND a.message_id = d.id
WHERE d.thread_id = sqlc.arg(thread_id)
    AND d.body <> ''
    AND (d.sender_id = peer.id OR (peer.owner_id = local.owner_id AND d.sender_id = local.id));

-- name: SenderRequest :one
SELECT id, room, kind FROM sender_requests WHERE sender_id = ? AND request_key = ?;

-- name: GroupTerminal :one
SELECT * FROM group_terminals WHERE id = ?;

-- name: GroupPeer :one
SELECT * FROM group_terminals WHERE owner_id = ? AND project = ? AND address = ?;

-- name: ProjectGroupCapacity :one
SELECT count(*) AS occupied, count(CASE WHEN name = ? THEN 1 END) AS taken
FROM project_groups WHERE owner_id = ? AND project = ? AND state <> 'closed';

-- name: CreateGroup :exec
INSERT INTO project_groups (id, owner_id, project, name, proposer_id, request_key, proposed_ns)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: JoinGroup :execrows
INSERT INTO group_members (group_id, agent_id, original, joined_after)
VALUES (?, ?, ?, ?)
ON CONFLICT (group_id, agent_id) DO UPDATE SET present = 1, joined_after = excluded.joined_after
WHERE NOT group_members.present;

-- name: LeaveGroup :execrows
UPDATE group_members SET present = 0 WHERE group_id = ? AND agent_id = ? AND present;

-- name: SetGroupState :exec
UPDATE project_groups SET state = ?, audience = ? WHERE id = ?;

-- name: MarkGroupRead :exec
UPDATE project_groups SET owner_read = ? WHERE id = ?;

-- name: LiveGroupByID :one
SELECT * FROM live_groups WHERE id = ?;

-- name: ClientGroupList :many
SELECT g.* FROM live_groups g
JOIN group_members m ON m.group_id = g.id AND m.agent_id = ? AND m.present
WHERE g.state = 'active' OR g.proposer_id = m.agent_id
ORDER BY g.name;

-- name: OwnerGroupList :many
SELECT * FROM live_groups WHERE owner_id = ? ORDER BY project, name;

-- name: OriginalGroupPeers :many
SELECT CAST('@' || o.handle || '/' || a.name AS TEXT) AS address
FROM group_members m
JOIN agents a ON a.id = m.agent_id
JOIN owners o ON o.id = a.owner_id
WHERE m.group_id = ? AND m.original AND m.agent_id <> ?
ORDER BY address;

-- name: GroupRoster :many
SELECT t.id, t.address,
       (SELECT count(*) FROM group_deliveries d WHERE d.group_id = m.group_id AND d.agent_id = m.agent_id) AS unread
FROM group_members m JOIN group_terminals t ON t.id = m.agent_id
WHERE m.group_id = ? AND m.present
ORDER BY t.address;

-- name: GroupMembership :one
SELECT joined_after FROM group_members WHERE group_id = ? AND agent_id = ? AND present;

-- name: OpenGroupsForAgent :many
SELECT g.* FROM project_groups g
JOIN group_members m ON m.group_id = g.id AND m.agent_id = ? AND m.present
WHERE g.state <> 'closed' ORDER BY g.name;

-- name: OpenGroupsForProject :many
SELECT * FROM project_groups WHERE owner_id = ? AND project = ? AND state <> 'closed' ORDER BY name;

-- name: GroupSize :one
SELECT count(*) FROM group_members WHERE group_id = ? AND present;

-- name: CreateGroupMessage :exec
INSERT INTO group_messages (group_id, position, id, sender_id, request_key, audience, body, reply_to, at_ns, attachment)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GroupPost :one
SELECT * FROM group_messages WHERE group_id = ? AND id = ? AND body <> '';

-- name: GroupShareTargets :many
-- Lifecycle cleanup also runs after the sender loses eligibility.
SELECT id, sender_id FROM group_messages
WHERE group_id = sqlc.arg(group_id) AND attachment IN ('file', 'folder')
    AND (sender_id = sqlc.arg(sender_id) OR sqlc.arg(sender_id) = '')
ORDER BY position;

-- name: RemoveGroupShare :execrows
DELETE FROM shares WHERE group_message_id = ?;

-- name: SharedReplyTarget :one
SELECT d.id FROM group_messages d
WHERE d.group_id = ? AND d.id = ? AND d.body <> '' AND NOT EXISTS (
    SELECT 1 FROM group_members m
    WHERE m.group_id = d.group_id AND m.present AND m.joined_after >= d.position
);

-- name: GroupEntries :many
-- The caller has authorized membership or owner access in this transaction.
-- Only exact reads and owner review select bodies.
SELECT d.position, d.id, d.sender_id, a.name, d.reply_to, d.at_ns, d.attachment, COUNT(*) OVER () AS total,
       CAST(CASE WHEN CAST(sqlc.arg(newest_first) AS INTEGER) THEN -d.position ELSE d.position END AS INTEGER) AS sort_position,
       CAST(CASE WHEN CAST(sqlc.arg(include_body) AS INTEGER) THEN d.body ELSE '' END AS TEXT) AS body
FROM group_messages d JOIN agents a ON a.id = d.sender_id
WHERE d.group_id = sqlc.arg(group_id) AND d.position > sqlc.arg(joined_after)
    AND (d.body <> '' OR CAST(sqlc.arg(include_expired) AS INTEGER))
    AND (d.id = sqlc.arg(message_id) OR sqlc.arg(message_id) = '')
    AND (d.position < sqlc.arg(before_position) OR sqlc.arg(before_position) = 0)
    AND (CAST(sqlc.arg(recipient_id) AS TEXT) = '' OR EXISTS (
        SELECT 1 FROM group_deliveries x
        WHERE x.group_id = d.group_id AND x.agent_id = sqlc.arg(recipient_id) AND x.position = d.position
    ))
ORDER BY sort_position
LIMIT CASE WHEN CAST(sqlc.arg(include_expired) AS INTEGER) THEN -1 ELSE 25 END;

-- name: AcknowledgeGroupMessage :exec
INSERT INTO group_acks (group_id, agent_id, position) VALUES (?, ?, ?)
ON CONFLICT (group_id, agent_id, position) DO NOTHING;

-- name: InvalidGroups :one
SELECT CAST(EXISTS (
    SELECT 1 FROM project_groups g LEFT JOIN live_groups l ON l.id = g.id
    WHERE (g.state <> 'closed' AND l.id IS NULL)
       OR (SELECT count(*) FROM group_members m WHERE m.group_id = g.id AND m.original) NOT BETWEEN 2 AND 8
       OR NOT EXISTS (SELECT 1 FROM group_members m WHERE m.group_id = g.id AND m.original AND m.agent_id = g.proposer_id)
       OR g.owner_read > (SELECT count(*) FROM group_messages d WHERE d.group_id = g.id)
) OR EXISTS (
    SELECT 1 FROM group_members m JOIN project_groups g ON g.id = m.group_id
    LEFT JOIN terminal_projects t ON t.agent_id = m.agent_id AND t.owner_id = g.owner_id AND t.project = g.project
    WHERE t.agent_id IS NULL OR m.joined_after > (SELECT count(*) FROM group_messages d WHERE d.group_id = m.group_id)
) OR EXISTS (
    SELECT 1 FROM group_messages d WHERE d.reply_to <> '' AND NOT EXISTS (
        SELECT 1 FROM group_messages p WHERE p.id = d.reply_to AND p.group_id = d.group_id AND p.position < d.position
    )
) OR EXISTS (
    SELECT 1 FROM group_acks a JOIN group_messages d ON d.group_id = a.group_id AND d.position = a.position
    WHERE a.agent_id = d.sender_id
) OR EXISTS (
    SELECT 1 FROM group_messages GROUP BY group_id HAVING max(position) <> count(*)
) OR EXISTS (
    SELECT 1 FROM project_groups WHERE state <> 'closed' GROUP BY owner_id, project HAVING count(*) > 8
) OR EXISTS (
    SELECT 1 FROM sender_requests GROUP BY sender_id, request_key HAVING count(*) > 1
) AS INTEGER) AS invalid;

-- name: OwnerLimits :one
SELECT * FROM automation_limits WHERE owner_id = ?;

-- name: SetOwnerLimits :execrows
UPDATE automation_limits SET messages = sqlc.arg(messages), turns = sqlc.arg(turns),
    burst = sqlc.arg(burst), executions = sqlc.arg(executions)
WHERE owner_id = sqlc.arg(owner_id) AND
    (messages, turns, burst, executions) <> (sqlc.arg(messages), sqlc.arg(turns), sqlc.arg(burst), sqlc.arg(executions));

-- name: AutomationTargets :many
SELECT t.scope, t.target, t.label, CAST(s.target IS NOT NULL AS INTEGER) AS stopped,
    CAST(EXISTS(SELECT 1 FROM stopped_rooms r WHERE r.scope=t.scope AND r.room=t.target) AS INTEGER) AS blocked
FROM automation_targets t
LEFT JOIN automation_stops s ON s.owner_id = t.owner_id AND s.scope = t.scope AND s.target = t.target
WHERE t.owner_id = ? ORDER BY t.scope, t.label;

-- name: AutomationTargetLabel :one
SELECT label FROM automation_targets WHERE owner_id = ? AND scope = ? AND target = ?;

-- name: StopAutomation :execrows
INSERT INTO automation_stops (owner_id, scope, target) VALUES (?,?,?)
ON CONFLICT DO NOTHING;

-- name: ResumeAutomation :execrows
DELETE FROM automation_stops WHERE owner_id = ? AND scope = ? AND target = ?;

-- name: StoppedTaskThreads :many
SELECT DISTINCT thread_id FROM open_tasks
WHERE thread_id IN (SELECT room FROM stopped_rooms WHERE scope = 'thread' AND owner_id = ?);

-- name: AutomationRoom :one
SELECT CAST(min(l.turns) AS INTEGER) AS turns, CAST(min(l.burst) AS INTEGER) AS burst
FROM automation_members m JOIN agents a ON a.id = m.agent_id
JOIN automation_limits l ON l.owner_id = a.owner_id
WHERE m.scope = sqlc.arg(scope) AND m.room = sqlc.arg(room)
GROUP BY m.scope, m.room HAVING count(*) >= 2
    AND NOT EXISTS (SELECT 1 FROM stopped_rooms r WHERE r.scope = sqlc.arg(scope) AND r.room = sqlc.arg(room));

-- name: RecentSpeakers :many
-- A change belongs to the newer post. Its immediate predecessor can be
-- outside the hourly window, so look it up by room and committed position.
SELECT p.sender_id, CAST(CASE WHEN p.at_ns > sqlc.arg(burst_cutoff) THEN coalesce(p.sender_id <>
    CASE WHEN p.scope = 'thread' THEN (
        SELECT d.sender_id FROM direct_messages d WHERE d.thread_id = p.room AND d.sequence < p.position
        ORDER BY d.sequence DESC LIMIT 1
    ) ELSE (
        SELECT g.sender_id FROM group_messages g WHERE g.group_id = p.room AND g.position = p.position - 1
    ) END, 0) ELSE 0 END AS INTEGER) AS changed
FROM automation_posts p
WHERE p.scope = sqlc.arg(scope) AND p.room = sqlc.arg(room) AND p.at_ns > sqlc.arg(hour_cutoff)
ORDER BY p.position;

-- name: SenderAllowance :one
SELECT l.messages, l.executions, a.owner_id, CAST(coalesce(t.project,'') AS TEXT) AS project,
    (SELECT count(*) FROM automation_posts p WHERE p.sender_id = a.id AND p.at_ns > sqlc.arg(cutoff)) AS sent
FROM agents a JOIN automation_limits l ON l.owner_id = a.owner_id
LEFT JOIN terminal_projects t ON t.agent_id = a.id
WHERE a.id = sqlc.arg(sender_id);

-- name: ExecutionCount :one
SELECT count(*) FROM terminal_projects p
JOIN direct_messages d ON d.sender_id = p.agent_id
JOIN tasks t ON t.final_id = d.id
WHERE p.owner_id = ? AND p.project = ? AND d.at_ns > ? AND t.decision = 'approved' AND t.state = 'completed';

-- name: RecordRetry :execrows
INSERT INTO automation_retries (sender_id, request_key, retries) VALUES (?,?,1)
ON CONFLICT (sender_id, request_key) DO UPDATE SET retries = retries + 1 WHERE retries < 8;
