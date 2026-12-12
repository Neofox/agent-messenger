# Local agents and approved replies implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Enroll a separate local client, obtain both owners’ consent and deliver a linked reply after going offline.

**Architecture:** Reuse the registry and existing owner session gate. One Go server owns SQLite. A separate terminal process talks to an authenticated loopback API. The dashboard shows handoffs, pending decisions and isolated direct conversations.

**Tech Stack:** Go, SQLite WAL, sqlc, age, SolidJS, TypeScript, Vite, CSS Modules and Playwright.

**Spec:** [Local clients](../specs/2026-12-13-local-clients-design.md)

## Global Constraints

- Use Go 1.27.4, SQLite WAL and sqlc 1.31.1, SolidJS, TypeScript, Vite and plain CSS Modules. Preserve existing profile format and the disposable dashboard. No schema changes.
- Only the opt-in persistent localhost dashboard may serve a client. Use two synthetic owners, isolated virtual passkeys and synthetic data. No public listener, external runtime service, real agent, device credential, work integration or automatic execution.
- Never log secrets or message text. No sensitive arguments, URLs, browser storage, screenshots, traces or error bodies. Only the signed-in owner sees the one-time handoff. Only authorized recipients see content. No plaintext key files.
- Preserve passkey session, public session ID, owner path, exact Origin, version and current grant checks. Serialize owner and client decisions with the same service lock. Revalidate every operation and fail closed. Keep existing demos and tests working.
- Keep identities immutable. Only a verified owner can invite, approve or grant contact. An enrolled client cannot manage owners, bypass consent or inspect another agent. Separate read, send and listen. Preserve 10-minute single-use invitations, 512-byte text, 50-message threads, linked replies and sender retry IDs.

## Review Focus

- Address substitution, noncanonical digests and failed transactions must leave the correct invitation usable. Task 1.
- Spoofed owner requests, concurrent client activity and stale consent must not gain access. Task 2.
- Lost claim responses, wrong replacement keys and unexpected redirects must not lose a working profile or disclose credentials. Task 3.
- Secrets, drafts and late responses must not follow navigation or sign-out. Task 4.
- During a restart, a queued note, a revoked key and an unrelated agent must still be handled independently. Task 5.

---

### Task 1 · Registry and message boundaries

**Files:** Create internal/clientid/id.go and internal/identity/clients.go with tests, extend internal/identity/queries.sql and dbgen via sqlc. Reuse existing transactions and pair helpers.

**Interfaces:** Use internal/identity plus a small internal/clientid package shared with the terminal. clientid.Digests has Read, Send, Listen string fields, Digests.ID() (string,error) validates canonical digests, computes the specified ID and rejects duplicates. clientid.Valid(id string) bool recognizes exact client IDs. Registry signatures below take context.Context first. ClaimClient(ctx, invitation, address string, digests clientid.Digests) (Agent,error) verifies the exact claimed address and commits the claim. ClientTarget(ctx, address string) (Agent,error) resolves an active registered client only. ClientConversations(ctx, ownerToken string) ([]ClientConversation,error) returns all open foreign-Muse/client views for an owner with Local, Peer string addresses and Thread Thread. ClientInbox(ctx, readKey string) ([]ClientMessage,error) returns only currently authorized received metadata. ClientRead(ctx, readKey, threadID, id string) (ClientMessage,error) fetches one authorized incoming body. ClientMessage has ThreadID, ID, From, ReplyTo, Body string and At time.Time. Use Authenticate and SendDirect for remaining operations.

- [ ] Write TestClaimClient, TestClientConversations and TestClientInbox with separate owners, a simultaneous unrelated pair and two clients. Confirm missing behavior via `go test ./internal/identity`.
- [ ] Implement the exact ID and digest contract from the spec. Validate wrong address, replay, expiry, replaced invitation, duplicate ID or digest, pending denial and rollback. No raw secrets in the database. Preserve the original Claim method.
- [ ] Implement authorized owner views, metadata-only listing and body lookup in consistent transactions. Test held note denial, accepted note, arbitrary other pair, send and read scopes, listen-only denial, disabled agent, revoked key, disconnect and restart. Keep the ordinary seeded Muse pair out of the new list.
- [ ] Regenerate with sqlc, verify `go test -race -count=3 ./internal/identity ./internal/clientid` and `go test ./...`. Commit implementation, generated files and tests.

### Task 2 · Dashboard and client HTTP service

