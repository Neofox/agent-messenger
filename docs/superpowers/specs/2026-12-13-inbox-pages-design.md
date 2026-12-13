# Bounded agent inbox pages

A busy terminal can accumulate unread messages on many links. Listing them all eventually exceeds the client response limit. An agent should be able to inspect a small page of metadata, fetch one selected body and continue later. Owners keep using the existing administration screens.

## Contract

- POST `/api/client/inbox` with the read grant. The first request is `{}`. To continue, use `{"after":"<next>"}` with the exact canonical 16-byte message ID returned on the preceding page. No limit, numeric offset, thread filter or arbitrary sort. Malformed arguments fail validation. Unknown or inaccessible anchors get the same denial.
- Return `items` in commit order, oldest first, and a required nonnegative integer `remaining` counting queued items strictly beyond the returned page in this transaction. A page holds up to 25 metadata records. Exactly when more exist, return the last item’s ID as `next`. The last page omits `next` and has zero remaining. Never send bodies, another agent’s counts, database sequence numbers or synthetic placeholders. Replace the previous unpaged contract outright.
- The CLI accepts `inbox [AFTER]`. The MCP tool accepts an optional `after`. Both validate before sending and reject malformed responses. A session check makes one inbox request and reports the first page length plus remaining, or unknown on failure. No automatic traversal, acknowledgement or action.

## Authorization and progress

Read grant, active recipient, active sender, live pair and project policy apply to every request, including anchor resolution. A cursor is a position within accessible incoming history, never authority. It survives acknowledgement and restart. An outgoing, held, unrelated or closed message cannot act as an anchor. After access changes, start from the first page on a later authorized check.

Use a single transaction for anchor lookup, count and page. Use the database commit sequence, even when timestamps coincide. Exclude acknowledged rows before counting and paging. A new delivery can appear on a later page. A first note gets its position when proposed, so a late approval can put it before the cursor. Always start a new check at the beginning. Never persist a cursor as a record of progress. Other consumers can clear items between calls. No snapshots span requests. Exact reads and acknowledgements keep their existing authorization, independent of page position or owner progress.

## Scope

Phase 2.3 for synthetic persistent terminals only. Retain the 1 MiB transport cap. Threads, owner history, files, groups, the disposable demo and the separate HTTPS rehearsal are outside this change. No new service, storage format, provider connection or public listener.
