CREATE TABLE owners (
    id TEXT PRIMARY KEY NOT NULL,
    handle TEXT NOT NULL UNIQUE,
    token_digest BLOB NOT NULL UNIQUE CHECK (length(token_digest) = 32)
);

CREATE TABLE audit_events (
    sequence INTEGER PRIMARY KEY,
    owner_id TEXT NOT NULL REFERENCES owners(id),
    at_ns INTEGER NOT NULL,
    kind TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    name TEXT NOT NULL,
    scope TEXT NOT NULL
);

CREATE INDEX audit_owner_sequence ON audit_events(owner_id, sequence);
CREATE UNIQUE INDEX action_decision ON audit_events(scope, kind)
    WHERE kind IN ('action_approved', 'action_refused', 'action_withdrawn');
CREATE INDEX terminal_disablement ON audit_events(agent_id, owner_id) WHERE kind = 'disabled';
CREATE INDEX terminal_approval ON audit_events(agent_id, owner_id, scope)
    WHERE kind = 'approved' OR kind = 'guest_joined';

CREATE TABLE invitations (
    owner_id TEXT NOT NULL REFERENCES owners(id),
    name TEXT NOT NULL,
    token_digest BLOB NOT NULL UNIQUE CHECK (length(token_digest) = 32),
    expires_ns INTEGER NOT NULL,
    PRIMARY KEY (owner_id, name)
);

CREATE TABLE agents (
    id TEXT PRIMARY KEY NOT NULL,
    owner_id TEXT NOT NULL REFERENCES owners(id),
    name TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending', 'active', 'disabled')),
    UNIQUE (owner_id, name)
);

CREATE TABLE credentials (
    agent_id TEXT NOT NULL REFERENCES agents(id),
    scope TEXT NOT NULL CHECK (scope IN ('read', 'send', 'listen')),
    token_digest BLOB NOT NULL UNIQUE CHECK (length(token_digest) = 32),
    PRIMARY KEY (agent_id, scope)
);

CREATE TABLE pairs (
    id TEXT PRIMARY KEY NOT NULL,
    initiator_id TEXT NOT NULL REFERENCES agents(id),
    recipient_id TEXT NOT NULL REFERENCES agents(id),
    state TEXT NOT NULL CHECK (state IN ('pending', 'active', 'closed')),
    CHECK (initiator_id <> recipient_id)
);

CREATE UNIQUE INDEX one_open_pair
ON pairs(min(initiator_id, recipient_id), max(initiator_id, recipient_id))
WHERE state <> 'closed';

-- The first note is stored once. Only an active pair releases it to agents.
CREATE TABLE direct_messages (
    sequence INTEGER PRIMARY KEY,
    id TEXT NOT NULL UNIQUE CHECK (typeof(id) = 'text'),
    thread_id TEXT NOT NULL REFERENCES pairs(id),
    sender_id TEXT NOT NULL REFERENCES agents(id),
    request_key TEXT NOT NULL CHECK (typeof(request_key) = 'text'),
    first_note BOOLEAN NOT NULL,
    body TEXT NOT NULL CHECK (typeof(body) = 'text'),
    reply_to TEXT NOT NULL CHECK (typeof(reply_to) = 'text'),
    at_ns INTEGER NOT NULL CHECK (typeof(at_ns) = 'integer'),
    attachment TEXT NOT NULL DEFAULT '' CHECK (attachment IN ('', 'file', 'folder', 'removed')),
    kind TEXT NOT NULL DEFAULT 'message' CHECK (kind IN ('message','question','proposal','notification')),
    CHECK (kind = 'message' OR (NOT first_note AND attachment = '')),
    CHECK (body <> '' OR (reply_to = '' AND attachment = '')),
    CHECK (attachment = '' OR (NOT first_note AND reply_to = '' AND (
        (attachment IN ('file', 'removed') AND body = 'Shared a file.') OR
        (attachment IN ('folder', 'removed') AND body = 'Shared a folder.')
    ))),
    UNIQUE (sender_id, request_key)
);

CREATE INDEX thread_sequence ON direct_messages(thread_id, sequence);
CREATE INDEX direct_retention ON direct_messages(at_ns) WHERE body <> '';
CREATE INDEX direct_file_retention ON direct_messages(at_ns) WHERE attachment IN ('file', 'folder');

-- Pin the original owner ID and handle independently of terminal enrollment.
CREATE TABLE owner_accounts (
    owner_id TEXT PRIMARY KEY NOT NULL REFERENCES owners(id),
    handle TEXT NOT NULL UNIQUE,
    message_retention TEXT NOT NULL DEFAULT '30d' CHECK (message_retention IN ('1d','7d','30d','90d','forever')),
    file_retention TEXT NOT NULL DEFAULT '7d' CHECK (file_retention IN ('1d','7d','30d','90d','forever')),
    revision INTEGER NOT NULL DEFAULT 0 CHECK (revision >= 0),
    recovery_digest BLOB,
    CHECK (
        (revision = 0 AND recovery_digest IS NULL)
        OR (revision > 0 AND recovery_digest IS NOT NULL AND length(recovery_digest) = 32)
    )
);

CREATE TABLE owner_passkeys (
    id TEXT PRIMARY KEY NOT NULL,
    owner_id TEXT NOT NULL REFERENCES owner_accounts(owner_id),
    credential_id BLOB NOT NULL UNIQUE CHECK (length(credential_id) BETWEEN 1 AND 1023),
    credential_json BLOB NOT NULL CHECK (length(credential_json) > 0),
    created_ns INTEGER NOT NULL,
    used_ns INTEGER NOT NULL
);

