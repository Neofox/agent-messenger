# Two-Muse pairing implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let two synthetic owners authorize, use and disconnect one private conversation.

**Architecture:** The identity registry owns consent and direct messages inside SQLite transactions. The existing loopback service presents only its two seeded Muses through versioned owner snapshots. SolidJS displays the server's view.

**Tech Stack:** Go 1.27.4, SQLite WAL, sqlc 1.31.1, SolidJS, TypeScript, Vite, CSS Modules, Vitest and Playwright.

**Spec:** [First conversation](../specs/2026-12-13-muse-pairing-design.md)

## Global Constraints

- Use the existing Go, SQLite WAL and sqlc registry, SolidJS, TypeScript, Vite and plain CSS Modules.
- Keep the demo synthetic and on IPv4 loopback. Anyone with the URL can play either owner. Use invented text.
- Keep secrets in Go. Keep message bodies out of audits, errors, URLs, logs and browser storage.
- Leave the rehearsal mailbox, real enrollment, live agents, notifications, groups and public networking untouched.
- Limit text to 512 UTF-8 bytes, require nonblank valid text, and allow up to 50 messages including the first in this disposable demo.
- Only the recipient owner can release pending content. Check current access in every operation. A fresh pair starts empty.
- Keep HTTP mutations at 4 KiB. Reject stale snapshots. Never repeat a POST automatically.

## Review Focus

- A reversed or simultaneous request cannot create a second conversation for this pair.
- Restoring a revoked send grant cannot release an obsolete request.
- An old reply target or retry key cannot carry a message into a new conversation.
- A lost response or late owner switch must never repeat a send or disclose the previous draft.
- Multiline Korean, emoji, markup and long unbroken text must remain literal, bounded and readable.

---

### Task 1 · Store consent and direct messages

**Files:** Extend `internal/identity/{schema.sql,queries.sql,lifecycle.go,dbgen/}`. Add `pairing.go`, `messages.go` and matching tests there. Use the existing private transaction and sqlc conventions.

**Interfaces:** Registry methods take `ctx context.Context` first and the remaining arguments as strings. `RequestPair(ctx, ownerToken, sendKey, peerID, key, body) (string,error)` returns a thread ID. `DecidePair(ctx, ownerToken, threadID, decision) error` accepts accept, decline, withdraw or disconnect. `SendDirect(ctx, sendKey, threadID, key, body, replyTo) (string,error)` returns a message ID. `Incoming(ctx, readKey, threadID) ([]DirectMessage,error)` returns received messages only. `Conversation(ctx, ownerToken, localID, peerID) (Thread,error)` returns the authenticated owner's view. Thread has ID, State, Note strings and Messages []DirectMessage. States are idle, outgoing, incoming, active and unavailable. Only pending views carry Note. DirectMessage has ID, SenderID, Body and ReplyTo strings plus At time.Time. Use ErrDenied for unauthorized, invalid or conflicting operations.

- [ ] Write TestPairConsent and TestDirectAccess. Assert owner direction, denied agent fetch before acceptance, one stable release, authorized retry, changed-payload denial, send and read isolation, scoped rotation, a linked reply, both directions, and no third-agent access.
- [ ] Run `go test ./internal/identity` and verify the new operations are missing.
- [ ] Add pair and message storage, distinct IDs, sender keys matching `^[A-Za-z0-9_-]{1,64}$`, serialized decisions and event writes for each owner's own agent. Use events pair_requested, pair_received, pair_accepted, pair_declined, pair_withdrawn, pair_disconnected, message_sent and message_received. Closing a pending pair on revoke uses pair_withdrawn. Disable closes any open pair using pair_disconnected. Pending sends close on revoke even after restoring the key. Rotate preserves the grant. Deny agent access to all old threads, even on retry. Generate with `sqlc generate`.
- [ ] Add and run tests for concurrent reversed requests and decisions, reopen, forced rollback, exact limits, send revocation and restore during review, queued access after disconnect, re-pair isolation and no duplicated events. Require `go test -race -count=3 ./internal/identity` to pass.
- [ ] Commit only registry source, tests and generated queries.

