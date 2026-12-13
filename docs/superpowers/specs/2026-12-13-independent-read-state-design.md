# Independent read state for owners and clients

## Outcome

Alex can review what arrived for a terminal client without making the client miss its work. If the terminal finishes a later message first, the earlier one remains in its inbox. Sam sees no receipt. A suspended session, retry or restart cannot accidentally mark a newer message.

## Constraints

- Keep Go, SQLite, sqlc 1.31.1, SolidJS, TypeScript and CSS Modules. Add no new dependencies. Stay on IPv4 loopback with synthetic accounts, isolated virtual passkeys and the existing disposable demo.
- Only active authorized participants see their own incoming state. Do not send read receipts to a peer or include content or credentials in logs, errors, traces, fixtures from real accounts or reports.
- Reads, lists, opens, refreshes, sends and replies never mark anything. Pending notes count only as a decision for the receiving owner. Keep the 50-message limit and commit ordering.
- Support intact existing dashboard profiles and fail closed on broken ones. Keep the pilot mailbox, device trust settings, credentials, encryption, conversation consent and data retention rules unchanged.

## Decisions

A shared read flag conflates two people with a program. A single high-water mark for an agent can skip work it processed out of order. Keep a private owner position per active thread and exact client acknowledgements. At most 50 messages belong to a thread, so an indexed set of message IDs is sufficient. Use the registry transaction for authorization and advancement. Use stable identities and message sequence, independent of grant rotation, device and clock.

### Messages

Show **Needs you** as incoming contact requests plus unread incoming messages on the Messages page. Explain both parts and indicate which conversations need attention. Agent approval stays on Agents. **Unread by agents** counts incoming messages awaiting acknowledgement by this owner's enrolled terminal clients, including backlog while a read grant is off. The simulated Muses have no live reader and are excluded. Explain the scope, including the no-client case. No telemetry, automatic acknowledgement or new background process.

An owner explicitly chooses **Mark as read for me** on an active conversation. Bind it to the exact thread and latest displayed incoming message ID. Mark inbound messages up to and including that target for that owner. A stale snapshot can be refused under the existing version check. A later arrival remains unread. Repeating a valid older mark never regresses the position. Do not depend on sending permission. Preserve focus, draft, reply choice and scroll on count-only changes. Keep direct and terminal conversations independent. Reject wrong-owner, wrong-thread, outgoing, unknown, pending and disconnected targets. Removing access removes the conversation from the counts. A new pairing starts separately.

### Terminal

POST `/api/client/ack` with the existing read credential, `threadId` and `id`. Return those two IDs only. The CLI command is `ack THREAD MESSAGE`. Acknowledging an incoming message removes only that item from the terminal inbox. Authorized exact reads still work. Retry is idempotent and rechecks current authority. The operation does not require a prior fetch, like a deliberate decision to dismiss a queued item. Never allow an owner action to clear agent backlog. Keep the existing five operations compatible and extend the standalone OpenAPI description.

### Persistence and recovery

Old profiles have no read evidence. Treat their active incoming messages as unread. Under the existing exclusive locks, verify the marker and intact legacy schema before an atomic upgrade. Distinguish a genuine legacy registry from a damaged upgraded registry using SQLite user_version. Reject unknown revisions, missing tables, partial migrations, malformed schemas and mismatched identities. Keep the marker and profile files bound to the same owners. Document backing up a stopped profile before upgrade and restoring the entire prior copy for downgrade.

## Acceptance

Test two isolated owners, terminal and unrelated grants, consent and loss of access. Verify an exact out-of-order acknowledgement, independent marks and reads, concurrent arrivals, same-version refreshes, interrupted writes and restart. Check keyboard and narrow layouts with accessible labels. Continue using synthetic clients only. Real enrollment, notifications, group history and live adapters remain separate decisions.