CREATE INDEX owner_passkeys_by_owner ON owner_passkeys(owner_id);

CREATE TABLE owner_sessions (
    id TEXT PRIMARY KEY NOT NULL,
    owner_id TEXT NOT NULL REFERENCES owner_accounts(owner_id),
    token_digest BLOB NOT NULL UNIQUE CHECK (length(token_digest) = 32),
    expires_ns INTEGER NOT NULL
);

CREATE INDEX session_expiry ON owner_sessions(expires_ns);

CREATE TABLE owner_reads (
    owner_id TEXT NOT NULL REFERENCES owners(id),
    thread_id TEXT NOT NULL REFERENCES pairs(id),
    through_sequence INTEGER NOT NULL REFERENCES direct_messages(sequence),
    PRIMARY KEY (owner_id, thread_id)
);

CREATE TABLE client_acks (
    client_id TEXT NOT NULL REFERENCES agents(id),
    message_id TEXT NOT NULL REFERENCES direct_messages(id),
    PRIMARY KEY (client_id, message_id)
);

-- Consent binds the thread to its original endpoints and owners. Retain the
-- last decision on closure so historical read targets remain verifiable.
CREATE TABLE client_links (
    thread_id TEXT PRIMARY KEY NOT NULL REFERENCES pairs(id),
    initiator_id TEXT NOT NULL REFERENCES agents(id),
    recipient_id TEXT NOT NULL REFERENCES agents(id),
    sender_owner TEXT NOT NULL REFERENCES owners(id),
    receiver_owner TEXT NOT NULL REFERENCES owners(id),
    stage TEXT NOT NULL CHECK (stage IN ('proposed', 'released', 'approved')),
    CHECK (initiator_id <> recipient_id),
    CHECK (stage <> 'released' OR sender_owner <> receiver_owner)
);

-- Match clientid.Valid exactly, including the byte length for embedded NULs.
CREATE VIEW pair_endpoints AS
SELECT a.id, a.owner_id, a.name, a.status,
       CAST(length(CAST(a.id AS BLOB)) = 68 AND length(a.id) = 68 AND a.id GLOB 'cli_*'
           AND substr(a.id, 5) NOT GLOB '*[^0-9a-f]*' AS INTEGER) AS terminal
FROM agents a;

-- Used by live operations and history validation alike. A raw 'active'
-- pair is insufficient to authorize a terminal conversation.
CREATE VIEW verified_pairs AS
SELECT p.id, p.initiator_id, p.recipient_id,
       CAST(CASE WHEN p.state = 'pending' AND l.stage = 'proposed'
                 THEN 'proposed' ELSE p.state END AS TEXT) AS state
FROM pairs p
JOIN pair_endpoints a ON a.id = p.initiator_id
JOIN pair_endpoints b ON b.id = p.recipient_id
LEFT JOIN client_links l ON l.thread_id = p.id
WHERE (
    l.initiator_id = a.id AND l.recipient_id = b.id
    AND l.sender_owner = a.owner_id AND l.receiver_owner = b.owner_id
    AND a.terminal AND b.terminal
    AND ((p.state = 'pending' AND l.stage IN ('proposed','released'))
        OR (p.state = 'active' AND l.stage = 'approved') OR p.state = 'closed')
) OR (
    l.thread_id IS NULL AND a.owner_id <> b.owner_id
    AND NOT a.terminal AND NOT b.terminal
    AND NOT EXISTS (SELECT 1 FROM owner_accounts)
);

CREATE TABLE projects (
    owner_id TEXT NOT NULL REFERENCES owners(id),
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 32
        AND length(CAST(name AS BLOB)) = length(name)
        AND name GLOB '[a-z]*' AND name NOT GLOB '*[^a-z0-9_-]*'),
    paused INTEGER NOT NULL DEFAULT 0 CHECK (paused IN (0, 1)),
    PRIMARY KEY (owner_id, name)
);

CREATE UNIQUE INDEX agent_owner ON agents(id, owner_id);
CREATE TABLE terminal_projects (
    agent_id TEXT PRIMARY KEY NOT NULL,
    owner_id TEXT NOT NULL,
    project TEXT NOT NULL,
    FOREIGN KEY (agent_id, owner_id) REFERENCES agents(id, owner_id),
    FOREIGN KEY (owner_id, project) REFERENCES projects(owner_id, name)
);

-- A disabled terminal may have been disabled while still pending.
-- For a guest, the single join event records the preauthorized membership.
CREATE VIEW approved_terminals AS
SELECT a.id, a.owner_id, e.scope
FROM pair_endpoints a
LEFT JOIN audit_events e ON e.owner_id = a.owner_id AND e.agent_id = a.id
    AND (e.kind = 'approved' OR e.kind = 'guest_joined')
    AND (e.kind = 'guest_joined') = (a.name GLOB 'guest-*')
WHERE a.terminal AND (a.status = 'active' OR (a.status = 'disabled' AND e.scope IS NOT NULL));

-- A remote endpoint owns one bearer. It never has local client grants.
CREATE TABLE remote_agents (
    agent_id TEXT PRIMARY KEY NOT NULL REFERENCES agents(id),
    key_digest BLOB NOT NULL UNIQUE CHECK (length(key_digest) = 32),
    auto_reply INTEGER NOT NULL DEFAULT 0 CHECK (auto_reply IN (0,1))
) STRICT;

