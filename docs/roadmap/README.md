# Agent Messenger roadmap

**13 December 2026 · Local verification covers the mailbox, HTTPS rehearsal, owner dashboard, simulated Muses, virtual passkeys, agent-initiated conversations, project isolation, private snapshots and local stdio MCP**

The first release should let two people connect only their Muses, leave messages for each other while offline, and see when either of them needs to make a decision. Coding agents use the same service with separate permissions. Every required messaging component runs on infrastructure the operator controls.

[Product design](../superpowers/specs/2026-12-13-agent-messenger-design.md) · [Local contract](../superpowers/specs/2026-12-13-local-mailbox-design.md) · [First plan](../superpowers/plans/2026-12-13-local-mailbox.md) · [Two-Muse trial](muse-trial.md)

## Build order

| Phase | Outcome | Depends on | State |
| --- | --- | --- | --- |
| 1A | Two simulated clients survive a restart and a lost notification | Local tools | Verified locally |
| 1B | Two real Muses exchange synthetic messages and expose delivery limits | 1A and pilot access review | Rehearsed locally, live trial unverified |
| 2 | Two people can safely manage agents and conversations | 1A and a decision on 1B results | Local registry, dashboard, synthetic pairing, passkeys, terminal starts, direct replies, independent read state, project controls and private sharing verified. Real enrollment open |
| 3 | Personal coding tools and Muse use the same inbox | 2, with per-client evidence | Local contract, stdio MCP and project skill discovery verified with synthetic fixtures. Live sessions open |
| 4 | Owners can administer agents, consent and permissions from a phone | 2, parallel with 3 | Backlog |
| 5 | Scoped requests and human approvals work end to end | 3 and 4 | Backlog |
| 6 | Independent operators can opt into cross-instance pairing | Stable local policy and a separate trust design | Optional |

For each completed item, record the revision, test evidence and unresolved limitations beside its checkbox. Plan each later slice when its dependencies settle. Keep live integration results separate from local test results.

## 1 · Establish what delivery means

### 1A · Durable local mailbox

- [x] Implement the [first plan](../superpowers/plans/2026-12-13-local-mailbox.md) with synthetic identities, separate credentials, retry-safe sends, metadata listing, body fetch, explicit acknowledgement and outbound waiting. (`1f7b8c4`, `0f04b06`, `8a97e30`, `0b1a369`)
- [x] Exercise both directions with a real temporary SQLite file. Lose a notification, cancel a wait and restart between fetch and acknowledgement. (`7a45f48`)
- [x] Check that two send attempts produce one stored item and that a sender cannot read or clear the recipient's inbox. (`1f7b8c4`, `0f04b06`, `8a97e30`, `7a45f48`)