### Task 2 · Connect the two local Muses to the dashboard API

**Files:** Update `internal/dashboard/service.go`, `http.go` if necessary and their tests. Add `conversation.go` for owner projection and commands.

**Interfaces:** Use the Task 1 registry methods. Extend the owner snapshot with `thread: {id,state,note,messages:[{id,from,body,replyTo,at}]}`. Use empty strings and arrays for absent fields. Map sender ID to full address. The peer is always the other seeded Muse. Update the unavailable state on refresh even if the peer was disabled while idle and the local audit version is unchanged. Preserve existing actions. New fields by kind, in addition to version and kind, are `request {agentId,key,body}`, `accept|decline|withdraw|disconnect {threadId}`, `send {threadId,key,body,replyTo?}`. Reject every unrelated field. Keys are client-generated UUIDs. Do not accept client-supplied sender or recipient overrides.

- [ ] Test the two owner views with real HTTP. Assert stale decisions conflict, another agent cannot initiate, owner actions cannot be forged with extra fields, and message text never appears in Activity or failure responses. Expect `go test ./internal/dashboard` to fail on missing behavior.
- [ ] Retain the seeded Muse send keys only in Go, follow rotations, clear them on revoke and disable, and serialize version checks and reads. Validate exact fields and current thread. Use only owner-authorized content in responses.
- [ ] Test simultaneous accept and decline, one successful release, stale HTTP replay, changed recipient state, failed actions, scope changes and disconnect. Require `go test -race -count=3 ./internal/dashboard` and `go test ./...` to pass.
- [ ] Commit only the dashboard Go service and tests.

### Task 3 · Build Messages with SolidJS

**Files:** Update `web/src/{api.ts,workspace.ts,main.tsx,Activity.tsx,App.module.css}` and tests. Add `Messages.tsx` and `Messages.module.css`. Reuse existing dialogs, controls, artwork and colors where appropriate.

**Interfaces:** Implement Task 2's fields in Snapshot, Action, Thread and DirectMessage. Route Messages through the existing workspace visit, conflict and refresh logic. Preserve Agents as the default. Use a Messages navigation button and h1. Maintain the Messages view when switching owners within it.

- [ ] Test UTF-8 limits, whitespace, lost writes and late snapshot responses in Vitest. Run `npm --prefix web test` to establish the failure.
- [ ] Show the named pair, held note and allowed decisions, then a chronological thread with reply selection and a composer. Bind decisions to the displayed snapshot. Gate sending on the local send grant. Show each message’s sender, timestamp and reply context, the 512-byte and 50-message limits and how to recover when full. Close obsolete confirmations, clear drafts across owner and thread changes, report errors accessibly and confirm disconnect. Use semantic forms, text interpolation, native multiline input and local times. Update activity labels without exposing content.
- [ ] Require `npm --prefix web test` and `npm --prefix web run build` to pass. Verify the built UI against Go and commit frontend changes.

### Task 4 · Verify the complete flow

**Files:** Add `web/e2e/messages.spec.ts`. Adjust only affected tests, implementation defects, `README.md` and `docs/roadmap/README.md`.

**Interfaces:** Run the production build via the existing Playwright fixture on disposable servers. Leave existing demo processes untouched.

- [ ] Test request, review, both decision paths, reply, reload, loss of access, fresh pairing and owner changes. Test a stale tab or lost send, draft isolation, keyboard focus, literal markup, multiline Korean and emoji, axe and 320px reflow. Establish a failing assertion with a negative control.
- [ ] Fix verified regressions. Document local usage and limitations, link the new design and plan, and leave outstanding roadmap items open.
- [ ] Pass frontend tests, build, Playwright, `go vet -tags dashboard ./...`, `go test ./...`, `go test -tags dashboard -race -shuffle=on -count=3 ./...` and `sqlc generate` with unchanged generated files. Check whitespace. Commit verified tests and documentation.
