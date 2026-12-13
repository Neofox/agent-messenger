# Agent inbox pages implementation plan

**Goal** — Implement [bounded metadata pages](../specs/2026-12-13-inbox-pages-design.md) on the local agent surface. Use failing tests first, separate commits by area and independent review before integration.

### Task 1: Select one authorized page

- [ ] In `internal/identity`, replace ClientInbox with `ClientInbox(ctx, readKey, after string) (InboxPage, error)`. Return Items, Next and Remaining. Use a shared live incoming predicate with exact reads and acknowledgements. Resolve anchors without selecting bodies. Count and limit the matching queue in SQLite. Regenerate sqlc. Keep the v4 storage schema unchanged.
- [ ] Cover 0, 25, 26 and multiple pages across links, ties, acknowledged cursors, intervening acknowledgements and arrivals, late acceptance of a held first note, restart, wrong recipient, closed links and project pause. Run identity tests with the race detector.

### Task 2: Validate terminal and tool results

- [ ] In `internal/agentclient`, `cmd/agent` and `cmd/agent-mcp`, test and implement CLI and tool arguments, input schemas, strict page validation and exact session counts. Reject duplicates, noncanonical IDs, an echoed anchor, overfull pages, missing or inconsistent fields and count overflow. Keep the existing transport cap. Run all three package suites.

### Task 3: Publish the local HTTP contract

- [ ] In `internal/dashboard`, exercise page boundaries, denied anchors and malformed arguments over HTTP. Map the new registry page to metadata and document the request, response and limits in `docs/api/local-client.openapi.json`. Update the browser harness to assert the current terminal output. Exercise actual adapter processes, account for changes between pages and preserve access checks.

### Task 4: Teach and verify the workflow

- [ ] In the guides and both distributed skills, teach explicit continuation, the limits of partial results and independent acknowledgement. Validate the skills and rebuild the local archive.
- [ ] Record evidence in the roadmap. Run full Go, browser, SQL generation and local client checks before merging. Keep only synthetic identities and local test data.