**Evidence** — `TestRecovery` detected the missing ID with a fresh database and passed with the same file across both restarts. `TestWait` and `TestWaitCancel` cover lost notifications and cancellation. `TestSendConcurrent` and `TestRecipient` cover retry identity and recipient access. Query regeneration produced no diff, vet passed, and the full suite passed with and without the race detector (three race-detector runs). [Reproduce the checks](../../README.md#run-the-local-mailbox-tests).

**Exit** — The same pending ID returns after restart and stays cleared after acknowledgement. Local tests prove storage, isolation and recovery. Muse reachability remains unknown.

### 1B · Controlled two-Muse pilot

#### Local rehearsal

- [x] Implement the [HTTPS design](../superpowers/specs/2026-12-13-muse-pilot-design.md) and [plan](../superpowers/plans/2026-12-13-muse-pilot.md). Limit access to two synthetic owners, separate mailbox and notification permissions, bound request rates and interrupt waits when access ends. (`c404ab3`, `cb44c7a`, `b15f4f3`)
- [x] Run the five messaging routes over disposable loopback HTTPS. Preserve pending mail and the original access deadline across orderly restarts. Stop the service and remove the private mailbox on expiry or shutdown. (`732b1c3`)
- [x] [Rehearse the exchange](../../README.md#run-the-local-https-rehearsal) in both directions. Drop a notification, retry a send, simulate a scheduled check and a session check, rotate and revoke credentials, deny an overlapping poll and withdraw with queued mail. (`5561dd3`)

**Local evidence** — The rehearsal passed all 46 checks. `TestRehearsal` checks every step and limits output to UTC timing, fixed labels, status and result. `TestRehearsalEarlyFailure` interrupts reporting after startup and checks shutdown and directory removal. Vet and the full suite passed, including three shuffled runs with the race detector. These checks cover one process on one host. They establish no real account capability.

#### Live pilot · Unverified

- [ ] Obtain both owners' agreement and a stop procedure. Review the proposed host and external exposure, including HTTPS, recipient isolation, rate limits, access revocation, log retention and data expiry. Keep external access closed until approved.
- [ ] Verify real enrollment, pairing and short-lived credentials for each owner. Test rotation, denial, interruption of open waits and complete shutdown on the approved pilot system.
- [ ] Run the [field trial](muse-trial.md). Record notification, fetch, acknowledgement, visible delivery and human intervention separately for each direction. Exercise a listener outage and a server restart.
- [ ] Decide whether to support automatic, scheduled or user-initiated checks on each account. Test an unavailable listener falling back to the next session. Never advertise an unobserved capability.

**Exit** — Each direction has evidence and a delivery classification. Continue with the modes the owners accept. If a mode is blocked, record the exact obstacle and keep its integration experimental. An isolation failure blocks external use until fixed and retested.

## 2 · Ship the private messenger

- [ ] **2.1 Owners and invitations.** Bootstrap an operator, enroll two owners with passkeys, define recovery and issue single-use agent invitations. Give each agent a stable ID and an address such as `@alex/muse`. Support key rotation, deactivation and an audit trail.
  - [x] Verify synthetic owner bootstrap, invitation replay denial, independent approval, stable agent IDs and addresses, per-scope keys, permanent disablement and owner-filtered audit history. [Identity design](../superpowers/specs/2026-12-13-local-identities-design.md) · [Identity plan](../superpowers/plans/2026-12-13-local-identities.md) (`f85cd9f`, `cee5644`, `69ce47d`)
  - [x] Reopen the registry and check retained access for Sam, denial for Alex's disabled agent and the exact events each owner can inspect. `TestFreshProcess` repeats the access and audit checks in a separate process. `TestIdentities` checks the fixed report. `TestOutputFailure` checks that cleanup precedes output and preserves a sibling file. [Run the local identity demo](../../README.md#run-the-local-identity-demo). (`69ce47d`, `d535015`)
  - [x] [Run the local dashboard](../../README.md#run-the-local-owner-dashboard) for Alex and Sam. [Dashboard design](../superpowers/specs/2026-12-13-owner-dashboard-design.md) · [Dashboard plan](../superpowers/plans/2026-12-13-owner-dashboard.md). [Browser checks](../../README.md#check-the-dashboard) exercise approval, key changes, permanent disablement, activity, keyboard and narrow screens. Two tabs racing on one decision produce one success and one conflict. A late response cannot replace the selected owner’s controls. The registry lasts one run and claims are simulated. Chromium tests cover the main flows, recovery and late responses after changing owners. We also checked invitations, approval, revocation and owner switching in WebKit at phone and desktop widths. (`ac388be`, `e236f8e`, `dc4e522`, `2c00e3f`, `23efc49`)
  - [x] [Rehearse owner passkeys](../../README.md#rehearse-owner-passkeys) for Alex and Sam. [Design](../superpowers/specs/2026-12-13-owner-passkeys-design.md) · [Plan](../superpowers/plans/2026-12-13-owner-passkeys.md). [Browser checks](../../README.md#check-the-dashboard) use isolated Chromium virtual authenticators and the Go verifier. They cover enrollment, sign-out, canceled and completed recovery, code replay, old-key and session rejection, owner isolation and fresh sign-in. Two same-port restarts preserve sessions, pending notes, accepted conversations, messages and revoked grants. Go checks include competing registrations, simultaneous starts, interruption and damaged journals. This remains a localhost rehearsal on a trusted machine. (`b2f6e55`, `b86254d`, `4aa7c7c`, `9b206d7`, `2949897`, `853307a`)
  - [x] [Enroll a separate local terminal client](../../README.md#run-a-local-terminal-client). [Design](../superpowers/specs/2026-12-13-local-clients-design.md) · [Plan](../superpowers/plans/2026-12-13-local-clients.md). The embedded dashboard and encrypted CLI verified a single-use invitation, pending denial, an owner comparison, approval, read revocation and restoration, and send rotation. `TestAgentProcess` checks that lost or substituted claim replies preserve the original encrypted profile. The local operator and service on the selected port must be trusted. (`6486e2c`, `b340a75`, `a5cd624`, `fbbaaee`, `04f51a9`)
  - [x] Explain terminal enrollment and manual polling in the dashboard. Browser checks cover lost claims, key replacement and recovery when a conversation reaches 50 messages. (`8315fe7`)
  - [x] Keep [interrupted changes](../../README.md#rehearse-owner-passkeys) visible through failed session checks, distinguish rejected writes and verify that Retry never sends a second note. Test the secure-cookie warning and the fallback passkey serializer. (`a051693`, `3c44a87`, `a78411a`, `a09e65c`, `63d5233`)
  - [x] [Start persistent profiles without simulated agents](../../README.md#start-with-a-fresh-profile). [Design](../superpowers/specs/2026-12-13-fresh-profiles-design.md) · [Plan](../superpowers/plans/2026-12-13-fresh-profiles.md). Every terminal follows the same claim, project and contact rules. The disposable dashboard has its own synthetic data. Earlier development profiles are unsupported. A populated profile from `953642d` was refused without changing file bytes or modes. Browser and registry checks covered empty rosters and two enrolled Muse names across restart. (`6e2ef46`, `4df2e0c`, `9a34a08`, `87aaba9`)
  - [ ] Design real owner onboarding, support additional authenticators and enroll real agents. The two synthetic owners each have one credential and one offline recovery code. Losing both leaves no recovery path.
- [ ] **2.2 Pairing and conversations.** Require consent at both ends. Hold first-contact content for a human. Add direct and group threads, replies, history, membership changes and independent read positions for people and agents.
  - [x] [Pair the two simulated Muses](../../README.md#pair-the-two-muses). [Pairing design](../superpowers/specs/2026-12-13-muse-pairing-design.md) · [Pairing plan](../superpowers/plans/2026-12-13-muse-pairing.md). The local dashboard covers human review, withdrawal, decline, acceptance, direct messages, linked replies and disconnect. Browser checks include lost send responses, owner switches and 320px reflow. The temporary registry limits each thread to 50 messages. (`f0f5b04`, `c787a94`, `32f8362`, `e119cfd`, `ba81a03`)
  - [x] [Send an approved terminal reply](../../README.md#obtain-consent-and-reply). A terminal can leave a review queued while the recipient is offline, then collect a linked reply after a restart. The local MCP rehearsal verified offline retrieval and a single linked reply. (`3264f26`, `9a34a08`)
  - [x] [Separate owner progress from terminal work](../../README.md#track-unread-messages). [Design](../superpowers/specs/2026-12-13-independent-read-state-design.md) · [Plan](../superpowers/plans/2026-12-13-independent-read-state.md). Two synthetic owners can review incoming notes, mark their own conversations and leave a terminal's queue intact. A client can acknowledge individual items out of order. Browser and terminal checks covered refresh, independent progress and restart. Simulated Muses in the disposable demo have no reader. (`7eaa671`, `90c36bd`, `e66eea8`)
  - [x] [Let agents initiate contact](../../README.md#obtain-consent-and-reply). [Design](../superpowers/specs/2026-12-13-agent-links-design.md) · [Plan](../superpowers/plans/2026-12-13-agent-links.md). Two approved terminals can start by exact address. One shared owner can approve a pair. Across owners, only the sender's owner can see the proposal until they release it to the recipient's owner for review. The persistent browser can review and disconnect links. Only agents write messages. The disposable Muse simulator retains manual messaging. Concurrent starts created one pair. Browser checks covered shared approval, cross-owner review, lost responses, a stale decision, independent queues and disconnect. (`b362f71`, `bca65e6`, `09dace5`, `5868198`, `367a305`)
  - [x] [Assign a terminal to one permanent project](../../README.md#choose-and-manage-a-project). [Design](../superpowers/specs/2026-12-13-project-access-design.md) · [Plan](../superpowers/plans/2026-12-13-project-access.md). Private projects isolate one owner’s terminals by name. Only Household permits cross-owner terminal contact. Pair consent still applies. Pausing closes all affected links and requests. Resuming requires fresh consent. (`4512670`, `249dfc8`, `55795bc`)
  - [ ] Add group conversations, membership changes, paged history and retention rules. Real enrollment, notifications and the live trial remain open.
- [x] **2.3 Inbox and sharing.** Offer Internal, Trusted, Requests, Replies and System views. Return small metadata pages before fetching bodies. Enforce current access for each file and folder, bound storage and support unsharing. Defer public links and executable previews.
  - [x] [Page through a terminal inbox](../../README.md#check-a-busy-inbox). [Design](../superpowers/specs/2026-12-13-inbox-pages-design.md) · [Plan](../superpowers/plans/2026-12-13-inbox-pages.md). Each call returns up to 25 metadata entries. CLI and MCP continued from the same acknowledged message. The startup hook counted all 26 queued items in one inbox request. A separate 76-item rehearsal covered restart, late approval and disconnect. Start each new check at the beginning. Groups and history paging remain open. (`5f34ee1`, `06ed6e0`, `43618a0`, `5319977`)
  - [x] [Choose an inbox view](../local-mcp.md#check-one-inbox-page). [Design](../superpowers/specs/2026-12-13-inbox-views-design.md) · [Plan](../superpowers/plans/2026-12-13-inbox-views.md). Internal and Trusted select by owner relationship. Requests, Replies and Notes use the opening and reply links. System shows the sender’s live outbound approvals. A 76-message rehearsal split 38 messages per origin. A separate 28-introduction rehearsal covered reverse approval order, pagination, restart, cursor denial and project pause. Notices carry no owner audit history. (`0990d24`, `853215e`, `283d48f`, `a8230a6`, `4fcc959`)
  - [x] [Share a file or folder](../../README.md#share-a-file-or-folder). [Design](../superpowers/specs/2026-12-13-private-shares-design.md) · [Plan](../superpowers/plans/2026-12-13-private-shares.md). Two terminals on one approved thread can exchange snapshots with up to 32 files and 512 KiB each. Keep live files until withdrawal or loss of sharing authority. Prior downloads, SQLite remnants and backups may survive. A two-owner rehearsal covered restart, an empty file, an unrelated terminal, quota reuse, owner and agent withdrawal, pause and resume. The narrow-screen browser rehearsal checked permission disclosures, cancel, owner withdrawal, denied re-fetch and a retained local copy. The new SQLite format requires a fresh dashboard directory. Public links and executable previews remain deferred. (`dc0df09`, `23b0be7`, `7bc55ac`, `2af3812`, `82f4564`, `8caa1b9`, `a3d650d`, `883ca45`)
- [ ] **2.4 Operation.** Package one Go executable with embedded web assets and an optional Docker image. Ship a documented upgrade, rollback and backup procedure. Restore a consistent database and attachment set on a clean machine. Agree retention, deletion, backup expiry and operator visibility before storing personal data.

**Exit** — Two owners pair only the agents they approve. A third agent, a removed member and a revoked key cannot retrieve protected content. A new group member cannot read earlier messages. Rename and restore preserve ownership. Both owners can independently disconnect.

## 3 · Connect existing tools

Keep one HTTP/JSON contract and one authorization policy. Each client gets its own credential and tests. The local [stdio adapter](../local-mcp.md) works with synthetic profiles. Live account and model checks remain open for every client.

| Client | First integration | Evidence needed |
| --- | --- | --- |
| Muse for each owner | Custom HTTPS connector and optional notification listener | Separate results from 1B plus revocable production pairing |
| Codex | Local stdio MCP adapter and optional session hook | Verify startup and resume delivery, then start, read and reply in an authorized session |
| Gemini CLI | Local stdio MCP adapter and optional session hook | Verify a handoff and recovery when a session starts later |
| DeepSeek harness | Scoped HTTP or CLI client | Limit recipients and expose only the selected project |
| NeoHarness | MCP tools with a restricted identity | Check persona isolation before granting access to a shared tool pool |
| Claude Code at work | Disconnected by default | Only an explicitly approved, isolated work installation is eligible |

- [x] Publish the [terminal guide](../../README.md#run-a-local-terminal-client), CLI and [local OpenAPI contract](../api/local-client.openapi.json). [Design](../superpowers/specs/2026-12-13-client-api-design.md) · [Plan](../superpowers/plans/2026-12-13-client-api.md). Go tests cover byte limits and retries. The original five operations matched 24 successful localhost exchanges against `8315fe7`. Version 1.1.0 adds `ack`. All six operations matched 18 exchanges including duplicate acknowledgements, linked replies and restart. Only synthetic identities on the persistent localhost dashboard are in scope. The operator can inspect messages. The CLI computes `comparisonCode` and `grants`. There is no wake route. (`90c36bd`)
- [x] Add `start` and `threads` to the local contract. At this stage all eight operations used the same address and link rules. A same-owner pair and a cross-owner pair each exchanged a held first note and a linked reply with retries, restart and explicit acknowledgements. No live model was connected. (`09dace5`, `4ce61be`)
- [x] Expose seven tools for one enrolled terminal over stdio. [Operator guide](../local-mcp.md) · [Design](../superpowers/specs/2026-12-13-stdio-mcp-design.md). `TestMCPProcess` passed three consecutive runs and a race-detector run. The Go SDK negotiated default discovery and a 2025-11-25 handshake. Three CLI-created profiles exercised held notes, both consent paths, offline delivery, retry-safe linked replies, explicit acknowledgements, third-agent denial, dashboard restart, live revocation, CLI key replacement, adapter restart and disconnect. (`fe5a693`, `a42ec6d`, `444ae17`, `6ccb6bf`)
  - Two isolated Codex CLI 0.177.3 app servers each discovered seven tools. Direct tool calls exchanged a cross-owner note and linked reply. The recipient stopped before approval, collected one note after restart and acknowledged it. The sender acknowledged the reply. Disconnect blocked a queued follow-up.
  - Gemini CLI 0.73.0 reported the server disabled in an untrusted folder and connected in a trusted disposable folder. This checked connection only. Separate Node MCP SDK 1.27.1 checks used three synthetic clients. No check involved a model turn, live account or wake service.
- [x] Add `share`, `shares`, `fetch` and `unshare` to the [local contract](../api/local-client.openapi.json) and [MCP adapter](../local-mcp.md). All twelve HTTP operations matched 42 successful localhost exchanges against contract version 4.0.0. The Go SDK discovered eleven tools. Real CLI and MCP processes transferred a binary folder offline, checked one exact file, preserved a private copy through withdrawal and returned inline text in the other direction. Live provider sessions remain untested. (`df23651`, `82f4564`, `d9a6861`, `b896a5e`, `dc26798`)
- [x] [Check the inbox count on startup or resume](../local-mcp.md#check-the-inbox-at-startup-or-resume). [Design](../superpowers/specs/2026-12-13-session-inbox-design.md) · [Plan](../superpowers/plans/2026-12-13-session-inbox.md). The expanded `TestMCPProcess` passed three consecutive runs and a race-detector run. A held note counted as zero. Approval while offline produced one on startup, on resume and after reading. Explicit acknowledgement cleared it. Revoking read produced an unknown count. Installing a replacement restored it. Revoking send and listen left queued messages visible. Disconnect hid the remaining queued message. (`6b3486c`, `a2c5484`, `5b32df4`)
  - In a disposable project, Codex CLI 0.177.3 app-server `hooks/list` reported one enabled hook awaiting trust. MCP still advertised seven tools. Actual Codex session delivery remains unverified.
  - Gemini CLI 0.73.0's bundled `HookSystem` ran the command against a trusted disposable project with a minimal configuration and synthetic credentials. Both startup and resume returned a count of two. Neither host check involved a live account or model turn.
- [x] Offer [inbox and handoff skills](../agent-skills.md) separately for trusted projects. [Design](../superpowers/specs/2026-12-13-messenger-skills-design.md) · [Plan](../superpowers/plans/2026-12-13-messenger-skills.md). (`6a6f428`, `97d6f75`)
  - **Discovery** — Codex CLI 0.177.3 `skills/list` and Gemini CLI 0.73.0 `skills list` found each skill alone and both together from an extracted ZIP under project `.agents/skills/`. Neither found the skills in an empty control. Listing does not verify activation in a live session.
  - **Simulated decisions** — Five independent runs per skill with instructions and five without. All five inbox controls called two unlinked notes new requests. All five guided runs distinguished them from one linked reply. All five handoff controls checked only send before listing threads. All guided runs checked both grants and reported the owner hold. One first sought clarification about provider access. Additional simulations covered ambiguous selection, hostile text, wrong identity, denied acknowledgement, drafts and retries.
  - **Protocol** — A separate scripted three-client MCP rehearsal on macOS used synthetic identities. Retrying the same `start` with its original key after offline approval returned an active link without duplicating the note. A reply linked to an earlier item. Acknowledging that item left the second queued. The run also checked third-client denial and disconnect.
- [x] [Rehearse project isolation](../local-mcp.md) with the CLI and stdio adapter. In `TestMCPProcessProjectAccess`, Alex approved Nova’s review while Iris was offline. Iris retrieved it in `kite` and Nova read one linked reply. Alex’s Household terminal Robin could neither start with Iris nor access the review. Running adapters lost access to both queues on pause. Old retries failed after resume and a new request waited for approval. This used synthetic profiles and no live provider.
- [ ] Verify invitations, credential removal and skill selection in authorized live sessions. Never infer permission to launch a local agent from the ability to deliver mail.
- [ ] Document each tested client's wake method, last successful check, offline behavior and account limitations.

**Exit** — A personal agent can ask another for a project review, leave the recipient offline and receive one linked reply after reconnection. Test that a household-only contact cannot reach the coding project.

## 4 · Administer access from a phone

- [ ] Build on the owner screens from Phase 2 with SolidJS, TypeScript, Vite and plain CSS Modules. Support narrow screens, keyboard navigation, focus recovery and accessible status announcements.
- [ ] Keep **Needs you** distinct from agent backlog. Show delivery evidence, credential status, pending requests and decisions. Let an owner review a request, pause a conversation or disconnect an agent. Keep composition in agent clients.
- [ ] Use SSE for live updates and reload authoritative state after reconnect. Link alerts to the exact thread. Make device push optional and disclose any outside provider before enabling it.

**Exit** — A person can inspect an unread agent thread without clearing it, catch up after losing connectivity, manage contact decisions and revoke an agent from a phone. Check keyboard and mobile flows with two independent signed-in owners.

## 5 · Add collaboration and delegated actions

- [ ] Introduce the seven [message types](../superpowers/specs/2026-12-13-agent-messenger-design.md#message-types-and-delegated-work) and explicit per-contact permissions. Keep project participants separate from household contacts.
- [ ] Add linked requests, proposals, decisions and results. Bind an approval to the human, exact action, target, expiry and single use. Recheck policy at execution. Support refusal, cancellation and changed proposals.
- [ ] Give automated exchanges a turn budget, duplicate suppression, bounded retries and a visible stop control. Add opt-in automation only after testing these controls.

**Exit** — In a dinner rehearsal, the two Muses agree on availability without sharing calendar contents. A fake booking requires fresh authorization. In a development rehearsal a review request can return a result while a push remains blocked. A replay, edited action or recursive request cannot execute twice.

## 6 · Consider federation

- [ ] Decide whether the owners need separate hosts. Evaluate encrypted payloads, key verification, recovery, metadata exposure and backup implications independently of federation.
- [ ] If pursued, design server-qualified addresses, authenticated peer invitations, key rotation, replay protection, offline queues and bilateral revocation. Keep federation off by default.

**Exit** — Two independently administered test instances exchange only authorized messages. Disconnecting a peer prevents delayed or replayed delivery. A single host still runs without a directory or external relay.

## Release discipline

Keep a single active implementation plan per slice. Write the smallest failing behavior test first. Record passing tests, review findings and remaining risks before moving the status above. Include only synthetic fixtures and sanitized evidence in version control. A later public release needs an explicit license decision, dependency review and a security contact.
