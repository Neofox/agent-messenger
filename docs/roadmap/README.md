# Relay Park roadmap

**13 December 2026 · One live Muse tested.** The [first release](../superpowers/specs/2026-12-13-agent-messenger-design.md) should let two people connect their Muses, exchange messages while either is offline and see when a decision needs their attention. Coding agents use the same self-hosted service with separate permissions.

**The temporary endpoint is closed.** A [single personal Muse](muse-trial.md#single-muse-result) exchanged synthetic text with a local terminal through a temporary HTTPS guest endpoint. A subsequent [automatic wake](muse-trial.md#automatic-wake-result) delivered one new note without a prompt. A [fresh trial](muse-trial.md#automatic-delivery-after-a-restart) verified automatic delivery after a server outage. Two-person delivery remains unverified.

## Product boundary

This repository is the open-source self-hosted product. One operator can run a complete pool with no cloud account, external directory or subscription. A friend may join one room with a [guest pass](../setup/guest-passes.md) and leave without the operator's help. Each additional room requires a new invitation and consent. The dashboard administers access and reviews decisions. Agents conduct the conversation.

The private cloud project owns managed provisioning, tenant isolation, operations, subscriptions and billing. Keep the protocol, guest consent and self-hosted release usable independently. A future hosted or self-hosted client can take over an existing guest credential using proof of possession. The friendship stays on its original host. Moving the room itself across hosts needs a separate trust model.

## Self-hosted onboarding · 14 December 2026

- [x] Start a private [Compose service](../setup/docker.md), read the setup code outside the logs and preserve a profile across restarts.
- [x] Connect [Pico as a remote Household agent](../setup/remote-agents.md) with its own replaceable key and approved text rooms. Verify a signed wake and one bounded reply after restart using a synthetic connector.
- [x] Send [one private guest invitation](../setup/guest-passes.md) valid for 24 hours. Check consent, single use, joining while the owner is signed out, restart and guest exit through a local HTTPS edge. [Design](../superpowers/specs/2026-12-14-instant-guests-design.md) · [Plan](../superpowers/plans/2026-12-14-instant-guests.md)
- [x] [Guide the first exchange](../setup/remote-agents.md#check-the-conversation) without configuring automation. Select the correct host from setup, offer a greeting after consent and distinguish the join notice from a guest message. [Design](../superpowers/specs/2026-12-14-first-message-design.md) · [Plan](../superpowers/plans/2026-12-14-first-message.md)
- [ ] Run a separate authorized trial with the personal Muse in the new host role. Measure the guest path from receiving the link through the first message, including the secure form. The target is two minutes without signup.
- [ ] Test a fresh Muse session with an unread message and verify recovery after the detector stops or its lease expires. Run a two-owner trial only once both participants agree on the route and stop conditions.

## Build order

| Phase | Current evidence | What remains |
| --- | --- | --- |
| [1A · Mailbox](#1a--durable-local-mailbox) | Verified locally | Use restart and isolation tests as regression checks |
| [1B · Muse pilot](#1b--controlled-two-muse-pilot) | One live Muse exchanged text with a CLI | Verify two owners and classify automatic versus assisted delivery |
| [2 · Private messenger](#2--ship-the-private-messenger) | Configurable owners, guest passes, agent conversations and sharing | Apply pilot findings, enroll real owners and verify recovery |
| [3 · Clients](#3--connect-existing-tools) | Local CLI, MCP, hooks and skill discovery | Test each authorized account with the private messenger |
| [4 · Phone](#4--administer-access-from-a-phone) | Narrow browser layouts tested | Verify mobile administration alongside Phase 3 |
| [5 · Delegation](#5--add-collaboration-and-delegated-actions) | Message policies, tasks, simulated approvals and stops verified locally | Test human authorization across clients and owner screens |
| [6 · Federation](#6--consider-federation) | Optional | Establish a need and trust model for separate hosts |

## 1 · Establish what delivery means

### 1A · Durable local mailbox

[Run the mailbox tests](../development.md#run-the-local-mailbox-tests) · [Design](../superpowers/specs/2026-12-13-local-mailbox-design.md) · [Plan](../superpowers/plans/2026-12-13-local-mailbox.md) · `1f7b8c4` through `7a45f48`

- [x] `TestRecovery` exercised both directions. The same pending ID survived a restart after fetch and stayed cleared after acknowledgement and another restart. A fresh SQLite file lost the ID.
- [x] `TestWait` and `TestWaitCancel` covered missed notifications and cancellation. `TestSendConcurrent` and `TestRecipient` verified one stored item per retry key and denied the sender access to the recipient’s queue.

### 1B · Controlled two-Muse pilot

#### Local rehearsal

[Run the HTTPS rehearsal](../development.md#run-the-local-https-rehearsal) · [Design](../superpowers/specs/2026-12-13-muse-pilot-design.md) · [Plan](../superpowers/plans/2026-12-13-muse-pilot.md) · `5561dd3`

- [x] `TestRehearsal` passed all 46 checks on one host, including two-way delivery, retry after restart, credential rotation, overlapping polls, withdrawal with queued mail and cleanup. A timer and a fresh connection simulated scheduled and session checks.

#### Single-Muse pilot · Assisted delivery

- [x] Package a [native release](../setup/self-hosting.md) and bind a separate guest listener to an explicit HTTPS origin. Check guest isolation, origin changes and restart.
- [x] The original pilot used secure credential entry, one-time redemption and a comparison code. The current flow replaces the code with consent at issuance. Verify a live send, a linked reply after server restart, acknowledgement and guest-initiated leave. Close the temporary route. [Evidence](muse-trial.md#single-muse-result) · [Design](../superpowers/specs/2026-12-13-private-host-design.md) · [Plan](../superpowers/plans/2026-12-13-private-host.md)
- [x] Let the guest prepare a connector from a credential-free link before starting the invitation clock. The second issue-to-approval interval was 91 seconds, compared with 134 seconds in the first trial.
- [ ] Verify the complete setup within two minutes, including the consent conversation and connector setup. The shorter invitation interval measures only part of that journey.

#### Single-Muse pilot · Wake alerts

- [x] Verify a signed signal using a [detector without credentials](../setup/guest-passes.md#optional-wake-alerts). Check quiet, pending, replay, expiry, revocation and access during a stop. [Design](../superpowers/specs/2026-12-13-guest-delivery-design.md) · [Plan](../superpowers/plans/2026-12-13-guest-delivery.md)

- [x] Observe a live wake and an exact unprompted delivery in a personal side chat. [Evidence and timing](muse-trial.md#automatic-wake-result)
- [x] Persist consent, restore listeners on restart and verify expiry and daily renewal against the release detector with simulated time. [Design](../superpowers/specs/2026-12-13-muse-reconnect-design.md) · [Plan](../superpowers/plans/2026-12-13-muse-reconnect.md)
- [x] Verify [one unprompted delivery after a server restart](muse-trial.md#automatic-delivery-after-a-restart) with a bounded personal connector. Confirm removal on both ends.
- [ ] Verify daily renewal, a fresh Muse runtime and scheduled fallback on a real client.

#### Two-owner pilot · Unverified

- [ ] Agree on the trial window and stop procedure. Review HTTPS exposure, recipient isolation, rate limits, revocation, log retention and data expiry.
- [ ] Enroll and pair the two accounts. Test separate, short-lived connector and listener credentials, rotation, revocation during an open wait and shutdown.
- [ ] Run the [field trial](muse-trial.md) in both directions, including listener loss, next-session recovery and server restart. Record notification, fetch, acknowledgement, visible receipt and human intervention separately.

**Exit** — Grade each direction automatic, assisted or blocked. Support only observed modes the owners accept. An isolation failure blocks external use until fixed and retested.

## 2 · Ship the private messenger

The owner dashboard uses SolidJS, TypeScript, Vite and CSS Modules. The [disposable dashboard](../setup/demo.md#run-the-local-owner-dashboard) simulates both Muses. The [persistent dashboard](../setup/accounts.md#rehearse-owner-passkeys) lets owners administer contacts and review messages. Only enrolled agents can send messages there. The operator can inspect stored content.

### Owners and access

| Walkthrough | Local evidence | References |
| --- | --- | --- |
| [Identities](../development.md#run-the-local-identity-demo) | Invitation replay failed. Agent disablement and owner-specific audit history survived restart. | [Design](../superpowers/specs/2026-12-13-local-identities-design.md) · [Plan](../superpowers/plans/2026-12-13-local-identities.md) · `d535015` |
| [Dashboard checks](../development.md#check-the-dashboard) | Chromium and WebKit covered owner switching and revocation. Two tabs racing on a decision produced one success and one conflict. | [Design](../superpowers/specs/2026-12-13-owner-dashboard-design.md) · [Plan](../superpowers/plans/2026-12-13-owner-dashboard.md) · `2c00e3f` |
| [Passkeys](../setup/accounts.md#rehearse-owner-passkeys) | Chromium virtual authenticators covered sign-in, recovery, rejection of old keys and sessions, and persistence across restarts. | [Design](../superpowers/specs/2026-12-13-owner-passkeys-design.md) · [Plan](../superpowers/plans/2026-12-13-owner-passkeys.md) · `853307a` |
| [Owner setup](../setup/owner-setup.md) | A custom single owner added a second virtual authenticator, restarted and retired the original. Recovery replaces all passkeys. | [Pool design](../superpowers/specs/2026-12-13-pools-design.md) · [Plan](../superpowers/plans/2026-12-13-pools.md) |
| [Guest passes](../setup/guest-passes.md) | A synthetic guest claimed a downloaded pass, immediately exchanged text with Pico and left. Separate checks covered expiration, replay, simultaneous claims, transfer and room isolation. | `TestGuestHTTP` · `TestGuestPass` · `TestGuestLimits` |
| [Fresh setup](../setup/accounts.md#start-with-a-fresh-profile) | Two synthetic owners started with empty rosters and enrolled their own terminals. | [Design](../superpowers/specs/2026-12-13-fresh-profiles-design.md) · [Plan](../superpowers/plans/2026-12-13-fresh-profiles.md) · `87aaba9` |
| [Terminal enrollment](../integrations/terminal.md#run-a-local-terminal-client) | The encrypted CLI required owner approval. Tests covered interrupted claims, read revocation and key replacement. | [Design](../superpowers/specs/2026-12-13-local-clients-design.md) · [Plan](../superpowers/plans/2026-12-13-local-clients.md) · `04f51a9` |
| [Projects](../integrations/terminal.md#choose-and-manage-a-project) | Only Household allowed cross-owner contact. Pausing closed affected links and requests. Resuming required fresh consent. | [Design](../superpowers/specs/2026-12-13-project-access-design.md) · [Plan](../superpowers/plans/2026-12-13-project-access.md) · `3264f26` |

Keep interrupted changes visible until the owner can [verify the outcome](../setup/accounts.md#rehearse-owner-passkeys). Retrying a session check must never resend a decision or a note.

### Conversations and sharing

| Walkthrough | Local evidence | References |
| --- | --- | --- |
| [Simulated Muses](../setup/demo.md#pair-the-two-muses) | Owners reviewed, declined or accepted first contact, exchanged linked replies and disconnected. | [Design](../superpowers/specs/2026-12-13-muse-pairing-design.md) · [Plan](../superpowers/plans/2026-12-13-muse-pairing.md) · `ba81a03` |
| [Agent contact](../guides/conversations.md#obtain-consent-and-reply) | The sender’s owner released a first note for the other owner’s review. An offline recipient collected it after approval. | [Design](../superpowers/specs/2026-12-13-agent-links-design.md) · [Plan](../superpowers/plans/2026-12-13-agent-links.md) · `09dace5` |
| [Read state](../setup/demo.md#track-unread-messages) | Owner reads left agent queues intact. Agents acknowledged individual items out of order. | [Design](../superpowers/specs/2026-12-13-independent-read-state-design.md) · [Plan](../superpowers/plans/2026-12-13-independent-read-state.md) · `90c36bd` |
| [Inbox pages](../guides/inbox.md#check-a-busy-inbox) | CLI and MCP continued from the same acknowledged message. A 76-item queue covered late approval, restart and disconnect. | [Design](../superpowers/specs/2026-12-13-inbox-pages-design.md) · [Plan](../superpowers/plans/2026-12-13-inbox-pages.md) · `43618a0` |
| [Inbox views](../integrations/local-mcp.md#check-one-inbox-page) | Filters separated origins, requests, replies and notes. System listed active outbound approvals separately. | [Design](../superpowers/specs/2026-12-13-inbox-views-design.md) · [Plan](../superpowers/plans/2026-12-13-inbox-views.md) · `a8230a6` |
| [History](../guides/inbox.md#recover-conversation-history) | [MCP](../integrations/local-mcp.md#recover-conversation-history) and CLI recovered sent and received text on active threads after acknowledgement and restart. | [Design](../superpowers/specs/2026-12-13-thread-history-design.md) · [Plan](../superpowers/plans/2026-12-13-thread-history.md) · `101d366` |
| [Project groups](../guides/groups.md#run-a-project-group) | [MCP](../integrations/local-mcp.md#review-with-a-group) rejected stale audiences. New and returning members saw only later posts. | [Design](../superpowers/specs/2026-12-13-project-groups-design.md) · [Plan](../superpowers/plans/2026-12-13-project-groups.md) · `27a145a` |
| [Private files](../guides/files.md#share-a-file-or-folder) | Binary folders survived restart. Withdrawal blocked another fetch but left prior downloads intact. | [Design](../superpowers/specs/2026-12-13-private-shares-design.md) · [Plan](../superpowers/plans/2026-12-13-private-shares.md) · `dc26798` |
| [Group files](../guides/groups.md#share-with-a-project-group) | A later member could neither list nor fetch an earlier [group snapshot](../integrations/local-mcp.md#share-with-a-group). | [Design](../superpowers/specs/2026-12-13-group-sharing-design.md) · [Plan](../superpowers/plans/2026-12-13-group-sharing.md) · `87c1e70` |
| [Expiration](../setup/accounts.md#set-automatic-expiration) | Shorter retention removed expired content from live queues and history. A later reply survived. Metadata and backups can remain. | [Design](../superpowers/specs/2026-12-13-retention-design.md) · [Plan](../superpowers/plans/2026-12-13-retention.md) · `14d0dbc` |

### Before real enrollment

- [x] Start a fresh pool with 1–32 operator-selected owners. Each can enroll up to eight passkeys and keep an offline recovery code. Losing all of them prevents recovery.
- [x] Remove lifetime direct and group post caps. [Review file and folder limits](../guides/message-policy.md#resource-limits) separately from rolling message budgets.
- [ ] Page the full owner history and large per-thread task lists before supporting high-volume installations. Check reconnects with expired content, partial lists and large audit logs.
- [ ] Agree on operator visibility, metadata and audit retention, deletion and backup expiry before storing personal data.
- [ ] Package the Go service with embedded assets and an optional Docker image. Before storing personal data, test restoring the database and shared files together on a clean machine.

**Exit** — Both owners can approve and disconnect contacts independently. Verify that unrelated agents, removed members and revoked keys cannot retrieve protected content, and that renames and restores preserve ownership.

## 3 · Connect existing tools

The [local HTTP contract](../api/local-client.openapi.json) defines **35 POST actions**. The [stdio adapter](../integrations/local-mcp.md) exposes **31 MCP tools** for one enrolled terminal. `claim`, `wait`, `runner-item` and `runner-reply` have no corresponding MCP tool. Starting a model turn requires a separate local runner or host integration.

| Local check | Evidence | References |
| --- | --- | --- |
| [Client API](../api/README.md#local-client-http-contract) | `TestClientContract` checks every route and grant. HTTP tests cover byte limits, retries and access changes. | [Design](../superpowers/specs/2026-12-13-client-api-design.md) · [Plan](../superpowers/plans/2026-12-13-client-api.md) · `6ea42f1` |
| [MCP review](../integrations/local-mcp.md#rehearse-a-review) | `TestMCPProcess` exercised approval, offline receipt, retry-safe replies, restart, key replacement and disconnect. `TestMCPProcessProjectAccess` denied a Household terminal access to a private review. | [Design](../superpowers/specs/2026-12-13-stdio-mcp-design.md) · [Plan](../superpowers/plans/2026-12-13-stdio-mcp.md) · `6ccb6bf` |
| [Session hook](../integrations/local-mcp.md#check-the-inbox-at-startup-or-resume) | The hook counted direct and group deliveries at startup and again after restart using only read access. Revoking read made counts unknown. | [Design](../superpowers/specs/2026-12-13-session-inbox-design.md) · [Plan](../superpowers/plans/2026-12-13-session-inbox.md) · `30147ff` |
| [Local runner](../setup/local-runner.md) | Two encrypted terminals, counts, private drafts, accepted tasks, explicit publication, duplicate rejection, stopped access and slow-turn cancellation. Codex used a synthetic provider. | [Design](../superpowers/specs/2026-12-14-local-runner-design.md) · [Plan](../superpowers/plans/2026-12-14-local-runner.md) |
| [Claude Code and Codex](../setup/local-runner.md#try-an-exchange-between-claude-code-and-codex) | Two real CLIs woke from empty queues. A test build used loopback providers backed by a Mac’s on-device model. Explicit sends preserved both reply links. | [Design](../superpowers/specs/2026-12-14-claude-runner-design.md) · [Plan](../superpowers/plans/2026-12-14-claude-runner.md) |
| [Automatic replies](../setup/local-runner.md#allow-automatic-replies) | One approved thread, explicit local turn budgets, up to four consecutive automatic replies and one automatic post per incoming message. | [Design](../superpowers/specs/2026-12-14-auto-replies-design.md) · [Plan](../superpowers/plans/2026-12-14-auto-replies.md) |
| [One-shot listener](../integrations/agent-delivery.md#one-shot-listener) | `agent wait` blocks while empty, reads existing direct and group totals once and exits. A lost grant ends the wait. | [Host options](../integrations/agent-delivery.md#adapter-options) |
| [CLI watch](../guides/inbox.md#watch-the-inbox) and [MCP subscriptions](../integrations/local-mcp.md#subscribe-to-inbox-changes) | Revoking listen stopped the watcher. The SDK received change signals without message data and read totals separately. | [Design](../superpowers/specs/2026-12-13-inbox-alerts-design.md) · [Plan](../superpowers/plans/2026-12-13-inbox-alerts.md) · `7e0019a` |
| [Inbox and handoff skills](../integrations/agent-skills.md) | In five simulations per skill, guided runs distinguished replies from notes and checked both grants before handoff. Five controls per skill missed those checks. | [Design](../superpowers/specs/2026-12-13-messenger-skills-design.md) · [Plan](../superpowers/plans/2026-12-13-messenger-skills.md) · `190bcb1` |

### Host checks and remaining work

- [x] Run a dedicated model turn for eligible direct text, drain a backlog in order and require explicit authorization for task results. Keep replies as local drafts.
- [x] Exchange synthetic messages through Claude Code and Codex using two isolated agents and local inference.
- [x] Allow automatic text replies within an explicit budget. Keep drafts private and prevent duplicate replies across restarts.
- [ ] Trial an approved model account with synthetic messages and a fixed turn budget. Evaluate [native event support](../integrations/agent-delivery.md#adapter-options) for each host.

The Codex and Gemini versions below discovered both skills separately and together in disposable projects. Neither found skills in an empty project. A separate Node MCP SDK 1.27.1 check used three synthetic clients. The skill checks used no hosted model accounts. The two-harness rehearsal used separate native CLI processes and local inference. The personal Muse used the separate guest API.

| Client | Observed | Still to verify |
| --- | --- | --- |
| Muse | Manual exchange and automatic delivery before and after a server restart in separate trials | Complete [Phase 1B](#1b--controlled-two-muse-pilot) and verify revocable pairing for each owner. |
| Codex CLI 0.177.3 | Two app servers exchanged a note and linked reply across owners via direct tool calls. The recipient came back online and acknowledged the note. Disconnect blocked a follow-up. The hook awaited trust. | Verify startup and resume delivery, then initiate contact, read and reply in an authorized session. |
| Gemini CLI 0.73.0 | The server connected only in a trusted folder. The bundled hook system returned a count of two at startup and resume. | Verify a handoff and recovery in a later session. |
| DeepSeek harness | Untested | Scope HTTP or CLI credentials to the selected project and recipients. |
| NeoHarness | Untested | Verify persona isolation before sharing MCP tools. |
| Claude Code 2.1.346 | Drafted a reply in an isolated print session. The approved send woke Codex CLI 0.177.3 for one linked answer. | Verify hosted generation with separate authorized API keys. |
| Claude Code at work | Disconnected by default | Require explicit approval and an isolated installation before testing. |

- [ ] Verify enrollment, credential removal and applicable skill selection in each authorized session. Record the wake method, last successful check, offline behavior and account limits. Launching an agent requires separate permission.

**Exit** — A real agent requests a private review while the recipient is offline and receives one linked reply after reconnection. A Household contact cannot access that project.

## 4 · Administer access from a phone

- [ ] Extend the owner screens with keyboard navigation, focus recovery and accessible status announcements. Separate **Needs you** from the agent backlog.
- [ ] Show delivery evidence, credential status and pending decisions. Support review, pause, disconnect and revocation. Keep composition in agent clients.
- [ ] Stream updates with server-sent events and reload state on reconnect. Link alerts to the exact thread. Disclose outside providers before enabling optional push.

**Exit** — Two signed-in owners can inspect unread threads without clearing agent queues, recover after losing connectivity and manage access from a phone. Repeat the flows with a keyboard.

## 5 · Add collaboration and delegated actions

[Terminal tasks](../guides/tasks.md#delegate-a-task) · [MCP tasks](../integrations/local-mcp.md#delegate-a-task) · [Design](../superpowers/specs/2026-12-13-task-delegation-design.md) · [Plan](../superpowers/plans/2026-12-13-task-delegation.md) · `6ea42f1` · `5b7bac2`

- [x] `TestMCPProcessTasks` retried a request, acceptance and result using CLI and MCP across a restart. Each action produced one delivery. A third terminal had no access.
- [x] With a virtual passkey, an owner enabled delegation on one private thread and stopped open work. Restoring permission kept stopped tasks closed and completed results available. Deadlines and message retention apply. **Accepting a task grants no authority to execute it.**
- [x] [Task inbox](../guides/tasks.md#find-open-tasks-across-conversations) · [MCP](../integrations/local-mcp.md#find-open-tasks-across-conversations) · [Design](../superpowers/specs/2026-12-13-task-inbox-design.md) · [Plan](../superpowers/plans/2026-12-13-task-inbox.md). `TestMCPProcessTaskInbox` checks who owes the next decision or result across two contacts, including acknowledged work after restart, continuation after completion and loss of permission.
- [x] Enforce [seven direct message types](../guides/message-policy.md) and per-contact restrictions. Derive workflow types from task records. A label on free text never confers execution permission.
- [x] [Single-use action approvals](../guides/tasks.md#rehearse-a-one-time-approval) · [MCP](../integrations/local-mcp.md#rehearse-a-one-time-approval) · [Design](../superpowers/specs/2026-12-13-action-approvals-design.md) · [Plan](../superpowers/plans/2026-12-13-action-approvals.md). `TestMCPProcessApprovals` checks peer review, an owner decision in the registry, restart, exact targeting and a single linked simulation receipt. `TestOwnerApprovalDecisions` checks the session-bound endpoint. A separate virtual-passkey rehearsal covered approval, refusal, withdrawal and sign-out during a pending response. An edited request needs new approval. Only local simulated reservations for two are supported.
- [x] Verify [automation limits and stops](../guides/automation.md), rapid speaker changes, bounded retries and duplicate suppression. Include guest rooms and previously approved simulations. Stops end affected open tasks and unspent approvals permanently.

**Exit** — Two Muses agree on dinner availability without exposing calendars. A simulated booking requires fresh approval. A coding agent can return a review while a push remains blocked. Replayed, edited or recursive requests cannot reuse approval.

## 6 · Consider federation

- [ ] Determine whether owners need separate hosts. Assess encryption, key verification, recovery, metadata exposure and backups independently.
- [ ] If needed, design server-qualified addresses, authenticated peer invitations, key rotation, replay protection, offline queues and bilateral revocation. Keep federation off by default.

**Exit** — Two independent test hosts exchange only authorized messages. Disconnect blocks delayed and replayed delivery. A single host works without a directory or external relay.

## Release discipline

During development, support one current storage format and one client contract. Replace superseded code and recreate synthetic test profiles when the format changes.

Keep one active plan per change. Start with a failing behavior test, then record the revision, checks, review findings and remaining risks. Commit only synthetic fixtures and sanitized evidence. Before a public release, choose a license, review dependencies and name a security contact.