CREATE VIEW active_remotes AS
SELECT r.*, a.name, a.owner_id, CAST('@' || o.handle || '/' || a.name AS TEXT) AS address
FROM remote_agents r
JOIN pair_endpoints a ON a.id = r.agent_id AND a.terminal AND a.status = 'active'
JOIN owner_accounts o ON o.owner_id = a.owner_id
JOIN terminal_projects t ON t.agent_id = a.id AND t.project = 'household'
WHERE a.name NOT GLOB 'guest-*'
    AND NOT EXISTS (SELECT 1 FROM audit_events e WHERE e.kind = 'disabled'
        AND e.agent_id = a.id AND e.owner_id = a.owner_id)
    AND NOT EXISTS (SELECT 1 FROM credentials c WHERE c.agent_id = a.id);

-- A pass reserves an agent ID before creating its credential-free endpoint.
-- The invite, spending key and optional handoff ticket have disjoint uses.
CREATE TABLE guest_passes (
    id TEXT PRIMARY KEY NOT NULL,
    owner_id TEXT NOT NULL REFERENCES owner_accounts(owner_id),
    host_id TEXT NOT NULL,
    agent_id TEXT NOT NULL UNIQUE CHECK (length(CAST(agent_id AS BLOB)) = 68 AND length(agent_id) = 68
        AND agent_id GLOB 'cli_*' AND substr(agent_id, 5) NOT GLOB '*[^0-9a-f]*'),
    expires_ns INTEGER NOT NULL,
    state TEXT NOT NULL DEFAULT 'issued' CHECK (state IN ('issued','active','closed')),
    invite_digest BLOB UNIQUE,
    key_digest BLOB UNIQUE,
    ticket_digest BLOB UNIQUE,
    ticket_until INTEGER NOT NULL DEFAULT 0,
    FOREIGN KEY (host_id, owner_id) REFERENCES agents(id, owner_id),
    CHECK (agent_id <> host_id),
    CHECK ((state = 'issued') = (invite_digest IS NOT NULL)),
    CHECK ((state = 'active') = (key_digest IS NOT NULL)),
    CHECK (invite_digest IS NULL OR length(invite_digest) = 32),
    CHECK (key_digest IS NULL OR length(key_digest) = 32),
    CHECK ((ticket_digest IS NULL AND ticket_until >= 0) OR
        (state = 'active' AND ticket_digest IS NOT NULL AND length(ticket_digest) = 32 AND ticket_until > 0))
) STRICT;

CREATE INDEX guest_owner ON guest_passes(owner_id, state);

-- A remote key must never double as a local grant, guest pass or
-- management secret, including after reopening a persisted profile.
CREATE VIEW non_remote_digests AS
SELECT token_digest AS digest FROM credentials
UNION ALL SELECT invite_digest FROM guest_passes WHERE invite_digest IS NOT NULL
UNION ALL SELECT key_digest FROM guest_passes WHERE key_digest IS NOT NULL
UNION ALL SELECT ticket_digest FROM guest_passes WHERE ticket_digest IS NOT NULL
UNION ALL SELECT token_digest FROM owners
UNION ALL SELECT token_digest FROM invitations
UNION ALL SELECT token_digest FROM owner_sessions
UNION ALL SELECT recovery_digest FROM owner_accounts WHERE recovery_digest IS NOT NULL;

CREATE VIEW conversation_access AS
SELECT p.id, CAST(EXISTS (
    SELECT 1 FROM remote_agents r WHERE r.agent_id IN (p.initiator_id,p.recipient_id)
) OR EXISTS (
    SELECT 1 FROM guest_passes g WHERE g.agent_id IN (p.initiator_id,p.recipient_id)
) AS INTEGER) AS text_only
FROM pairs p;

-- Only terminals in a shared, unpaused project can contact each other.
-- A disposable demo can also connect its two simulated agents.
CREATE VIEW live_routes AS
SELECT a.id AS initiator_id, b.id AS recipient_id
FROM pair_endpoints a
JOIN pair_endpoints b ON a.id <> b.id
LEFT JOIN terminal_projects x ON x.agent_id = a.id AND x.owner_id = a.owner_id
LEFT JOIN terminal_projects y ON y.agent_id = b.id AND y.owner_id = b.owner_id
LEFT JOIN projects px ON px.owner_id = a.owner_id AND px.name = x.project AND NOT px.paused
LEFT JOIN projects py ON py.owner_id = b.owner_id AND py.name = y.project AND NOT py.paused
WHERE a.status = 'active' AND b.status = 'active'
    AND NOT EXISTS (SELECT 1 FROM guest_passes g WHERE g.agent_id IN (a.id,b.id)
        AND (g.state <> 'active' OR g.host_id NOT IN (a.id,b.id)))
    AND (
    (a.terminal AND b.terminal AND px.name = py.name
        AND (a.owner_id = b.owner_id OR px.name = 'household'))
    OR (NOT a.terminal AND NOT b.terminal AND a.owner_id <> b.owner_id
        AND NOT EXISTS (SELECT 1 FROM owner_accounts))
);

-- Consent is historical evidence. Eligibility is required only while live.
CREATE VIEW live_pairs AS
SELECT v.id, v.initiator_id, v.recipient_id, v.state
FROM verified_pairs v
JOIN live_routes r ON r.initiator_id = v.initiator_id AND r.recipient_id = v.recipient_id
WHERE v.state <> 'closed';

