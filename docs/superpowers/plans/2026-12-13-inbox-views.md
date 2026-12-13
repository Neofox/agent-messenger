# Inbox views implementation plan

> **For agentic workers** — Use Superpowers execution with test-driven development, parallel tasks on separate paths and independent review of each deliverable.

**Goal** — Let an agent ask for the appropriate metadata or its own live approval notices in one call.

**Architecture** — SQLite derives category and applies view membership before counting. Go projects closed response shapes. CLI and MCP check each returned item against the expected local identity and requested view.

**Tech stack** — Go, SQLite, sqlc, JSON v2, OpenAPI, stdio MCP and browser tests.

**Spec** — [Agent inbox views](../specs/2026-12-13-inbox-views-design.md)

## Global constraints

- Keep localhost and synthetic identities. Keep the owner dashboard administrative. No provider calls, migration, schema change or legacy contract.
- Serve one authorized page at a time, at most 25 records. Limit and count after filtering. Never return held content, audit entries, sequence numbers, or bodies in a list.
- Require current read authority, active endpoints, the exact live pair and project access for every lookup including cursors. A view cannot expand access or grant permission for another action.

## Review focus

- An accepted opening might be older than ordinary queued messages.
- An agent named like a system role still has only ordinary peer access.
- A filtered result must never inherit an unfiltered remaining count.
- One message can belong to two views. Its acknowledgement applies once.
- Opening, pausing and resuming an unrelated project must not alter the requested page.

## Interfaces

- Shared `internal/inbox` exposes `Views() []string` and `ValidView(string) bool`. Omitted view becomes `all` before entering the registry. The empty string is invalid.
- `identity.ClientMessage` gains string fields `Kind` and `Origin`. Registry method `ClientInbox(ctx, readKey, view, after)` returns the existing page type for message views. `ClientNotices(ctx, readKey, after)` returns `NoticePage{Items []ContactNotice, Remaining int, Next string}`. Each notice contains string fields ThreadID and Peer.
- Use the spec's field names verbatim on the wire. Do not send a view marker in the response. Do not change unrelated routes.

### Task 1: Authorization and ordering

- [ ] Add failing registry tests for two origins, each kind, 26+ matching items among nonmembers, acknowledgement and restart, mismatched cursors and live outbound receipts. Include revoked keys, both approval stages and pause.
- [ ] Implement the queries and methods in `internal/identity`, regenerate sqlc, run the identity suite with the race detector, review and commit.

### Task 2: Terminal and adapter

- [ ] In `internal/agentclient`, `cmd/agent` and `cmd/agent-mcp`, fail first on malformed views, inconsistent response fields, invalid continuation, missing categories and startup count.
- [ ] Implement CLI and MCP validation, discovery and strict results, retaining all existing page guards. Run all three packages, vet and commit.

### Task 3: Local API and integration

- [ ] Test the shared vocabulary in `internal/inbox`. In `internal/dashboard` add failing HTTP contract and actual MCP process checks for overlap, holds, live notices, denial and unfiltered counts.
- [ ] Implement wire projection, update `docs/api/local-client.openapi.json` and relevant `web/e2e` expectations. Run dashboard and client checks, review and commit.

### Task 4: Teach and verify

- [ ] Give repeatable examples in README and the operator guides. Update both skills to require the right view, page scope and explicit user intent. Verify both skill files and commit.
- [ ] Check each task independently. Exercise real local processes and virtual passkeys. Verify the full suite, race detector, regenerated queries, links and archive. Record revisions and limitations in the roadmap, then merge.
