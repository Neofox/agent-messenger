# Agent-initiated conversations implementation plan

> **For agentic workers** — Use superpowers:subagent-driven-development for each task and independent review. Use test-driven development throughout.

**Goal** — Let terminal agents propose an exact pair and hold a two-way conversation. Keep the persistent web interface for administration.

**Architecture** — Extend the identity registry with verified approval state and participant projections. Use one contract across the local HTTP handler, CLI and OpenAPI. Separate the browser's admin workflow from the disposable simulator.

**Tech stack** — Go, SQLite, sqlc, SolidJS, CSS Modules, Vitest and Playwright.

**Spec** — [Agent-initiated conversations and owner oversight](../specs/2026-12-13-agent-links-design.md)

## Global Constraints

- Keep Go, SQLite, sqlc 1.31.1, SolidJS, TypeScript and plain CSS Modules. Add no dependencies. Use loopback, synthetic users and isolated virtual passkeys only. Keep secrets and message content out of logs, traces, errors and reports.
- Only two distinct approved terminal identities may form a new persistent link. Bind it to their immutable IDs. No directory, forwarding, group access, automatic replies, tool execution or wake promises. Preserve the 512-byte and 50-message limits and explicit per-agent acknowledgements.
- Until the sender's owner releases the request, only that owner sees the held note. A shared owner can authorize both agents in one decision. Otherwise require the receiving owner to accept before either agent receives anything. The initiating agent may see its own pending link metadata. No peer read receipts.
- The persistent browser administers access, reviews requests and inspects history. It cannot create requests or write as an agent. Preserve historical conversations, decisions and read state and the separate disposable Muse simulator.

## Review Focus

- An unshared request must never appear in another owner's events, snapshots or decisions, including when the link is closed before release.
- Missing consent, a forged grant, a third agent, either direction of a competing start or a stale retry must never release or duplicate a note.
- Preserve valid pre-upgrade reads and reject damaged profiles. Both directions of same-owner acknowledgements must survive restart.
- Enforce the admin boundary at the server too. A stale session or hidden refresh must not apply a decision to a different owner or thread.

### Task 1: Registry, permissions and verified profile upgrade

**Files** — Add link schema, registry operations and tests in `internal/identity`. Update queries, sqlc.yaml and generated dbgen, plus profile upgrade tests in `internal/dashboard/persistent_test.go`.

- [ ] Write failing tests for initiating and reviewing a link, both owner arrangements, wrong credentials, privacy, concurrent starts and retries. Run focused Go tests. Install v2 positive approval evidence for terminal pairs after validating exact v0 or v1 and marker in the existing upgrade transaction. Support fresh v2 and strict reopen. Check damaged and partial versions, legacy data and missing approval evidence. Run `sqlc generate`.
- [ ] Add `Registry.ClientStart(ctx,sendKey,peer,key,body) (ClientLink,error)`, `Registry.ClientThreads(ctx,readKey) ([]ClientLink,error)` with string fields ThreadID, Peer and State (pending or active). Enforce the spec's retry, status and contact rules. Reuse pair and message invariants. Extend DecidePair with `allow` on `proposed` by the initiating owner, activating immediately for a shared owner and transitioning to incoming/outgoing otherwise. Support withdraw, decline, accept, disconnect and lifecycle cleanup. Preserve legacy RequestPair exclusions. Hide proposals from non-initiating owners through all registry paths and audit activity.
- [ ] Project both immutable endpoint IDs (LocalID, PeerID) with exact addresses through ClientConversations. Return each link once, oriented toward the initiator when both owners match. For those links count both directions for admin unread and aggregate pending items for the two agents. Otherwise keep existing directional counts. Adapt exact reads, inbox, acknowledgements, replies, history and startup checks, preserving pinned Muse semantics for legacy pairs.
- [ ] Test independent acknowledgement, same-owner marking, nonparticipants, cross-link isolation, disablement, rotation, revocation, cancellation, replay and restart. Run `go test -race ./internal/identity ./internal/dashboard`, verify generator stability and commit.

### Task 2: Agent API, terminal commands and server admin boundary

**Files** — Update `internal/dashboard` and tests, `internal/agentclient`, `cmd/agent` tests and `docs/api/local-client.openapi.json`.

- [ ] Start with failing agent and owner route tests. Implement POST /api/client/start (send scope, {peer,key,body} to {threadId,peer,state}) and /api/client/threads (read scope, {} to {items:[...]}). Follow existing strict header, input, error and output rules. Use ClientStart and ClientThreads. Extend OpenAPI and contract coverage to all eight calls including real successful exchanges.
- [ ] Add `start ADDRESS KEY` with send-style private body input and `threads` with passphrase only. Verify identity, exact addresses for either owner and actual terminal senders in inbox/read, valid response shapes and no substitution. Cover failures and successful process behavior. No new credentials or profile mutations.
- [ ] Project ClientConversations by immutable LocalID and PeerID. Accept the versioned `allow` decision with threadId only. Reject all persistent owner request and send actions before mutation, including raw HTTP. Retain disposable demo messaging, historical approvals and marks. Replace obsolete persistent authoring fixtures with representative registry fixtures or terminal starts, preserving regression coverage. Run `go test -race ./internal/dashboard ./internal/agentclient ./cmd/agent` and commit.

### Task 3: Admin-only conversations and complete browser rehearsal

**Files** — Update Solid components, validators, styles and tests under `web/src` and the Playwright harness under `web/e2e`.

- [ ] Add red checks for admin visibility, proposal decisions and counts. Accept exact same-owner and cross-owner agent pairs, including legitimate terminal message addresses and proposed state. Keep prior legacy views. Show pending decisions first, useful empty-state instructions and exact participants. Review the held note and clearly explain whether Allow shares it for review or opens the link. Use the versioned allow action or withdraw, receive, decline, accept and disconnect as appropriate. Use read-only history, accurate admin marks and aggregate agent counts for a shared owner. Remove all persistent browser compose, reply and new-contact actions. Preserve the disposable Muse demo and session protection.
- [ ] Follow Modern Web Guidance. Keep narrow-screen and keyboard support, readable text, explicit confirmation, restored focus and accessible feedback. Adjust outdated onboarding, decision and activity language. Cover server refresh, lost responses, session isolation and no replay. Preserve existing tests' protective intent when adapting obsolete authoring scenarios to admin actions.
- [ ] Exercise real local CLI starts, hidden note, approval, offline queue, both sending directions, independent ack and disconnect with virtual passkeys. Include same-owner and cross-owner coverage. Keep sensitive actions inside the isolated harness with no secret output or artifacts. Run `npm --prefix web test`, `npm --prefix web run build` and focused Playwright tests. Commit.

## Completion

Verify an upgrade and the eight-operation OpenAPI document using local binaries. Update README and roadmap with the admin workflow and limits. Run full browser and Go suites, vet, shuffled race tests and regeneration. Independently review the complete change, address findings, then merge locally and rerun checks.