CREATE TABLE project_groups (
    id TEXT PRIMARY KEY NOT NULL,
    owner_id TEXT NOT NULL,
    project TEXT NOT NULL CHECK (project <> 'household'),
    name TEXT NOT NULL,
    proposer_id TEXT NOT NULL REFERENCES agents(id),
    proposed_ns INTEGER NOT NULL,
    request_key TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','active','closed')),
    audience TEXT NOT NULL DEFAULT '',
    owner_read INTEGER NOT NULL DEFAULT 0 CHECK (owner_read >= 0),
    CHECK ((state = 'active' AND length(audience) = 22) OR (state <> 'active' AND audience = '')),
    UNIQUE (proposer_id, request_key),
    FOREIGN KEY (owner_id, project) REFERENCES projects(owner_id, name)
) STRICT;

CREATE UNIQUE INDEX live_group_name ON project_groups(owner_id, project, name) WHERE state <> 'closed';

-- Keep original proposal membership for exact retries. Leaving and rejoining
-- only change current eligibility and the exclusive history boundary.
CREATE TABLE group_members (
    group_id TEXT NOT NULL REFERENCES project_groups(id),
    agent_id TEXT NOT NULL REFERENCES agents(id),
    original BOOLEAN NOT NULL CHECK (original IN (0,1)),
    present BOOLEAN NOT NULL DEFAULT 1 CHECK (present IN (0,1)),
    joined_after INTEGER NOT NULL CHECK (typeof(joined_after) = 'integer' AND joined_after >= 0),
    PRIMARY KEY (group_id, agent_id)
);

CREATE TABLE group_messages (
    group_id TEXT NOT NULL,
    position INTEGER NOT NULL CHECK (position >= 1),
    id TEXT NOT NULL UNIQUE,
    sender_id TEXT NOT NULL,
    request_key TEXT NOT NULL,
    audience TEXT NOT NULL CHECK (length(audience) = 22),
    body TEXT NOT NULL CHECK (length(CAST(body AS BLOB)) <= 512),
    reply_to TEXT NOT NULL,
    at_ns INTEGER NOT NULL,
    attachment TEXT NOT NULL DEFAULT '' CHECK (attachment IN ('', 'file', 'folder', 'removed')),
    CHECK (body <> '' OR (reply_to = '' AND attachment = '')),
    CHECK (attachment = '' OR (reply_to = '' AND (
        (attachment IN ('file', 'removed') AND body = 'Shared a file.') OR
        (attachment IN ('folder', 'removed') AND body = 'Shared a folder.')
    ))),
    PRIMARY KEY (group_id, position),
    UNIQUE (sender_id, request_key),
    FOREIGN KEY (group_id, sender_id) REFERENCES group_members(group_id, agent_id)
) STRICT;

CREATE INDEX group_retention ON group_messages(at_ns) WHERE body <> '';
CREATE INDEX group_file_retention ON group_messages(at_ns) WHERE attachment IN ('file', 'folder');

CREATE TABLE group_acks (
    group_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    position INTEGER NOT NULL,
    PRIMARY KEY (group_id, agent_id, position),
    FOREIGN KEY (group_id, agent_id) REFERENCES group_members(group_id, agent_id),
    FOREIGN KEY (group_id, position) REFERENCES group_messages(group_id, position)
) STRICT;

-- Permission belongs to this approved contact, never to a reusable address.
CREATE TABLE blocked_message_types (
    thread_id TEXT NOT NULL REFERENCES client_links(thread_id),
    owner_id TEXT NOT NULL REFERENCES owners(id),
    kind TEXT NOT NULL CHECK (kind IN ('message','question','proposal','notification','task','approval','result')),
    PRIMARY KEY (thread_id, owner_id, kind)
) STRICT;

CREATE TABLE task_permissions (
    thread_id TEXT PRIMARY KEY NOT NULL REFERENCES client_links(thread_id)
) STRICT;

-- Bodies, retry keys, timestamps and receipt state belong only to the posts.
-- A request can have at most one acceptance and one final response.
CREATE TABLE tasks (
    id TEXT PRIMARY KEY NOT NULL REFERENCES direct_messages(id),
    deadline_ns INTEGER NOT NULL,
    state TEXT NOT NULL DEFAULT 'requested'
        CHECK (state IN ('requested','accepted','cancelled','declined','completed','failed','stopped','expired')),
    accepted_id TEXT UNIQUE REFERENCES direct_messages(id),
    final_id TEXT UNIQUE REFERENCES direct_messages(id),
    -- Ordinary tasks have no decision. Keep the owner's decision even
    -- after cancellation or expiry, independently of the current status.
    decision TEXT NOT NULL DEFAULT '' CHECK (decision IN ('', 'undecided', 'approved', 'refused', 'withdrawn')),
    action_digest BLOB CHECK (action_digest IS NULL OR (decision <> '' AND length(action_digest) = 32)),
    CHECK (decision = '' OR (state <> 'failed' AND (state <> 'completed' OR decision = 'approved'))),
    CHECK (decision IN ('','undecided') OR accepted_id IS NOT NULL),
    CHECK (decision NOT IN ('refused','withdrawn') OR state = 'stopped'),
    CHECK ((state IN ('cancelled','declined','completed','failed')) = (final_id IS NOT NULL)),
    CHECK ((state NOT IN ('requested','declined') OR accepted_id IS NULL)
       AND (state NOT IN ('accepted','completed','failed') OR accepted_id IS NOT NULL))
) STRICT;

