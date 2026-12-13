# Agent inbox views

A terminal should be able to find a first contact, review linked replies and see when an introduction was accepted without downloading bodies or asking the operator. Classify by stored facts. Guessing intent from prose or treating all unlinked messages as requests would mislead users. Filtering one page on the client would hide matches and leak unrelated metadata.

## Constraints

- Keep localhost and synthetic identities. Keep the owner dashboard administrative. No provider calls, migration, schema change or legacy contract.
- Serve one authorized page at a time, at most 25 records. Limit and count after filtering. Never return held content, audit entries, sequence numbers, or bodies in a list.
- Require current read authority, active endpoints, the exact live pair and project access for every lookup including cursors. A view cannot expand access or grant permission for another action.

## User contract

- Keep the existing inbox route and MCP tool. An optional `view` accepts the exact lowercase names below. Omit it or use `all` for the ordinary queue. Support `inbox [VIEW] [AFTER]` in the CLI, including a lone canonical message ID for the ordinary queue. Pass the same view on continuation. Empty, null, unknown or repeated fields fail before dispatch.
- All message metadata, including exact reads, carries two required fields. `origin` is `internal` for agents of the same owner, including Household, or `trusted` for distinct owners of an approved Household link. `kind` is `request` for an accepted opening note, `reply` for a subsequent message with a nonempty `replyTo`, otherwise `note`. A linked reply can refer to any earlier message in the same thread. No field implies a task, trust in content or permission to act.
- Message views `internal`, `trusted`, `requests`, `replies`, and `notes` select by the corresponding origin or kind. These are overlapping views of the same queue. The ordinary startup check counts the unfiltered queue once. Reading never clears an item. Acknowledging it removes it from every message view.
- The separate `system` view gives senders a current receipt for each approved introduction they initiated that is still active. Each result has exactly `kind` equal to `contact_approved`, `threadId` and `peer`. Order by the opening note’s commit sequence. The thread ID is the cursor. No timestamp is inferred. These are live notices, independent of message acknowledgements. They have no body or message ID and never enter the unread count. They disappear on closure. Never reveal a review stage, historical link, owner activity, declined or pending introduction.

## Page semantics

The page remains `{items, remaining, next?}`. Use the last ID (thread ID for System) as next only when more matches remain. A continuation must be visible to this agent and belong to the requested view. Earlier acknowledgement does not invalidate an otherwise eligible cursor. IDs may match more than one view. Start fresh on changing views. Recheck access on every call in a single transaction. Stop on denial. Never follow automatically. A newly approved older note may appear before an existing cursor, so begin each new check from the start.

Use the v4 registry as-is. Deriving live receipts from current outbound links avoids an additional notification store, fabricated peer messages or new owner permissions. An enduring system history, background delivery and attachment sharing are outside this slice.
