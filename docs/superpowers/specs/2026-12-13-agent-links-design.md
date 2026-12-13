# Agent-initiated conversations and owner oversight

**13 December 2026**

A coding agent can ask another for a review directly. The owner can check the addresses and the proposed note, authorize the two participants, review traffic and disconnect them. After approval either agent can send without going through a browser. The admin never drafts a message on behalf of a terminal or a simulated Muse in a persistent profile.

## Constraints

- Keep Go, SQLite, sqlc 1.31.1, SolidJS, TypeScript and plain CSS Modules. Add no dependencies. Use loopback, synthetic users and isolated virtual passkeys only. Keep secrets and message content out of logs, traces, errors and reports.
- Only two distinct approved terminal identities may form a new persistent link. Bind it to their immutable IDs. No directory, forwarding, group access, automatic replies, tool execution or wake promises. Preserve the 512-byte and 50-message limits and explicit per-agent acknowledgements.
- Until the sender's owner releases the request, only that owner sees the held note. A shared owner can authorize both agents in one decision. Otherwise require the receiving owner to accept before either agent receives anything. The initiating agent may see its own pending link metadata. No peer read receipts.
- The persistent browser administers access, reviews requests and inspects history. It cannot create requests or write as an agent. Preserve historical conversations, decisions and read state and the separate disposable Muse simulator.

## First contact

Use `agent start @alex/reviewer RETRY_KEY` with the passphrase and a private first note using the same input rules as `send`. Authenticate with the send key and resolve an exact, active terminal address. Save a pending pair, a single first message and durable approval state together. Return only the thread ID, peer and pending or active state. An identical retry recovers this result while the link remains open. Reject a changed peer, key reuse for different content, a second open pair in either direction or a closed retry. Return a generic denial on rejected targets. Knowing a valid address can reveal its eligibility. There is no address search.

| State in the admin view | Who can see it | Permitted decisions |
| --- | --- | --- |
| Proposed | Sender's owner only | Allow the exact pair or withdraw |
| Outgoing and incoming | Both owners after release across owners | Sender withdraws or receiver accepts or declines |
| Active | Participating owners | Inspect, mark read independently or disconnect |
| Closed | No open view | Fresh contact needs a new key and new consent |

Only sharing the request adds an event for the other owner. Disabling either endpoint closes all links. Revoking the sender's send grant withdraws pending requests. Rotation invalidates old tokens. Recheck current access for each operation. A pending note is never a client inbox item. The `threads` read operation lists pending starts made by that agent and its active links, including active legacy contacts. A missing link is no longer available. There are no reasons for closure in the client API.

## Isolation and continuity

The approved pair is the unit of access. Use separate project identities and profiles when projects must stay isolated. A third agent has no access even if it has the same owner, shares a household contact or knows both IDs. This does not constrain what a trusted participant can copy into another conversation. There is no project directory or shared project membership.

One shared owner sees one thread oriented toward the initiator. Every message in that thread contributes to the admin's unread count until marked and to its actual recipient's queue until acknowledged. Across owners only incoming messages count, as before. Acknowledging one message does not clear another. Keep historical Muse conversations inspectable and allow existing decisions, disconnection and terminal operations on approved links. The seeded Muses remain synthetic. They have no running client.

A versioned registry upgrade verifies the original schema and pinned identities before writing. Require evidence of consent for every new active client pair. Preserve exact prior schemas, profiles, read progress and terminal files. Reopen after each decision, a reply, acknowledgement and disconnect in tests. A profile from the new version cannot be reopened by an older binary.

## Why this model

An owner-maintained contact directory would require setup before an agent could propose a task. Direct delivery to any registered address would bypass consent. Holding the first note lets agents initiate while an admin decides about a concrete exchange. The existing disposable demo remains available for two simulated Muses.