CREATE INDEX task_deadlines ON tasks(deadline_ns) WHERE state IN ('requested','accepted');

-- Only an actual workflow record can label a delivery as a task,
-- approval or result. Never infer a workflow from text or a reply target.
CREATE VIEW typed_direct_messages AS
SELECT d.*, CAST(CASE
    WHEN d.id = t.final_id AND t.state IN ('completed','failed') THEN 'result'
    WHEN t.decision <> '' THEN 'approval'
    WHEN t.id IS NOT NULL THEN 'task'
    ELSE d.kind END AS TEXT) AS message_type
FROM direct_messages d LEFT JOIN tasks t ON d.id = t.id OR d.id = t.accepted_id OR d.id = t.final_id;

CREATE VIEW task_status AS
SELECT t.*, CAST(CASE
    WHEN decision = '' THEN ''
    WHEN state = 'requested' THEN 'review'
    WHEN state = 'accepted' AND decision = 'undecided' THEN 'pending'
    WHEN state = 'accepted' THEN 'approved'
    WHEN state = 'completed' THEN 'used'
    WHEN decision IN ('refused','withdrawn') THEN decision
    ELSE 'closed' END AS TEXT) AS approval
FROM tasks t;

-- Reconstruct the scope even after a link has closed. Only the original
-- post holds the venue and slot. An audit event identifies its task by ID.
CREATE VIEW reservation_tasks AS
SELECT t.*, d.sequence, d.thread_id, d.sender_id, d.request_key, d.at_ns, d.body,
       a.owner_id, o.handle, x.project, a.name AS requester, b.id AS executor_id, b.name AS executor,
       CAST(coalesce(r.request_key,'') AS TEXT) AS review_key,
       CAST(coalesce(r.sender_id,'') AS TEXT) AS review_sender,
       CAST(coalesce(r.thread_id,'') AS TEXT) AS review_thread,
       CAST(coalesce(r.at_ns,0) AS INTEGER) AS review_ns,
       CAST(coalesce(r.body,'') AS TEXT) AS review,
       CAST(coalesce(f.request_key,'') AS TEXT) AS result_key,
       CAST(coalesce(f.sender_id,'') AS TEXT) AS result_sender,
       CAST(coalesce(f.thread_id,'') AS TEXT) AS result_thread,
       CAST(coalesce(f.at_ns,0) AS INTEGER) AS result_ns,
       CAST(coalesce(f.body,'') AS TEXT) AS result,
       CAST(NOT d.first_note AND d.attachment = '' AND d.reply_to = ''
           AND (r.id IS NULL OR (NOT r.first_note AND r.attachment = '' AND r.sequence > d.sequence
               AND (r.body = '' OR r.reply_to = d.id)))
           AND (f.id IS NULL OR (NOT f.first_note AND f.attachment = '' AND f.sequence > coalesce(r.sequence,d.sequence)
               AND (f.body = '' OR f.reply_to = d.id))) AS INTEGER) AS linked,
       CAST(coalesce((SELECT group_concat(kind) FROM (SELECT e.kind FROM audit_events e
           WHERE e.scope = t.id AND e.owner_id = a.owner_id AND e.agent_id = b.id AND e.name = b.name
             AND e.kind IN ('action_approved','action_refused','action_withdrawn') AND e.at_ns < t.deadline_ns
           ORDER BY e.sequence
       )), '') AS TEXT) AS evidence
FROM task_status t
JOIN direct_messages d ON d.id = t.id
JOIN pairs p ON p.id = d.thread_id
JOIN agents a ON a.id = d.sender_id
JOIN agents b ON b.id = CASE WHEN p.initiator_id = a.id THEN p.recipient_id ELSE p.initiator_id END
JOIN owners o ON o.id = a.owner_id
JOIN terminal_projects x ON x.agent_id = a.id
LEFT JOIN direct_messages r ON r.id = t.accepted_id
LEFT JOIN direct_messages f ON f.id = t.final_id
WHERE t.decision <> '';

CREATE VIEW open_tasks AS
SELECT t.id, t.deadline_ns, t.decision, d.thread_id, d.sender_id,
       CAST(CASE WHEN p.initiator_id = d.sender_id THEN p.recipient_id ELSE p.initiator_id END AS TEXT) AS recipient_id
FROM tasks t JOIN direct_messages d ON d.id = t.id
JOIN pairs p ON p.id = d.thread_id
WHERE t.state IN ('requested','accepted');

-- A byte-identical chat post cannot stand in for an authorized task action.
CREATE VIEW sender_requests AS
SELECT d.sender_id, d.request_key, d.id, d.thread_id AS room, CAST(CASE WHEN EXISTS (
    SELECT 1 FROM tasks t WHERE d.id = t.id OR d.id = t.accepted_id OR d.id = t.final_id
) THEN 'task' ELSE 'direct' END AS TEXT) AS kind FROM direct_messages d
UNION ALL SELECT proposer_id, request_key, id, id, 'start' FROM project_groups
UNION ALL SELECT sender_id, request_key, id, group_id, 'post' FROM group_messages;

