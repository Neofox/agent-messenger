# Relay Park action approvals implementation plan

**Goal** — Safely rehearse one reviewed reservation with an explicit owner decision and exactly one local receipt.

**Architecture** — Extend task transactions. Keep client and owner operations separate. Share the agent contract across CLI and MCP.

**Tech stack** — Go, SQLite, sqlc, OpenAPI 3.1, CLI, stdio MCP and a small embedded owner page.

**Spec** — [Single-use action approvals](../specs/2026-12-13-action-approvals-design.md)

## Global constraints

No third party, real action, external code execution, arbitrary targets, credential disclosure, web/ edits or old profile support. All new tests synthetic. Use test-first development, targeted checks, independent review and a final integration review.

- POST `/api/client/approval-request` takes exactly threadId, key, venue, slot, deadline. POST `/api/client/approval-execute` takes exactly threadId, taskId, key, venue, slot. Both use send, return just {id} and queue one direct message on first success. CLI positional order as in spec, MCP uses the HTTP field names. Version 7.0.0, 33 operations and 31 tools.
- Shared validation in internal/clientapi: ValidReservation(venue, slot string) bool and ValidProposal(venue, slot, deadline string) bool. Canonical UTC years 2000–2200 for slot. Registry checks deadline freshness. Use `approval` only on action tasks. Allowed state/approval pairs are requested/review, accepted/pending, accepted/approved, stopped/refused, stopped/withdrawn, completed/used, and declined, cancelled, expired or stopped with closed. Inbox due actor/action for review = peer/decide as before, pending = owner handle (e.g. @alex)/approve, approved = peer/execute. Ordinary task output unchanged.
- Registry: RequestApproval(ctx, sendKey, threadID, key, venue, slot, deadline string) (string,error), ExecuteApproval(ctx, sendKey, threadID, taskID, key, venue, slot string) (string,error). OwnerApprovals(ctx, ownerToken string) ([]Approval,error). Approval fields (strings, lower camel JSON) ThreadID, TaskID, Project, From, Executor, Venue, Slot, Deadline, Status. List retained reviewed approvals, including outcomes. DecideApproval(ctx, ownerToken, threadID, taskID, decision string) error for approve, refuse, withdraw. Audit kinds action_approved, action_refused, action_withdrawn. Preserve the five-field task projection in owner conversations. Handlers serialize owner operations, bind the session and check the full audit version.

## Review focus

Verify no replay or generic completion path, exact matching, target confidentiality, revocation, cancellation and expiry, persistent integrity, concurrent decision/execution, session change and denied stale requests.

### Task 1: Registry
- [x] Cover state, authorization, retries, expiry, profile validation, concurrency and redaction in internal/identity tests.
- [x] Extend schema, queries, generated bindings and task transactions in internal/identity, update schema checks there and run tests and regeneration.

### Task 2: HTTP and agent adapters
- [x] Test strict input and response validation, grant selection, discovery and denial across internal/dashboard/client*, internal/agentclient, cmd/agent and cmd/agent-mcp.
- [x] Wire both operations and enriched metadata, update internal/clientapi/routes.go and docs/api/local-client.openapi.json and exercise the contract.

### Task 3: Owner decisions
- [x] Test session and version binding, refusal, withdrawal, stale decisions, origin, demo isolation and dashboard continuity.
- [x] Add the separate owner queue and controller in internal/dashboard, isolate the new decision events from the existing Activity component, and verify the session flow.

### Task 4: End to end
- [x] Exercise the real encrypted CLI, stdio MCP, virtual-passkey owner and restart. Check negative paths, documentation, skills and fresh profile versions.
- [x] Review integration, run full Go, race, static, schema, browser and contract checks. Merge locally and retest.