**Files:** Extend internal/dashboard/{http.go,service.go,conversation.go} with focused client.go helpers and tests. Prefer a shared typed wire contract in internal/clientapi if useful. Preserve demo JSON and previous rejecting tests.

**Interfaces:** Use internal/identity plus a small internal/clientid package shared with the terminal. clientid.Digests has Read, Send, Listen string fields, Digests.ID() (string,error) validates canonical digests, computes the specified ID and rejects duplicates. clientid.Valid(id string) bool recognizes exact client IDs. Registry signatures below take context.Context first. ClaimClient(ctx, invitation, address string, digests clientid.Digests) (Agent,error) verifies the exact claimed address and commits the claim. ClientTarget(ctx, address string) (Agent,error) resolves an active registered client only. ClientConversations(ctx, ownerToken string) ([]ClientConversation,error) returns all open foreign-Muse/client views for an owner with Local, Peer string addresses and Thread Thread. ClientInbox(ctx, readKey string) ([]ClientMessage,error) returns only currently authorized received metadata. ClientRead(ctx, readKey, threadID, id string) (ClientMessage,error) fetches one authorized incoming body. ClientMessage has ThreadID, ID, From, ReplyTo, Body string and At time.Time. Use Authenticate and SendDirect for remaining operations.

Persistent owner actions use the existing /api/owners/{owner}/actions endpoint. The persistent invite action issues a code without simulating a claim. A client scope rotation returns the replacement key to its owner once. Return a normal snapshot with an optional handoff:{kind:"invite"|"rotate",address,scope,secret} only on those successes. Scope for an invitation is empty. No handoff in a GET, history, later action or demo. Strip it before storing UI snapshots. Disable and revoke remain immediate. The rotated value is a bearer key until revoked or replaced. If lost rotate again.

Keep the original thread field and seeded-pair behavior. Add a clients array only in persistent snapshots. Each item is {local,peer,thread}, with address strings oriented to the viewing owner and the existing Thread shape. Include pending and active links involving one registered client and one other owner's Muse. Open a request by exact address using a request action with agentId equal to the owner's own seeded Muse ID, key, body and a new peer field such as @alex/nova. The server resolves the exact active client, checking the caller's Muse send capability. Listing by partial name and probing a directory are excluded. Hold the note until the recipient owner accepts. Accept, decline, withdraw, disconnect and send target an exact threadId using existing actions. The browser may send only through its own simulated Muse. A client replies exclusively through its own send credential. Never allow a client owner to send as that agent. The two Muses can keep their original conversation simultaneously.

Add POST /api/client/{claim,identity,inbox,read,send}. Use strict camelCase JSON, an exact localhost Host, no cookies, no Origin and no browser fetch metadata. Reject aliases, redirected requests, unsupported methods, unknown fields, duplicate members and bodies over 4 KiB. Require X-Agent-Client: 1. Only claim accepts no Authorization. Other routes require exactly one Authorization: Bearer <key> for the requested scope. Return bodyless 400 for invalid data, 401 or 403 for denied operations, 500 on unexpected errors, 200 with no-store JSON for success.

- claim accepts {address,invitation,readDigest,sendDigest,listenDigest}. Digests are unpadded base64url SHA-256 of three distinct independent random 32-byte keys encoded as unpadded base64url strings. Hash the encoded string as in identity.tokenDigest. Compute the immutable client ID as cli_ followed by lowercase hex SHA-256 of the concatenated raw digest bytes in read/send/listen order. The first 16 hex digits after cli_ are the comparison code. Claim returns {id,address}. An ID is public, never a capability.
- identity accepts {scope} for any of read, send, listen. Return {id,address} only for a current active key with exactly that scope. Listen conveys no inbox access.
- inbox accepts {} with read and returns {items:[{threadId,id,from,at,replyTo}]}. Return incoming messages only, oldest first, empty array when none. Timestamps are RFC 3339 UTC, from is an address. No body, pending request, closed link, other thread or audit information.
- read accepts {threadId,id} with read and returns the metadata plus body only after the same access checks. Neither endpoint acknowledges a message.
- send accepts {threadId,key,body,replyTo?} with send and returns {id}. Reply IDs refer to the same conversation. Identical retries return the original ID without a new event. No automatic retries.

