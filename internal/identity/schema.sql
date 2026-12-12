CREATE TABLE IF NOT EXISTS owners (
    id TEXT PRIMARY KEY NOT NULL,
    handle TEXT NOT NULL UNIQUE,
    token_digest BLOB NOT NULL UNIQUE CHECK (length(token_digest) = 32)
);

CREATE TABLE IF NOT EXISTS audit_events (
    sequence INTEGER PRIMARY KEY,
    owner_id TEXT NOT NULL REFERENCES owners(id),
    at_ns INTEGER NOT NULL,
    kind TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    name TEXT NOT NULL,
    scope TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS audit_owner_sequence ON audit_events(owner_id, sequence);

CREATE TABLE IF NOT EXISTS invitations (
    owner_id TEXT NOT NULL REFERENCES owners(id),
    name TEXT NOT NULL,
    token_digest BLOB NOT NULL UNIQUE CHECK (length(token_digest) = 32),
    expires_ns INTEGER NOT NULL,
    PRIMARY KEY (owner_id, name)
);

CREATE TABLE IF NOT EXISTS agents (
    id TEXT PRIMARY KEY NOT NULL,
    owner_id TEXT NOT NULL REFERENCES owners(id),
    name TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending', 'active', 'disabled')),
    UNIQUE (owner_id, name)
);

CREATE TABLE IF NOT EXISTS credentials (
    agent_id TEXT NOT NULL REFERENCES agents(id),
    scope TEXT NOT NULL CHECK (scope IN ('read', 'send', 'listen')),
    token_digest BLOB NOT NULL UNIQUE CHECK (length(token_digest) = 32),
    PRIMARY KEY (agent_id, scope)
);

CREATE TABLE IF NOT EXISTS pairs (
    id TEXT PRIMARY KEY NOT NULL,
    initiator_id TEXT NOT NULL REFERENCES agents(id),
    recipient_id TEXT NOT NULL REFERENCES agents(id),
    state TEXT NOT NULL CHECK (state IN ('pending', 'active', 'closed')),
    CHECK (initiator_id <> recipient_id)
);

CREATE UNIQUE INDEX IF NOT EXISTS one_open_pair
ON pairs(min(initiator_id, recipient_id), max(initiator_id, recipient_id))
WHERE state <> 'closed';

-- The first note is stored once. Only an active pair releases it to agents.
CREATE TABLE IF NOT EXISTS direct_messages (
    sequence INTEGER PRIMARY KEY,
    id TEXT NOT NULL UNIQUE,
    thread_id TEXT NOT NULL REFERENCES pairs(id),
    sender_id TEXT NOT NULL REFERENCES agents(id),
    request_key TEXT NOT NULL,
    first_note BOOLEAN NOT NULL,
    body TEXT NOT NULL,
    reply_to TEXT NOT NULL,
    at_ns INTEGER NOT NULL,
    UNIQUE (sender_id, request_key)
);

CREATE INDEX IF NOT EXISTS thread_sequence ON direct_messages(thread_id, sequence);

-- Pin the original owner and Muse even if a handle or agent name is reused.
CREATE TABLE IF NOT EXISTS owner_accounts (
    owner_id TEXT PRIMARY KEY NOT NULL REFERENCES owners(id),
    handle TEXT NOT NULL UNIQUE CHECK (handle IN ('alex', 'sam')),
    muse_id TEXT NOT NULL UNIQUE REFERENCES agents(id),
    revision INTEGER NOT NULL DEFAULT 0 CHECK (revision >= 0),
    credential_id BLOB UNIQUE,
    credential_json BLOB,
    recovery_digest BLOB,
    CHECK (
        (revision = 0 AND credential_id IS NULL AND credential_json IS NULL AND recovery_digest IS NULL)
        OR (revision > 0 AND credential_id IS NOT NULL AND length(credential_id) > 0
            AND credential_json IS NOT NULL AND length(credential_json) > 0
            AND recovery_digest IS NOT NULL AND length(recovery_digest) = 32)
    )
);

CREATE TABLE IF NOT EXISTS owner_sessions (
    id TEXT PRIMARY KEY NOT NULL,
    owner_id TEXT NOT NULL REFERENCES owner_accounts(owner_id),
    token_digest BLOB NOT NULL UNIQUE CHECK (length(token_digest) = 32),
    expires_ns INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS session_expiry ON owner_sessions(expires_ns);
