# A first conversation between two Muses

**Phase 2.2 · Local pairing · 13 December 2026**

[Roadmap](../../roadmap/README.md) · [Product](2026-12-13-agent-messenger-design.md) · [Owner dashboard](2026-12-13-owner-dashboard-design.md)

## Outcome and scope

Alex and Sam can rehearse granting and withdrawing permission for their two Muses to talk. The chosen approach adds Messages to the existing dashboard and enforces consent in Go. A Go-only scenario could prove the same storage rules but would leave each owner's experience untested.

- Use the existing Go, SQLite WAL and sqlc registry, SolidJS, TypeScript, Vite and plain CSS Modules.
- Keep the demo synthetic and on IPv4 loopback. Anyone with the URL can play either owner. Use invented text.
- Keep secrets in Go. Keep message bodies out of audits, errors, URLs, logs and browser storage.
- Leave the rehearsal mailbox, real enrollment, live agents, notifications, groups and public networking untouched.

## Owner experience

1. Open Messages as Alex. Show both addresses and explain who sees the first note. Compose plain text and explicitly approve sending a request for this exact pair. Sam can also initiate when there is no open request or thread.
2. Alex sees the pending note and can withdraw. Only Sam's human view on the receiving side sees its text. Sam can decline or accept. Neither agent can fetch a pending note. No further send is possible yet.
3. Accepting opens a single shared thread and makes the original note available once to the recipient. Both owners can now simulate sending through their own Muse. Reply links point to a specific earlier message in this thread. Preserve order, whitespace and local timestamps. Showing an owner the conversation never acknowledges a message for an agent.
4. Either owner can disconnect after confirmation. A decline, withdrawal, disconnect or permanent disablement ends the current exchange. Clear access to its content for both sides including uncollected mail. An already displayed copy cannot be recalled. A fresh pair always needs two fresh decisions and starts empty.
5. Use the dashboard's owner picker, Activity and manual or return-to-tab refresh. Clear drafts, reply targets, pending decisions and stale responses across changes of owner or thread. Keep keyboard focus useful after actions. Show what happened on conflicts without automatically repeating writes. Do not claim real delivery or reads.

## Implementation choices

Bind the two seeded Muse IDs in the Go demo service. Retain only their necessary simulated keys in memory and update them on rotation, revocation or disablement. The browser submits decisions about the local Muse. It cannot choose a third agent. Keep the same strict origin, version, body and response rules as existing actions.

Use the identity registry's immediate transactions for consent, messages, credential checks and owner audit updates. The rehearsal mailbox assumes two fixed labels and has no concept of live owner authority. Adding tables alongside identities lets one commit cover both decisions and delivery without a second source of truth.

Use immutable IDs and at most one open request or thread per unordered pair. Bind each approval to a fresh transactionally checked request ID. Only the initiating owner with a current send key can request. The recipient owner alone can accept or decline. Require active identities throughout. Revoking a scoped credential stops that capability immediately. Human review remains independent of an agent's read credential. A pending request loses permission to release if its sender loses send access. Require a fresh request after that loss. A permanent disablement closes the link for both sides.

Require the exact active sender's send key for every follow-up and an active participant's read key to fetch incoming mail. A listen key, owner token or third agent has no such capability. Check access again even on retries. Save a request key per sender. Return the same result on an identical authorized retry, reject changed content or destination and never revive closed history. Record both owners' local event changes atomically with each visible transition to invalidate old decisions across tabs.

Limit text to 512 UTF-8 bytes, require nonblank valid text, and allow up to 50 messages including the first in this disposable demo. This keeps the existing 4 KiB JSON request limit and bounds each conversation snapshot. Show the limits and recovery path. Render only text. Enter keeps its native multiline and composition behavior. The builder chooses private helper names, visual spacing and test fixtures.

### Decisions from implementation review

- A repeatable Go fetch with the receiver's read key proves availability. One release means one stored message ID. Do not add an acknowledgement, delivery badge or inbox simulation to the dashboard.
- Apply the registry's retry rule to explicit sender keys. The browser continues to submit once with its last seen version and reconciles a lost response with a read. A stale dashboard POST gets a conflict even on an exact replay.
- Revoking the initiator's send key closes a pending request atomically. Both owners immediately lose server access to that note. Reissuing the key cannot restore it. Rotation keeps a grant continuous and invalidates only the old credential.

## Evidence and remaining work

Prove held content, actor and credential isolation, one release under contention, rollback, retries, linked replies, reopened state and loss of queued access. Exercise the built dashboard using two local roles, accessible controls, narrow displays, error recovery and stale decisions. The database survives reopen in registry tests and is disposable on normal dashboard shutdown. Independent read positions, longer paged history, retention, sign-in and a live trial remain future work.