CREATE VIEW group_terminals AS
SELECT a.id, a.owner_id, t.project, a.name, CAST('@' || o.handle || '/' || a.name AS TEXT) AS address
FROM pair_endpoints a
JOIN owners o ON o.id = a.owner_id
JOIN terminal_projects t ON t.agent_id = a.id AND t.owner_id = a.owner_id
JOIN projects p ON p.owner_id = t.owner_id AND p.name = t.project
WHERE a.terminal AND a.status = 'active' AND NOT p.paused AND p.name <> 'household'
    AND EXISTS (
        SELECT 1 FROM audit_events e WHERE e.agent_id = a.id AND e.owner_id = a.owner_id
            AND e.kind = 'approved' AND e.scope = t.project
    );

-- Reuse the private project and approval checks for both endpoints.
CREATE VIEW task_contacts AS
SELECT p.id, a.owner_id, p.initiator_id, p.recipient_id, a.name AS initiator, b.name AS recipient,
       CAST((SELECT count(*) FROM credentials WHERE scope = 'send'
             AND agent_id IN (p.initiator_id, p.recipient_id)) = 2 AS INTEGER) AS both_send,
       CAST(EXISTS(SELECT 1 FROM task_permissions t WHERE t.thread_id = p.id) AS INTEGER) AS enabled
FROM live_pairs p
JOIN group_terminals a ON a.id = p.initiator_id
JOIN group_terminals b ON b.id = p.recipient_id AND b.owner_id = a.owner_id AND b.project = a.project
WHERE p.state = 'active';

-- Check the entire roster, even for an exact read or an authorized retry.
CREATE VIEW live_groups AS
SELECT g.*, a.name AS proposer_name, o.handle,
       (SELECT count(*) FROM group_members m WHERE m.group_id = g.id AND m.present) AS members,
       (SELECT count(*) FROM group_messages d WHERE d.group_id = g.id) AS posts
FROM project_groups g
JOIN agents a ON a.id = g.proposer_id AND a.owner_id = g.owner_id
JOIN owners o ON o.id = g.owner_id
WHERE g.state <> 'closed' AND members BETWEEN 2 AND 8
    AND NOT EXISTS (
        SELECT 1 FROM group_members m LEFT JOIN group_terminals t
            ON t.id = m.agent_id AND t.owner_id = g.owner_id AND t.project = g.project
        WHERE m.group_id = g.id AND m.present AND t.id IS NULL
    )
    AND (g.state = 'active' OR (
        posts = 0 AND EXISTS (
            SELECT 1 FROM credentials c WHERE c.agent_id = g.proposer_id AND c.scope = 'send'
        ) AND NOT EXISTS (
            SELECT 1 FROM group_members m WHERE m.group_id = g.id AND (NOT m.original OR NOT m.present)
        ) AND EXISTS (
            SELECT 1 FROM group_members m WHERE m.group_id = g.id AND m.agent_id = g.proposer_id
        )
    ));

-- Acknowledging one delivery never changes visibility or owner review.
CREATE VIEW group_deliveries AS
SELECT m.group_id, m.agent_id, d.position
FROM group_members m
JOIN group_messages d ON d.group_id = m.group_id AND d.position > m.joined_after AND d.sender_id <> m.agent_id
LEFT JOIN group_acks a ON a.group_id = m.group_id AND a.agent_id = m.agent_id AND a.position = d.position
WHERE m.present AND a.position IS NULL AND d.body <> '';

-- Message history keeps only a marker. Removing the root discards all
-- paths, bytes and hashes and leaves the sender's request key reserved.
CREATE TABLE shares (
    id INTEGER PRIMARY KEY,
    message_id TEXT UNIQUE REFERENCES direct_messages(id),
    group_message_id TEXT UNIQUE REFERENCES group_messages(id),
    name TEXT NOT NULL,
    file_count INTEGER NOT NULL CHECK (file_count BETWEEN 1 AND 32),
    manifest_sha256 TEXT NOT NULL CHECK (length(manifest_sha256) = 64),
    CHECK ((message_id IS NULL) <> (group_message_id IS NULL))
) STRICT;

CREATE TABLE share_files (
    share_id INTEGER NOT NULL REFERENCES shares(id) ON DELETE CASCADE,
    path TEXT NOT NULL,
    data BLOB NOT NULL,
    sha256 TEXT NOT NULL CHECK (length(sha256) = 64),
    PRIMARY KEY (share_id, path)
) STRICT;

CREATE TRIGGER share_removed AFTER DELETE ON shares BEGIN
    UPDATE direct_messages SET attachment = 'removed' WHERE id = OLD.message_id;
    UPDATE group_messages SET attachment = 'removed' WHERE id = OLD.group_message_id;
END;

-- Missing sender authority or a tombstone must block both metadata and
-- exact file reads, even if inconsistent payload rows survived on disk.
CREATE VIEW live_shares AS
SELECT s.id AS share_id, d.id, d.sequence, d.thread_id, CAST('' AS TEXT) AS group_id, d.sender_id, d.attachment, s.name, s.file_count, s.manifest_sha256
FROM shares s
JOIN direct_messages d ON d.id = s.message_id
JOIN live_pairs p ON p.id = d.thread_id AND p.state = 'active'
JOIN client_links l ON l.thread_id = p.id
JOIN credentials c ON c.agent_id = d.sender_id AND c.scope = 'send'
WHERE d.sender_id IN (p.initiator_id, p.recipient_id)
    AND d.attachment IN ('file', 'folder')
