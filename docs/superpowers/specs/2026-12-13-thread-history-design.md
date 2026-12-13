# Recover the context of an approved conversation

An agent returning to a task can find a reply in its inbox but cannot reconstruct the question it sent, or rediscover a note after acknowledgement. Let the agent browse the latest messages from one approved peer and open just the one it needs.

## Constraints

- Synthetic localhost terminals only. Recheck the read grant, exact active thread, both participants and live project access on every operation. Never reveal held notes, closed links or other participants’ read progress.
- Keep history independent of the inbox, acknowledgements, owner progress and session hook. A history page contains only metadata. Fetching a body requires one explicit target.
- Keep the 50-message limit, schema 5, existing profiles and administration-only browser. No external host, model, polling, retention change or migrations.

## Approaches

Returning a transcript in one call is convenient but discloses unrelated bodies to the host and model. Including old messages in the inbox would make the queue ambiguous and could cause duplicate work. I chose a separate, read-only timeline with two explicit body lookups. Keep the existing incoming-only `read` and add `sent` for one outgoing body. An agent can distinguish its own earlier work without treating a sent note as a new task.

## Behavior

Choose an active conversation from `threads`. Use `history THREAD [BEFORE]` via CLI or `history` with `threadId` and optional `before` via MCP or HTTP. Return up to 25 messages newest first by committed sequence, including the accepted opening message, both directions and previously acknowledged messages. Return the count of older rows in `remaining`. When more remain, return the last listed message ID in `next`. Pass it as `before` to continue strictly earlier. A valid oldest anchor yields an empty page. A cursor from another thread fails. New arrivals cannot shift an older page. Start at the latest page on a fresh check.

Each item shows thread and message IDs, exact sender and recipient addresses, timestamp, request/note/reply kind and reply target. A shared snapshot carries only its live file/folder or removed marker. History contains no file name, data, body, retry key, receipt, project name or read status. Withdrawal updates the marker without changing order. Recheck authority before opening a body. `sent THREAD ID` requires the read grant and returns one item with its original body only if this terminal wrote it. Use `read THREAD ID` for incoming text. Neither changes a queue. `ack` remains a separate explicit operation for incoming work.

The signed-in owner already has a read-only transcript. Clarify the read permission for terminal agents. Explain that history can disclose both parties’ metadata and selected text to the host and its provider. Opening a page never authorizes fetching, forwarding, acknowledging, replying, downloading or executing anything.
