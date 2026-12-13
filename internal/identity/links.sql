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

-- Match clientid.Valid exactly. Seeded random IDs can also start with cli_.
CREATE VIEW pair_endpoints AS
SELECT a.id, a.owner_id, a.name, a.status,
       CAST(length(a.id) = 68 AND a.id GLOB 'cli_*'
           AND substr(a.id, 5) NOT GLOB '*[^0-9a-f]*' AS INTEGER) AS terminal,
       CAST(m.muse_id IS NOT NULL AS INTEGER) AS pinned
FROM agents a
LEFT JOIN owner_accounts m ON m.muse_id = a.id AND m.owner_id = a.owner_id;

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
    AND ((a.terminal AND b.pinned) OR (a.pinned AND b.terminal)
        OR (NOT a.terminal AND NOT b.terminal
            AND ((a.pinned AND b.pinned) OR NOT EXISTS (SELECT 1 FROM owner_accounts))))
);

PRAGMA user_version = 2;
