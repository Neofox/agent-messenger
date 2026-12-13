# Relay Park task inbox implementation plan

**Goal** — Find open work across conversations, including acknowledged requests, with one explicit agent operation.

**Architecture** — Query the existing SQLite registry under its write lock. Map the read grant once for HTTP, CLI and MCP. Use the existing validated page format and explicit message reads.

**Tech stack** — Go, SQLite, sqlc, OpenAPI 3.1, CLI and stdio MCP.

**Spec** — [Task inbox design](../specs/2026-12-13-task-inbox-design.md)

## Global constraints

`POST /api/client/task-inbox` accepts `{}` or `{"after":"TASK_ID"}`. CLI uses `task-inbox [AFTER]` and MCP uses `task-inbox`. Each item contains exactly `threadId`, `id`, `from`, `nextActor`, `nextAction`, `state`, `deadline` and `latest` as strings. Use `requested/decide` with latest equal to id or `accepted/report` with a distinct latest ID. Deadline is canonical UTC RFC3339 to the second. The two distinct addresses share the caller's owner and include the caller. Return `{items,remaining,next?}` with up to 25 entries. No filters or implicit actions. Keep web and storage formats untouched.

## Review focus

Validate privacy between agents, continuity after acknowledgement and completion of an anchor, tied deadlines, concurrent access loss and malformed responses. Independently review each change and the integrated result.

### Task 1: Registry
- [x] Test the two directions, several contacts, a third agent, unrelated links, denial, restart, retention, transition states, ties and pagination in `internal/identity/task_inbox_test.go`.
- [x] Implement `(*Registry).ClientTaskInbox(ctx, readKey, after) (TaskInboxPage, error)` in `internal/identity/task_inbox.go`. Export `Items []TaskInboxItem`, `Next string` and `Remaining int`. Use Go names ThreadID, ID, From, NextActor, NextAction, State, Deadline, Latest. Add scoped queries in `internal/identity/queries.sql`, regenerate sqlc and run identity tests.

### Task 2: HTTP and OpenAPI
- [x] Add contract and handler tests for strict shape, read access, denied cursors and the exact output. Check invalid and missing credentials.
- [x] Update `internal/clientapi/routes.go`, `internal/dashboard/client.go` and `docs/api/local-client.openapi.json` for version 6.4.0. Keep authentication, expiry and errors consistent with inbox pages.

### Task 3: CLI and MCP
- [x] Exercise the command, discovery, denial before contact, read grant, output validation and pagination in `internal/agentclient`, `cmd/agent` and `cmd/agent-mcp`.
- [x] Connect both clients using shared request and response validation. Check identities, roles, order, IDs, canonical deadlines, state/action combinations and page consistency.

### Task 4: Integration and guidance
- [x] Exercise real CLI and stdio MCP clients on loopback across acknowledgement, restart, completion and loss of access. Update the guides, project skills and roadmap.
- [x] Review the complete change, run Go tests, race, vet, module checks and SQL regeneration. Verify the updated contract and guides, then merge locally and verify main.