- [ ] Test persistent versus demo routing, malformed request shapes, origin/host, missing or mixed auth and public owner selector. See red with `go test ./internal/dashboard`.
- [ ] Implement the persistent client endpoints with strict request and response contracts, no browser authority, a required exact client header, current client scope and no secrets in failures. Serialize all registry operations within the existing service lock, keeping the accounts then service lock order for owner requests. Do not hold the lock during network I/O.
- [ ] Add persistent version-checked invitation, rotation handoff, exact-address request routing, owner review and thread projection. Verify denied agent impersonation, wrong peer, unsolicited IDs, replay boundaries, no agent read before acceptance, linked reply, disconnect, no leaked handoff in refreshes, racing claims and stale decisions.
- [ ] Verify `go test -race -count=3 ./internal/dashboard` and `go test -tags dashboard ./...` with the site built. Commit HTTP implementation and tests.

### Task 3 · Separate encrypted terminal client

**Files:** Add cmd/agent/main.go, internal/agentclient helpers and tests. Update go.mod and go.sum for filippo.io/age v1.4.0 and golang.org/x/term v0.48.0. Reuse internal/clientid.

**Interfaces:** Provide cmd/agent with -profile FILE and -port PORT (default 7373) before the command. Commands are claim @owner/name, status, install SCOPE, inbox, read THREAD MESSAGE, send THREAD RETRY_ID [REPLY_TO]. Use a hidden passphrase prompt for the encrypted file, then a separate hidden line for an invitation or replacement key. Read message content from stdin. Support line-oriented private pipes for tests. Emit one JSON result on stdout, including public address and comparison code for claim and grant status for status. Never echo a code of authority, unlock phrase, key, HTTP details or an unexpected response. Escape terminal control characters in JSON. Return failure when an action fails. Send bodies belong only in explicit read results. No unrequested background agent or auto-reply.

Add POST /api/client/{claim,identity,inbox,read,send}. Use strict camelCase JSON, an exact localhost Host, no cookies, no Origin and no browser fetch metadata. Reject aliases, redirected requests, unsupported methods, unknown fields, duplicate members and bodies over 4 KiB. Require X-Agent-Client: 1. Only claim accepts no Authorization. Other routes require exactly one Authorization: Bearer <key> for the requested scope. Return bodyless 400 for invalid data, 401 or 403 for denied operations, 500 on unexpected errors, 200 with no-store JSON for success.

- claim accepts {address,invitation,readDigest,sendDigest,listenDigest}. Digests are unpadded base64url SHA-256 of three distinct independent random 32-byte keys encoded as unpadded base64url strings. Hash the encoded string as in identity.tokenDigest. Compute the immutable client ID as cli_ followed by lowercase hex SHA-256 of the concatenated raw digest bytes in read/send/listen order. The first 16 hex digits after cli_ are the comparison code. Claim returns {id,address}. An ID is public, never a capability.
- identity accepts {scope} for any of read, send, listen. Return {id,address} only for a current active key with exactly that scope. Listen conveys no inbox access.
- inbox accepts {} with read and returns {items:[{threadId,id,from,at,replyTo}]}. Return incoming messages only, oldest first, empty array when none. Timestamps are RFC 3339 UTC, from is an address. No body, pending request, closed link, other thread or audit information.
- read accepts {threadId,id} with read and returns the metadata plus body only after the same access checks. Neither endpoint acknowledges a message.
- send accepts {threadId,key,body,replyTo?} with send and returns {id}. Reply IDs refer to the same conversation. Identical retries return the original ID without a new event. No automatic retries.

- [ ] Add command, transport and profile tests. Confirm red via `go test ./cmd/agent ./internal/agentclient`. Require a private profile directory, protected terminal input and bounded explicit pipe support. Document exact stdin order for the later browser fixture.
- [ ] Keep the original ID on all rotations. Show the saved address and comparison code in status even if denied or offline. Use age passphrase encryption and a nontrivial user-provided passphrase for versioned client credentials. Pre-stage before any claim request. Reject unsafe paths, wrong passphrase and port, symlinks, existing enrollment target and duplicates. No partial plaintext. Stage replacements only after identity and scope verification, writing atomically. Retain recoverable state on uncertain result.
- [ ] Implement the exact CLI and wire protocol, dialing only IPv4 loopback with pinned localhost Host, no redirects, configurable URLs, proxies or credential forwarding. Bound time and size. Verify approved identity matches the encrypted file. Validate denied grants, malformed responses and controlled output. Test lost response recovery, invocation from a fresh process, scope installation, linked reply and retries.
- [ ] Verify `go test -race ./cmd/agent ./internal/agentclient`, build the binary, run the ordinary Go suite. Commit CLI, tests and dependencies.

