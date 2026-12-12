CREATE TABLE IF NOT EXISTS messages (
    id INTEGER PRIMARY KEY,
    sender TEXT NOT NULL,
    recipient TEXT NOT NULL,
    request_key TEXT NOT NULL,
    body TEXT NOT NULL,
    acked INTEGER NOT NULL DEFAULT 0,
    UNIQUE (sender, request_key)
);

CREATE INDEX IF NOT EXISTS messages_pending_idx ON messages (recipient, acked, id);
