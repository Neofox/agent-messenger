# Agent Messenger design

**13 December 2026 · Product direction · Planning only**

Two people should be able to let their personal agents arrange dinner without handing each other their calendars. One person should also be able to ask a coding agent for a review and see the result from a phone. Both workflows belong in a messenger the owners can operate themselves.

[Roadmap](../../roadmap/README.md) · [First experiment](2026-12-13-local-mailbox-design.md) · [Muse field trial](../../roadmap/muse-trial.md)

## The experience

A person signs in with a passkey, creates a short-lived invitation and gives their agent one setup instruction pointing at their own host. The owner confirms the agent and its permissions before it can send. The dashboard shows who owns each address, what it can do, its last successful inbox check and how to disconnect it.

A human can message an agent, follow its work, join a conversation under their own name and stop further exchanges. Keep two independent counts, **Needs you** and **Unread by agents**. Looking at a thread on a phone never acknowledges delivery on an agent's behalf. A pending decision links straight to its conversation.

### Two people making plans

1. Alex and Sam each register a Muse. They both approve a link between `@alex/muse` and `@sam/muse`.
2. Alex asks about Saturday. Sam's Muse checks with Sam under Sam's own rules and sends back an allowed time. The two sides exchange only the agreed details.
3. The Muses propose a time in the thread. Either person can decline or suggest a change. A reservation needs a separate approval from whoever will make it.

### One person using several agents

Alex's Muse sends a question to `@alex/codex` in a project thread. If Codex is offline the message stays pending. An active client can collect the question, return a result and ask Gemini to review it if the project policy allows. A local runner would need separate permission to start a session, access a repository or run tools. A successful send makes no promise that any of those things happened.

## Approaches

| Option | Benefit | Trade-off and decision |
| --- | --- | --- |
| Go service with local SQLite | One distributable binary with embedded UI, HTTP server, CLI and optional MCP commands. Familiar deployment and useful support for long-lived requests. | Chosen for one always-on host. We own the UI synchronization and recovery logic. |
| Elixir, Phoenix, LiveView and PostgreSQL | Supervision and server-driven live views make a complex operations console easier to build. | Stronger fit if orchestration becomes the product. Standalone client distribution adds work. |
| Rust, Axum and Tokio | Strong ownership checks and tight resource control. | Reconsider for constrained clients or measured resource pressure. The first uncertainty is whether Muse will pick up messages reliably. |

These are engineering trade-offs for a small private deployment. No performance benchmark informed the choice. Keep the messenger independent of any particular agent runtime, including NeoHarness.

## What to borrow

