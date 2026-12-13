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
CREATE VIEW approved_terminals AS
SELECT a.id, a.owner_id
FROM pair_endpoints a
WHERE a.terminal AND (a.status = 'active' OR (a.status = 'disabled' AND EXISTS (
    SELECT 1 FROM audit_events e
    WHERE e.owner_id = a.owner_id AND e.agent_id = a.id AND e.kind = 'approved'
)));

-- Only the upgrade inherits the pre-project shared reach. New claims
-- remain unassigned until the owner explicitly approves a project.
INSERT INTO projects (owner_id, name)
SELECT DISTINCT owner_id, 'household' FROM approved_terminals;

INSERT INTO terminal_projects (agent_id, owner_id, project)
SELECT id, owner_id, 'household' FROM approved_terminals;

-- Simulated identities do not belong to a project. Only the pinned
-- Muse can reach a Household terminal on a legacy cross-owner route.
CREATE VIEW live_routes AS
SELECT a.id AS initiator_id, b.id AS recipient_id
FROM pair_endpoints a
JOIN pair_endpoints b ON a.id <> b.id
LEFT JOIN terminal_projects x ON x.agent_id = a.id AND x.owner_id = a.owner_id
LEFT JOIN terminal_projects y ON y.agent_id = b.id AND y.owner_id = b.owner_id
LEFT JOIN projects px ON px.owner_id = a.owner_id AND px.name = x.project AND NOT px.paused
LEFT JOIN projects py ON py.owner_id = b.owner_id AND py.name = y.project AND NOT py.paused
WHERE a.status = 'active' AND b.status = 'active' AND (
    (a.terminal AND b.terminal AND px.name = py.name
        AND (a.owner_id = b.owner_id OR px.name = 'household'))
    OR (a.owner_id <> b.owner_id AND (
        (a.terminal AND px.name = 'household' AND b.pinned AND NOT b.terminal)
        OR (b.terminal AND py.name = 'household' AND a.pinned AND NOT a.terminal)
        OR (NOT a.terminal AND NOT b.terminal)
    ))
);

-- Consent is historical evidence. Eligibility is required only while live.
CREATE VIEW live_pairs AS
SELECT v.id, v.initiator_id, v.recipient_id, v.state
FROM verified_pairs v
JOIN live_routes r ON r.initiator_id = v.initiator_id AND r.recipient_id = v.recipient_id
WHERE v.state <> 'closed';

PRAGMA user_version = 3;
