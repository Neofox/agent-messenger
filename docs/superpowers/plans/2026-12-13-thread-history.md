# Conversation history implementation plan

> **For agentic workers** — Use Superpowers subagent-driven development with test-first changes and independent review.

**Goal** — Recover the context of one authorized terminal thread after acknowledgement or restart.

**Architecture** — Keep a SQL projection over direct messages, expose read-only JSON operations and use the same contract in terminal and stdio clients. The registry already holds the approved history.

**Tech stack** — Go, SQLite, sqlc, OpenAPI 3.1, local MCP and SolidJS.

**Spec** — [Conversation history](../specs/2026-12-13-thread-history-design.md)

## Global Constraints

- Synthetic localhost terminals only. Recheck the read grant, exact active thread, both participants and live project access on every operation. Never reveal held notes, closed links or other participants’ read progress.
- Keep history independent of the inbox, acknowledgements, owner progress and session hook. A history page contains only metadata. Fetching a body requires one explicit target.
- Keep the 50-message limit, schema 5, existing profiles and administration-only browser. No external host, model, polling, retention change or migrations.

## Review Focus

- A held opening request stays hidden even from a sender holding its ID.
- A participant in multiple threads cannot use an anchor from another.
- An arrival between pages or a previously acknowledged anchor cannot shift the continuation.
- A list cannot expose a message body, read status, share name or file contents.
- Retrieval of a sent note must never change the target rules of the incoming-only operations.

## Interfaces

- Registry methods `ClientHistory(ctx context.Context, readKey, threadID, before string) (HistoryPage, error)` and `ClientSent(ctx context.Context, readKey, threadID, id string) (SentMessage, error)`. Export `HistoryItem` with ThreadID, ID, From, To, Kind, ReplyTo, Attachment strings and At time.Time. `SentMessage` embeds HistoryItem and adds Body string. `HistoryPage` has Items []HistoryItem, Remaining int and Next string.
- Strict POST `history` takes `{threadId,before?}`, returns `{items,remaining,next?}`. Each entry has exactly `threadId,id,from,to,kind,at,replyTo,attachment?`. Kind is request for the opening note, reply for a linked message and note otherwise. Reuse the inbox’s exact IDs, timestamp, reply and attachment rules. Only attachment may be omitted. Newest first by sequence. Skip the anchor. Up to 25 entries. Return `next` equal to the last returned ID only when more remain. The count is the number of older entries.
- Strict POST `sent` takes `{threadId,id}` and returns a single outgoing entry plus `body`. Both operations live under `/api/client/` with read scope, 4096-byte request cap, no browser access and existing error handling. Empty optional members, null, malformed IDs and extra fields fail. Unknown or unauthorized valid targets receive the same denial.

### Task 1: Registry projections and access

- [x] Add `internal/identity/history_test.go` with `TestClientHistory` and `TestClientSent` cases covering both participants, held proposals and pending consent with known IDs, grant rotation and revocation, unrelated agents and other threads, pause, disconnect and fresh consent. Verify the newest 25 and older rows, tied timestamps, an arrival between pages, acknowledgement, the oldest anchor, attachment withdrawal, exact text and unchanged progress.
- [x] Run `go test ./internal/identity -run 'TestClient(History|Sent)'` and confirm the missing methods.
- [x] Implement the registry interfaces in `internal/identity/history.go` with one transaction for authority, anchor lookup and retrieval. Add metadata-only queries to `internal/identity/queries.sql` and regenerate sqlc. Keep bodies out of the listing query and reuse the exact body lookup only after authorization.
- [x] Run tests, race and vet on `./internal/identity`. Commit the identity paths only.

### Task 2: Local terminal and MCP

- [x] In `internal/agentclient`, `cmd/agent` and `cmd/agent-mcp` add tests for `history THREAD [BEFORE]` and `sent THREAD ID` plus the two matching MCP tools. Exercise selection of the read key, bad cursor, invalid count, repeated IDs, wrong direction or peer, body leakage, hidden disclosure fields and incorrect attachment markers. Confirm the new tests fail before implementing.
- [x] Extend command parsing, session validation, client transport and tool discovery in those packages. Keep exact input and output shapes. Enforce one consistent peer across a page and the expected local sender for sent results. Never silently fetch older pages or bodies. Include the host disclosure warning and the untrusted status of retrieved text.
- [x] Run tests, vet and race on the three packages. Commit those paths only.

### Task 3: HTTP contract and end-to-end behavior

- [x] Add `internal/dashboard/history_test.go` covering the request rules, grant checks, response fields, historical visibility, ordering and blocked access. Update `internal/dashboard/client_contract_test.go` and `internal/dashboard/mcp_process_test.go` to expect fourteen HTTP operations and thirteen tools. Exercise a restart, acknowledged anchor, sent retrieval and direction errors over real CLI and MCP. Confirm failures.
- [x] Wire the two routes in `internal/dashboard/client.go` and document them in `docs/api/local-client.openapi.json` version 4.1.0 with closed schemas. Require explicit projections with no body on metadata. Keep read and acknowledgement incoming-only.
- [x] Run dashboard tests and validate exchanges against OpenAPI. Commit the dashboard and contract paths.

### Task 4: Operator guidance and final rehearsal

- [x] Check the read permission description in `web/src/Agents.tsx` and align it with both history directions. Verify permission wording in the narrow terminal browser rehearsal. Update `README.md`, `docs/local-mcp.md`, `docs/agent-skills.md` and both `skills/messenger-*/SKILL.md` with recovery steps, pagination, grant and disclosure checks. Keep queued work separate.
- [x] Review tests and docs, exercise the real service with synthetic owners, check each grant, replace stale counts and verify skill installation. Record evidence in `docs/roadmap/README.md`.
- [x] Run the frontend build, unit and browser tests, regenerated SQL check, module checks, Go tests, race and vet. Commit by path. Review all changes before local integration.
