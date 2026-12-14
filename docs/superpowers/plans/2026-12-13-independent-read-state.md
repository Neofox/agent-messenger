# Independent read state implementation plan

> **For agentic workers** — Use superpowers:subagent-driven-development for each task and its independent review. Each checkbox marks a verification step.

**Goal** — Keep a person's read progress separate from the terminal client's queue on every local conversation.

**Architecture** — Store read state inside the registry, apply current ownership and grant checks in the write transaction and project only local counts. Add an explicit owner action and a single-message terminal command, then connect the existing Messages screen.

**Tech stack** — Go, SQLite, sqlc, OpenAPI 3.1.1, SolidJS, TypeScript, CSS Modules, Vitest and Playwright.

**Spec** — [Independent read state](../specs/2026-12-13-independent-read-state-design.md)

## Global Constraints

- Keep Go, SQLite, sqlc 1.31.1, SolidJS, TypeScript and CSS Modules. Add no new dependencies. Stay on IPv4 loopback with synthetic accounts, isolated virtual passkeys and the existing disposable demo.
- Only active authorized participants see their own incoming state. Do not send read receipts to a peer or include content or credentials in logs, errors, traces, fixtures from real accounts or reports.
- Reads, lists, opens, refreshes, sends and replies never mark anything. Pending notes count only as a decision for the receiving owner. Keep the 50-message limit and commit ordering.
- Support intact existing dashboard profiles and fail closed on broken ones. Keep the pilot mailbox, device trust settings, credentials, encryption, conversation consent and data retention rules unchanged.

## Review Focus

- A damaged upgraded profile missing its read table must never be treated as a fresh older profile.
- A second arrival racing a mark must remain unread. An older retry cannot undo a newer mark.
- Acknowledging the later of two incoming messages leaves the earlier one available. Exact reads remain authorized after acknowledgement.
- A rotated or revoked key and a disconnected peer must fail even on a retry.
- A refresh that changes only acknowledgement counts must update the view without clearing a draft, quote or keyboard focus.

### Task 1: Durable registry and profile upgrade

**Files** — Extend `internal/identity/{registry,profiles,clients,pairing}.go`, add `read_state.go` and focused tests there. Add read schema and queries under `internal/identity`, regenerate `dbgen` and adjust `sqlc.yaml` as needed. Use `internal/dashboard/persistent.go` and its tests for profile upgrades.

- [ ] Pin red tests for legacy profile upgrade, atomic refusal of damaged versions or wrong marker, new profile reopen, active incoming counts and held notes. Run `go test ./internal/identity ./internal/dashboard`.
- [ ] Use the exact original definitions and version 0 to recognize an intact old profile under existing locks. Verify its marker before mutation. Install indexed foreign-keyed state and version 1 in a single transaction. Reject mismatched versions, missing or altered tables and extra triggers. Keep strict validation on reopen and normal creation. Exercise real legacy data after upgrade. Run `sqlc generate`.
- [ ] Provide `Registry.MarkOwnerRead(ctx, ownerToken, threadID, id) error` for all incoming messages through an exact authorized incoming target, and `Registry.ClientAck(ctx, readKey, threadID, id) error` for exactly one incoming terminal item. Recheck active cross-owner participants and current scope in each transaction, including retries. Reuse ClientIncoming constraints. Do not add audit events for reads. Only filter acknowledged items from ClientInbox. Keep exact ClientRead and all message history.
- [ ] Expose `OwnerUnread` and `AgentUnread` integers on identity.Thread relative to the local participant. Exclude simulated Muse readers from AgentUnread, include the owning terminal's incoming unacknowledged items even during grant revocation. No read receipts on the other side. Treat old incoming messages as unread.
- [ ] Cover concurrent marks, out-of-order client ack, duplicate, grant revocation and rotation, malformed or mismatched IDs, unrelated owner or client, disconnect and fresh pairing, same timestamps, later arrivals, restart and separation of both roles. Verify `go test -race ./internal/identity ./internal/dashboard` and stable sqlc output. Commit.

### Task 2: Owner action, terminal command and wire contract

**Files** — Update `internal/dashboard/{service,conversation,client}.go` and associated tests, `internal/agentclient` parsing, execution and client tests, `cmd/agent` tests and `docs/api/local-client.openapi.json`.

- [ ] Write red service and handler tests for owner mark and exact client acknowledgement. Verify with `go test ./internal/dashboard`. Add integer `ownerUnread` and `agentUnread` to every dashboard Thread. Accept only `{kind:"markRead",version,threadId,messageId}` on the existing owner endpoint, retaining current session, visibility and version rules. Reject messageId on all other actions. Apply the registry owner mark even for read-only or full conversations.
- [ ] Add persistent POST `/api/client/ack` with exactly `{threadId,id}` in request and successful response. Require the existing read credential, strict headers, exact body validation and existing error handling. Reject wrong scopes, held or outgoing targets, other clients, revoked access and disconnected retries. Check exact and duplicate acknowledgements without returning content, plus out-of-order inbox filtering, exact reads and owner independence. Preserve the five existing operations.
- [ ] Update the standalone OpenAPI document and contract tests for all six operations with real requests including ack. Keep inbox metadata and read responses compatible, describe pending-only polling and retry rules.
- [ ] Add `ack THREAD MESSAGE` to the CLI with the same private input and identity checks as read. Strictly validate both echoed IDs, reject bad arguments, malformed, substituted or extra output fields. No profile mutations. Cover successful execution and refusal in Go tests. Run `go test ./internal/dashboard ./internal/agentclient ./cmd/agent` and commit.

### Task 3: Independent counts and explicit owner read action

**Files** — Update `web/src/{api.ts,workspace.ts,workspace.test.ts,main.tsx,Messages.tsx,Messages.module.css}` plus related dashboard styles or tests and `web/e2e/{messages.spec.ts,accountBrowser.ts}` as needed.

- [ ] Test the separate totals and unchanged-version refresh in Vitest first. Show **Needs you** on Messages as incoming requests plus owner-unread incoming messages with breakdown. **Unread by agents** counts only this owner's terminal backlog. Explain scope in the empty and simulated-Muse cases. Include useful per-conversation cues and a compact accessible navigation indicator while retaining the exact button name Messages. Pending and outgoing states never count as unread.
- [ ] Bind **Mark as read for me** in active conversations to the last displayed incoming ID relative to the local address. Submit `{kind:"markRead",threadId,messageId}` through normal versioned writes. No send permission required. No automatic mark, agent acknowledgement or auto-replay. Handle uncertain outcomes in Messages. Update on explicit refresh even with the same event version. Retain drafts, quotes and scroll. Restore focus after marking, announce success, fit 320 CSS pixels and doubled text, support dark mode and keyboard input. Follow Modern Web Guidance and existing styling.
- [ ] Add browser coverage of requests, independent counters, deliberate mark, draft and quote retention, another arrival, refresh and disconnect. Extend the isolated terminal rehearsal to show real terminal acknowledgement leaves the owner count unchanged, an owner mark leaves terminal inbox intact, and state survives restart. Keep credentials and live messages out of Playwright artifacts. Check phone reflow and accessibility. Run `npm --prefix web test`, `npm --prefix web run build` and focused Playwright checks with the installed Chromium shell. Commit.

## Completion

Run the full [dashboard checks](../../development.md#check-the-dashboard) and validate the updated API. Record actual evidence, upgrade instructions and limits in the README and roadmap. Review the full change independently and merge locally after verification. Keep public publication separate.
