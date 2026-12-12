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