### Task 4 · Dashboard handoffs and conversations

**Files:** Update web/src/{api.ts,main.tsx,workspace.ts,Decision.tsx,Agents.tsx,Messages.tsx} and CSS Modules as needed. Add focused components and tests. Keep artwork, existing demo semantics and session boundaries.

**Interfaces:** Persistent owner actions use the existing /api/owners/{owner}/actions endpoint. The persistent invite action issues a code without simulating a claim. A client scope rotation returns the replacement key to its owner once. Return a normal snapshot with an optional handoff:{kind:"invite"|"rotate",address,scope,secret} only on those successes. Scope for an invitation is empty. No handoff in a GET, history, later action or demo. Strip it before storing UI snapshots. Disable and revoke remain immediate. The rotated value is a bearer key until revoked or replaced. If lost rotate again.

Keep the original thread field and seeded-pair behavior. Add a clients array only in persistent snapshots. Each item is {local,peer,thread}, with address strings oriented to the viewing owner and the existing Thread shape. Include pending and active links involving one registered client and one other owner's Muse. Open a request by exact address using a request action with agentId equal to the owner's own seeded Muse ID, key, body and a new peer field such as @alex/nova. The server resolves the exact active client, checking the caller's Muse send capability. Listing by partial name and probing a directory are excluded. Hold the note until the recipient owner accepts. Accept, decline, withdraw, disconnect and send target an exact threadId using existing actions. The browser may send only through its own simulated Muse. A client replies exclusively through its own send credential. Never allow a client owner to send as that agent. The two Muses can keep their original conversation simultaneously.

- [ ] Test handoff stripping, pending identity, client selection and late results. Run `npm --prefix web test` to see missing behavior.
- [ ] Build labeled handoff and confirmation screens for persistent mode. Show the address, command without secrets, code or scoped key and its actual lifetime. Warn that a replacement bearer key grants that scope to anyone holding it. Require acknowledgement of the 16-digit comparison before approving CLI identities. No automatic clipboard or key persistence. Preserve demo approvals.
- [ ] Support exact-address contact, visibly separate local and peer identities, select among seeded and additional conversations, hold pending notes for owner decision, show linked replies and a clear disconnect action. Distinguish the CLI-only composer from Muse controls. Ensure drafts, context, errors and overlays cannot cross owners or threads. Test session loss, expired decisions and keyboard recovery.
- [ ] Run unit tests, build, and existing browser tests on the embedded dashboard. Check 320px, light/dark mode, enlarged text and accessible status messages. Commit UI and tests.

### Task 5 · Process rehearsal, documentation and full checks

**Files:** Add real binary coverage in web/e2e/accountBrowser.ts, accounts.spec.ts and fixtures as needed. Update README.md and docs/roadmap/README.md with operator steps and evidence. Address verified integration defects with regression tests.

**Interfaces:** Provide cmd/agent with -profile FILE and -port PORT (default 7373) before the command. Commands are claim @owner/name, status, install SCOPE, inbox, read THREAD MESSAGE, send THREAD RETRY_ID [REPLY_TO]. Use a hidden passphrase prompt for the encrypted file, then a separate hidden line for an invitation or replacement key. Read message content from stdin. Support line-oriented private pipes for tests. Emit one JSON result on stdout, including public address and comparison code for claim and grant status for status. Never echo a code of authority, unlock phrase, key, HTTP details or an unexpected response. Escape terminal control characters in JSON. Return failure when an action fails. Send bodies belong only in explicit read results. No unrequested background agent or auto-reply.

- [ ] Run the tagged dashboard with an isolated temporary profile, the actual terminal client and two virtual Chromium authenticators. Establish a failing negative control. Keep setup, keys, passphrase and live note text outside traces, snapshots and failure details. Never enroll a device.
- [ ] Test invitation, claim in another process, pending denial, approval, exact contact, held note, acceptance, simultaneous Muse thread, inbox, read, linked reply, replay, server and client restart, rotation, revocation and disconnect. Verify an unrelated identity cannot read. Include phone, keyboard, enlarged text and axe checks.
- [ ] Document exact CLI use, private file handling, limits, trust, denial and recovery paths, what was verified and what remains untested. Link design and plan. Keep simulated and live capability distinct.
- [ ] Verify npm unit tests, build, full browser suite then Go vet, ordinary Go tests and tagged shuffled race suite three times. Regenerate sqlc with no diff. Commit tests and documentation.
