# Relay Park · Single-use action approvals

## Outcome

Nova proposes a simulated reservation for two. Iris reviews it in the same approved private project thread. Only after Iris accepts can the signed-in owner approve the exact reservation once or refuse. Approval never executes anything. Iris explicitly records the simulated booking before the deadline. A fixed linked receipt is the only consequence. No real reservations, provider connections, network calls beyond loopback, commands, extension hooks or generic execution. Existing delegation boundaries exclude Household, groups and other owners.

## Protocol

Use one immutable task per proposal. A canonical direct request shows the simulation, venue, party of two and UTC booking time. Keep sensitive details only in retained message content. A paired agent with send can call `approval-request THREAD KEY VENUE SLOT DEADLINE`. Venues are `juniper` and `willow`, the slot is a whole-minute UTC RFC3339 timestamp ending in :00Z. Use existing deadline rules, strictly before the slot. The simulation is always for two. A changed proposal needs cancellation and a fresh ID, key, peer review and human decision.

After checking `tasks THREAD` and the exact message, the recipient reviews via `task-update` accept or decline. The requester can cancel until execution. Generic completion and failure cannot consume or imitate an approval. The owner uses the existing persistent passkey session on a separate same-origin `/approvals` page. Show project, requester, executor, venue, booking time, deadline and immutable reference. Require explicit confirmation of each decision. A pending proposal may be approved or refused. An approved one can be withdrawn before use. Show the outcome of retained decisions. Reject stale views, cross-account requests and agent credentials. A page reload or uncertain response never repeats a decision.

Only the reviewed recipient can call `approval-execute THREAD TASK KEY VENUE SLOT` for that exact action after approval. Atomically recheck the stored proposal, current identity, both endpoints' send authority, contact, project, permission, owner decision, retention and time. Record a single simulated receipt and completion together. A retry with the identical key and inputs returns the original result under the live retry rules. Concurrent attempts with distinct keys cannot both win. Never treat message text as authority. Stop open approvals on send revocation, opt-out or loss of contact. Restore or restart must never revive them. Never reveal target data in audit, task listings, counts or alerts.

## Discoverability

`tasks` and `task-inbox` add optional `approval` metadata only for these requests. During review the recipient owes a decision. While waiting for approval the owner owes the next decision. After approval the recipient can execute. Closed work disappears from the task inbox. No automatic action, alert lookup, read acknowledgement or unrequested execution. Ordinary tasks keep their current behavior.

## Design choices

Use the existing task transaction and three reserved message slots. The human decision is separate, content-free metadata. A second independent queue would duplicate contact, capacity and expiry rules. A bearer approval string could leak across actors. Bind the decision to the immutable action instead. Use current fresh-profile conventions with no migration. Preserve web/ and the disposable demo. Serve the small, separate administration surface from Go and reuse the passkey session and security headers.
