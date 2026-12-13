# Session inbox implementation plan

> **For agentic workers** — Use Superpowers subagent-driven development with independent review after each task. Test behavior before implementation.

**Goal** — Show an active agent the number of queued messages at startup or resume, with no automatic follow-up.

**Architecture** — The existing local client validates the full inbox and returns its length. The adapter has a distinct one-shot command with bounded input, private unlock, deadline and fixed host output. A synthetic dashboard rehearsal and opt-in host recipes prove the flow.

**Tech Stack** — Go, age, local HTTP, SQLite, Codex and Gemini command hooks.

**Spec** — [Session inbox](../specs/2026-12-13-session-inbox-design.md)

## Global Constraints

- Synthetic owners on trusted loopback only. No changes to the dashboard, HTTP or storage formats, CLI behavior, seven MCP tools, normal discovery, real settings or accounts. Support the adapter's existing macOS and Linux targets.
- Only explicit `agent-mcp session-start -profile FILE -address ADDRESS [-port PORT]` checks the inbox. Accept a single bounded SessionStart JSON event for startup or resume on stdin. Read one passphrase plus EOF only through the existing private FD 3 path. Reject ambiguous inputs. Never echo event data, credentials, profile details, diagnostics, IDs, sender names, timestamps or message text.
- Verify the current read grant against the profile's full identity before one validated metadata inbox query. Return only the count in fixed language. Access denied, malformed results, timeouts, locked profiles and service failure mean unknown, never zero. No message body fetch, acknowledgement, reply, tool invocation, retry, polling, automatic agent launch or work execution.
- Preserve the nonblocking exclusive directory lock for CLI operations. Read-only session loads may overlap each other but must exclude writers and release the lock before network access.

## Review Focus

Check that a denied read cannot look like an empty queue. Check directory locks, slow streams and attempts to smuggle host data into output. Check the startup hook is opt-in and does not affect MCP discovery.

### Task 1: Verified count and compatible readers

**Files** — `internal/agentclient/{session,store,client}.go` and focused tests there.

- [ ] Write failing tests for `(*Session).InboxCount(context.Context) (int, error)`. Use the existing synthetic HTTP harness to assert exactly read identity then inbox. Exercise empty, multiple, unavailable, malformed, canceled, substituted identity, missing or revoked read and a missing send key. Verify CLI and session calls keep the existing wire shape.
- [ ] Factor the validated inbox result into a named internal type. Reuse live-grant checks and metadata validation. Keep any raw metadata inside the client. No new MCP tool.
- [ ] Demonstrate two read-only opens can coexist, an exclusive open excludes both directions, and session loading releases its lock. Use shared directory locks only on this read-only path. Keep the CLI store and all privacy checks intact.
- [ ] Run `go test -race -count=1 ./internal/agentclient` and the existing command tests. Commit.

### Task 2: Bounded session-start command

**Files** — `cmd/agent-mcp/run.go`, new hook implementation and tests in that package. Reuse existing binary test harness and shared startup code.

- [ ] Write subprocess tests for `agent-mcp session-start` with the existing profile, address and optional port flags. Cover exact fixed outputs, canaries, zero, plural and singular counts, controlled failures, invalid and duplicate JSON, additional input, wrong types, size limit, ignored sources, stdin and unlock stalls, and missing or unsafe descriptors. Confirm unrelated events never contact the dashboard.
- [ ] Refactor argument and FD validation for use by both modes. Distinguish the subcommand before flag parsing. Use the original five-second private unlock path. Match exactly `hook_event_name: SessionStart` and `source: startup` or `resume` in a single JSON object up to 64 KiB with extra host fields allowed. Other valid events or sources return `{}`. Malformed input fails closed.
- [ ] Call only `Session.InboxCount(ctx)` under a total eight-second budget covering input, unlock and requests. Implement the exact response contract in the spec including exit zero for hook failures. Keep normal MCP startup and cancellation unchanged.
- [ ] Run `go test -race -count=1 ./cmd/agent-mcp` and `go vet ./cmd/agent-mcp`. Commit.

### Task 3: Offline rehearsal and local setup

**Files** — `internal/dashboard/mcp_process_test.go` or a focused companion, `docs/local-mcp.md`, README.md, docs/roadmap/README.md.

- [ ] Exercise the real binary through private pipes with deadlines against the temporary dashboard. Reuse encrypted profiles and owner decisions. Prove hidden held notes, offline arrival, startup and resume with no consumption, read without ack, explicit ack, revocation and disconnect. Make the read-only nature observable through independent grant checks. No secret-bearing output in tests.
- [ ] Run the focused rehearsal repeatedly and under race. Confirm sensitivity to a wrong count with a temporary control if implementing only tests. Commit.
- [ ] Add project-local trusted Codex and Gemini CLI examples for startup and resume, with an owner-only launcher, private FD 3, timeouts, exact semantics, limits, trust and removal. Link the spec and plan, record evidence accurately and keep live work open. Validate syntax and links. Commit.

## Completion

Verify module, SQL and Go checks, repeated race coverage, browser tests and handbook. Review the full change independently, resolve findings, then merge and check local main. Keep the earlier adapter publication separate.