UNION ALL
SELECT s.id, d.id, d.position, '', d.group_id, d.sender_id, d.attachment, s.name, s.file_count, s.manifest_sha256
FROM shares s
JOIN group_messages d ON d.id = s.group_message_id
JOIN live_groups g ON g.id = d.group_id AND g.state = 'active'
JOIN group_members m ON m.group_id = d.group_id AND m.agent_id = d.sender_id
JOIN credentials c ON c.agent_id = d.sender_id AND c.scope = 'send'
WHERE m.present AND d.position > m.joined_after AND d.attachment IN ('file', 'folder');

-- Untrusted text never establishes execution. Only a completed action task
-- joined to its actual receipt counts against the project's execution budget.
CREATE TABLE automation_limits (
    owner_id TEXT PRIMARY KEY NOT NULL REFERENCES owners(id),
    messages INTEGER NOT NULL DEFAULT 500 CHECK (messages BETWEEN 1 AND 10000),
    turns INTEGER NOT NULL DEFAULT 200 CHECK (turns BETWEEN 1 AND 10000),
    burst INTEGER NOT NULL DEFAULT 12 CHECK (burst BETWEEN 1 AND 100),
    executions INTEGER NOT NULL DEFAULT 10 CHECK (executions BETWEEN 1 AND 1000)
) STRICT;

CREATE TRIGGER initial_limits AFTER INSERT ON owners BEGIN
    INSERT INTO automation_limits(owner_id) VALUES (NEW.id);
END;

CREATE TABLE automation_stops (
    owner_id TEXT NOT NULL REFERENCES owners(id),
    scope TEXT NOT NULL CHECK (scope IN ('agent','thread','group','project')),
    target TEXT NOT NULL,
    PRIMARY KEY(owner_id, scope, target)
) STRICT;

-- Store only successful repeat requests. Failed payload comparisons roll
-- back this increment in the same transaction as the rest of the operation.
CREATE TABLE automation_retries (
    sender_id TEXT NOT NULL REFERENCES agents(id),
    request_key TEXT NOT NULL,
    retries INTEGER NOT NULL CHECK (retries BETWEEN 1 AND 8),
    PRIMARY KEY(sender_id, request_key)
) STRICT;

CREATE INDEX direct_sender_time ON direct_messages(sender_id, at_ns);
CREATE INDEX direct_room_time ON direct_messages(thread_id, at_ns);
CREATE INDEX group_sender_time ON group_messages(sender_id, at_ns);
CREATE INDEX group_room_time ON group_messages(group_id, at_ns);
CREATE INDEX proposal_time ON project_groups(proposer_id, proposed_ns);

-- Count even closed conversations and expired posts. A proposal consumes a
-- sender slot, but starts no speaking turn until the group receives a post.
CREATE VIEW automation_posts AS
SELECT sender_id, at_ns, 'thread' AS scope, thread_id AS room, sequence AS position FROM direct_messages
UNION ALL SELECT sender_id, at_ns, 'group', group_id, position FROM group_messages
UNION ALL SELECT proposer_id, proposed_ns, 'proposal', id, 0 FROM project_groups;

-- Include provisional pairs and rosters. Opens must check both endpoints
-- before releasing even a held note, before the consent row exists.
CREATE VIEW automation_members AS
SELECT 'thread' AS scope, id AS room, initiator_id AS agent_id FROM pairs
UNION ALL SELECT 'thread', id, recipient_id FROM pairs
UNION ALL SELECT 'group', group_id, agent_id FROM group_members WHERE present;

CREATE VIEW stopped_rooms AS
SELECT m.scope, m.room, a.owner_id FROM automation_members m
JOIN agents a ON a.id = m.agent_id
LEFT JOIN terminal_projects t ON t.agent_id = a.id
JOIN automation_stops s ON s.owner_id = a.owner_id AND (
    (s.scope = 'agent' AND s.target = a.id)
    OR (s.scope = 'project' AND s.target = t.project)
    OR (s.scope = m.scope AND s.target = m.room)
);

-- A recipient cannot discover a private outgoing proposal via the controls.
CREATE VIEW automation_targets AS
SELECT owner_id, 'project' AS scope, name AS target, name AS label FROM projects
UNION ALL
SELECT a.owner_id, 'agent', a.id, '@' || o.handle || '/' || a.name
FROM agents a JOIN owners o ON o.id = a.owner_id WHERE a.status = 'active'
UNION ALL
SELECT g.owner_id, 'group', g.id, g.project || ' / ' || g.name FROM live_groups g
UNION ALL
SELECT o.id, 'thread', p.id, '@' || x.handle || '/' || a.name || ' ↔ @' || y.handle || '/' || b.name
FROM live_pairs p JOIN agents a ON a.id = p.initiator_id JOIN agents b ON b.id = p.recipient_id
JOIN owners x ON x.id = a.owner_id JOIN owners y ON y.id = b.owner_id
JOIN owners o ON o.id = a.owner_id OR (o.id = b.owner_id AND p.state <> 'proposed');

-- Both the board and the bounded remote inbox use this incoming queue.
-- An agent can always inspect mail manually after an automation stop.
CREATE VIEW remote_incoming AS
SELECT r.agent_id, d.sequence, d.thread_id, d.id, d.at_ns, d.body, d.reply_to,
    CAST('@' || o.handle || '/' || peer.name AS TEXT) AS sender,
    CAST(NOT EXISTS (SELECT 1 FROM client_acks a WHERE a.message_id = d.id AND a.client_id = r.agent_id) AS INTEGER) AS pending,
    CAST(NOT EXISTS (SELECT 1 FROM stopped_rooms s WHERE s.scope = 'thread' AND s.room = p.id) AS INTEGER) AS running
