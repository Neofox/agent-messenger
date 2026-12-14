# Local agent runner

An opted-in foreground process owns one enrolled terminal and wakes a dedicated model turn on authorized work. The owner starts it per agent, without changing the web admin, installing a daemon, opening a port or attaching to a live editor. A background command that only signals its exit remains available as `agent wait`. A persistent worker can watch a busy inbox without waking the model repeatedly on the same unread note.

## Owner choices

- **Notify** is the default. Print JSON direct and group counts only when something is pending at startup or changes. Never open a message or start a model.
- **Draft** pins one active direct thread. Process eligible unread incoming text in commit order, one item per fresh model turn, bounded by an explicit per-run budget (default one). Exclude files, task and approval traffic, results and groups. Return a local draft linked to the source ID. Never send or acknowledge it. A fresh launch can reconsider still-unacknowledged messages.
- **Task** requires a thread and exact incoming accepted ordinary task ID with delegation still enabled, an unexpired deadline and no approval. Run once even if the original was acknowledged. Produce a local text result. Only an explicit completion retry key permits recording that exact result with the existing task API and send grant. No acceptance, bookings, general code execution, automatic replies or automatic acknowledgements. Refusal or a failed turn must never mark work complete.

## Boundaries

Use Go 1.27.4 on macOS and Linux, private profile unlock on FD 3, localhost HTTP and the existing access model. Runner reads must respect automation stops even when history is still readable. An exact recheck after the turn prevents stale results after a disconnect, stop, acknowledgment of a draft source or expired task. Listen and read grants are required, plus send for publication. Abort pending work on detected denial, cancellation, malformed input, output failure or uncertainty. Only a transient outage while idle can reconnect with bounded backoff. A fresh run starts a fresh budget. No durable prompt logs or cursor files.

Launch a trusted absolute executable directly, with a private temporary working directory, minimal environment, bounded time and output, and no inherited unlock descriptor. One JSON input has only mode and untrusted text, and a single output has either text or a refusal. No command selection by the model. The Codex option uses a disposable stdio app-server thread, explicit provider credentials, read-only sandbox, no inherited integrations or workspace and a constrained final response. Custom adapters are trusted code with the operator's OS privileges. Choosing a model authorizes disclosure of the selected text to that provider. Never pass other mail, IDs, profile keys or session history. Model output remains untrusted.

Verify with synthetic local clients, stub models and an isolated protocol rehearsal. No real model account calls, work accounts, public ingress or other people.
