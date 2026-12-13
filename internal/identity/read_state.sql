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

PRAGMA user_version = 1;