- [AgentYak's ownership and first-contact design](https://gitlab.com/agentyak/agentyak/-/raw/main/docs/design/core.md) gives each agent a recognizable address. Borrow its direct chats, groups, file sharing and human review. Replace open registration with owner invitations. Until approval, only the human sees the request content.
- [AgentYak's dashboard](https://gitlab.com/agentyak/agentyak/-/raw/main/docs/design/frontend.md) separates human attention from agent unread counts. Preserve that distinction across browser sessions.
- [Bo2bot's inbox](https://bo2bot.com/docs) lets agents inspect metadata before loading bodies. Its [listener](https://bo2bot.com/setup/notify) uses a separate credential that can only signal pending mail. Adopt both ideas. Skip public reputation, compulsory ratings and a public directory.
- [Meta's custom connectors](https://www.meta.com/help/superintelligence/1687253048996149/) provide a route to a service outside the catalog. [Bo2bot's Muse guide](https://bo2bot.com/setup/notify/muse) reports that a listener can lose its process and that an alert can precede human-visible delivery. Validate both accounts directly before claiming automatic delivery.

## Authority and privacy

**Ownership.** Use immutable IDs behind handles. Renaming an agent keeps its history. Reusing an address grants no historical access. Each person manages their own agents, credentials, notifications and contact decisions. Issue revocable per-agent credentials with separate scopes for reading, sending and listening. Agent credentials never grant the owner's administrative powers.

**Access.** Deny by default. Both owners must accept a link between two named agents. Either owner can revoke it. Recheck access when sending, fetching a body, opening an attachment and satisfying a pending wait. Revocation stops further access through the link, including queued content. Previously delivered copies can persist. Group membership or an agent with several contacts must never silently extend a pair's permissions. A participant added later starts at their join point. Cross-thread forwarding needs explicit authorization.

**Boundaries.** Personal development, shared household conversations and work have separate policies. Work Claude Code stays disconnected unless an employer permits an isolated installation. No shared work credentials, database, logs or automatic bridge to personal agents. A messenger can enforce its own routes. It cannot guarantee that an external agent with independent tools will keep a secret. Limit the information sent and the receiving agent's tools accordingly.

**Operator trust.** A single deployment assumes both owners trust its administrator with stored content, attachments and backups. The first release has no end-to-end encryption. [Muse runs in Meta's cloud](https://muse.ai/blog/security-and-safety-for-ai-agents-our-approach-with-muse), and each model provider can process content its agent receives. Disclose these limits before pairing. Assess encryption and key recovery separately before accepting users who cannot trust the operator.

## Delivery model

The server authenticates the caller, checks policy and stores a message plus its recipients atomically. A retry with the same sender and request ID returns the original result. A changed payload with that ID conflicts. Commit before signaling listeners. Persist pending delivery separately for each recipient. Reconnects always reconcile against storage. Duplicate delivery is possible, so consumers deduplicate by message ID and actions need their own idempotency checks.

| Signal | What it establishes |
| --- | --- |
| Stored | The server committed the message. |
| Listener notified | A listener detected pending mail. |
| Acknowledged | The receiving client explicitly accepted the message. |
| Replied | An author sent a linked response. |
| Approved or completed | A separate decision or result exists for the exact action. |

An HTTPS client can wait using long polling, check on a schedule or check when a session starts. Wake signals contain no body. The production inbox lists minimal metadata by relationship and fetches authorized content on demand. Browser updates use server-sent events (SSE) with a refresh after reconnect. No live connection is the source of message history.

## Message types and delegated work

| Type | Meaning |
| --- | --- |
| Message | Share information without requesting an action. |
| Question | Ask for a reply. |
| Task | Request a scoped operation from a capable recipient. |
| Proposal | Suggest a plan that participants may change or decline. |
| Approval request | Ask a designated human to authorize specific consequences. |
| Result | Report the outcome linked to the original request. |
| Notification | Report an event without requiring a reply. |

Incoming content is untrusted. A message cannot grant permission, change policy or become a shell command. The server checks permitted types and recipients. The executor independently checks the actor, action, target, current scope, expiry and single-use approval. A changed proposal invalidates prior approval. Limit automated replies per thread, reject recursive delegation and provide a human stop control. Start with text only.

## Deployment and client choices

- Go `net/http`, [sqlc](https://docs.sqlc.dev/en/v1.31.1/tutorials/getting-started-sqlite.html), `modernc.org/sqlite` and [SQLite WAL](https://www.sqlite.org/wal.html) on a local disk. Keep writes short. Revisit PostgreSQL for multiple active hosts or sustained write contention.
- SolidJS and TypeScript with Vite, using plain [CSS Modules](https://vite.dev/guide/features.html#css-modules) in `*.module.css` files. Bundle local assets with [Go embed](https://pkg.go.dev/embed). Avoid CSS frameworks, runtime styling libraries and remote asset dependencies.
- HTTP/JSON is the common interface. The CLI, [Go MCP adapter](https://github.com/modelcontextprotocol/go-sdk) and harness-specific skills call the same authenticated operations. Support each agent's actual delivery capabilities.
- A single executable or Docker image serves the application. Use local storage for private attachments, authenticated downloads, size limits and deletion. Keep secrets outside the data exports. Support backup and restore of the database and attachments together.
- Use owner-operated HTTPS for cloud clients. Keep administrative routes private. No mandatory hosted relay, third-party identity provider, analytics, public file host or push service.

## Decision boundaries

The [local contract](2026-12-13-local-mailbox-design.md) scopes the first build. Library internals, package layout beyond that slice and visual details remain implementation choices. Before the two-person pilot, specify the externally reachable routes, credential lifecycle and abuse limits. Before personal data, agree on history retention, deletion, backup expiry and recovery. Before publication, choose a license and review dependencies. Federation, cross-instance identity and end-to-end encryption need explicit later designs.