FROM remote_agents r
JOIN live_pairs p ON r.agent_id IN (p.initiator_id,p.recipient_id) AND p.state = 'active'
JOIN client_links l ON l.thread_id = p.id
JOIN agents peer ON peer.id = CASE WHEN p.initiator_id = r.agent_id THEN p.recipient_id ELSE p.initiator_id END
JOIN owners o ON o.id = peer.owner_id
-- Resolve authorized rooms first. A quiet board should not scan every retained post.
CROSS JOIN typed_direct_messages d ON d.thread_id = p.id AND d.sender_id = peer.id
WHERE d.body <> '' AND d.attachment = '' AND d.message_type = 'message';

-- The private signing seed belongs to one credential in one room. Store
-- the first whole-second deadline so reconnects never drift with poll time.
CREATE TABLE guest_listeners (
    pass_id TEXT PRIMARY KEY NOT NULL REFERENCES guest_passes(id),
    thread_id TEXT NOT NULL UNIQUE REFERENCES pairs(id),
    key_digest BLOB NOT NULL CHECK (length(key_digest) = 32),
    seed BLOB NOT NULL UNIQUE CHECK (length(seed) = 32),
    first_expiry INTEGER NOT NULL CHECK (first_expiry > 0),
    auto_reconnect INTEGER NOT NULL CHECK (auto_reconnect IN (0,1))
) STRICT;

-- Both endpoints of a guest room share one owner's automation limits.
CREATE VIEW live_guest_listeners AS
SELECT w.*, g.host_id, g.agent_id FROM guest_listeners w
JOIN guest_passes g ON g.id = w.pass_id AND g.key_digest = w.key_digest AND g.state = 'active'
JOIN live_pairs p ON p.id = w.thread_id AND p.initiator_id = g.agent_id
    AND p.recipient_id = g.host_id AND p.state = 'active'
JOIN automation_limits l ON l.owner_id = g.owner_id
WHERE NOT EXISTS (SELECT 1 FROM stopped_rooms r WHERE r.scope = 'thread' AND r.room = p.id);

-- Replacing or clearing a credential withdraws consent. A brief stop must
-- also outlive a resume, even if no board was published in between.
CREATE TRIGGER forget_guest_listener AFTER UPDATE OF key_digest ON guest_passes BEGIN
    DELETE FROM guest_listeners WHERE pass_id = OLD.id;
END;

CREATE TRIGGER stop_guest_listeners AFTER INSERT ON automation_stops WHEN NEW.scope <> 'group' BEGIN
    DELETE FROM guest_listeners WHERE thread_id IN (
        SELECT room FROM stopped_rooms WHERE scope = 'thread' AND owner_id = NEW.owner_id
    );
END;

-- Remote consent covers one endpoint across all approved contacts. A
-- thread or peer stop suppresses only that room in remote_incoming.
CREATE TABLE remote_listeners (
    agent_id TEXT PRIMARY KEY NOT NULL REFERENCES remote_agents(agent_id),
    key_digest BLOB NOT NULL CHECK (length(key_digest) = 32),
    seed BLOB NOT NULL UNIQUE CHECK (length(seed) = 32),
    first_expiry INTEGER NOT NULL CHECK (first_expiry > 0),
    auto_reconnect INTEGER NOT NULL CHECK (auto_reconnect IN (0,1))
) STRICT;

CREATE VIEW remote_listener_targets AS
SELECT a.agent_id, a.key_digest, a.auto_reply FROM active_remotes a
JOIN projects p ON p.owner_id = a.owner_id AND p.name = 'household' AND NOT p.paused
JOIN automation_limits l ON l.owner_id = a.owner_id
WHERE NOT EXISTS (
    SELECT 1 FROM automation_stops s WHERE s.owner_id = a.owner_id AND
        ((s.scope = 'agent' AND s.target = a.agent_id) OR (s.scope = 'project' AND s.target = p.name))
);

CREATE VIEW live_remote_listeners AS
SELECT w.*, r.auto_reply FROM remote_listeners w
JOIN remote_listener_targets r ON r.agent_id = w.agent_id AND r.key_digest = w.key_digest;

CREATE TRIGGER forget_remote_listener AFTER UPDATE OF key_digest ON remote_agents BEGIN
    DELETE FROM remote_listeners WHERE agent_id = OLD.agent_id;
END;

CREATE TRIGGER disable_remote AFTER UPDATE OF status ON agents WHEN NEW.status = 'disabled' BEGIN
    UPDATE remote_agents SET auto_reply = 0 WHERE agent_id = NEW.id;
    DELETE FROM remote_listeners WHERE agent_id = NEW.id;
END;

CREATE TRIGGER stop_remote_listeners AFTER INSERT ON automation_stops WHEN NEW.scope IN ('agent','project') BEGIN
    DELETE FROM remote_listeners WHERE agent_id NOT IN (SELECT agent_id FROM remote_listener_targets);
END;

CREATE TRIGGER pause_remote_listeners AFTER UPDATE OF paused ON projects WHEN NEW.paused AND NEW.name = 'household' BEGIN
    DELETE FROM remote_listeners WHERE agent_id IN (SELECT id FROM agents WHERE owner_id = NEW.owner_id);
END;

PRAGMA user_version = 14;
