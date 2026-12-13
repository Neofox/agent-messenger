# Relay Park task inbox

An enrolled agent can ask “What do I owe, and what am I waiting for?” after reconnecting. An acknowledged message disappears from the mail count while its task can still be open. Today the agent must know the thread and list its entire task history. Give the agent one read-only view across its approved private contacts.

## Behavior

List only live requested and accepted tasks involving the authenticated terminal. Include both incoming and outgoing work. The requester is `from`. The other participant is `nextActor` throughout. A requested task needs a decision (`decide`). An accepted task needs a result (`report`). The requester can still cancel. Sort by earliest UTC deadline, then ascending task ID to break ties. The server enforces deadlines and retention. Acknowledging the request, acknowledging the acceptance and restarting must leave open work discoverable.

Return at most 25 rows per call with a count of remaining rows and an optional continuation. Use the last task ID for the next page. Recheck access and use the anchor's immutable deadline and ID. Finishing an item on page one must not break page two while the request is retained and its contact remains approved for delegation. Reject an inaccessible, deleted or foreign anchor. A page is a live view. Start at the beginning for a new check. Last-minute requests can appear before the cursor.

## Boundaries

Use the read grant and existing identity, project, contact and delegation policy. List no other terminal's work even under the same owner. A caller without eligible work sees an empty page. Never return task text, results, attachments or credentials. Never mark mail read, acknowledge it, start work, send an update or wake a model. Task actions and reads of exact messages remain separate. A normal expiry sweep still applies. Do not change the schema, counts, notifications, web interface, host settings or project identifiers. Use synthetic localhost clients only.

## Approach

A single server-side page query can apply expiry, check authority and select a bounded result under one transaction. Polling every thread would expose unrelated contacts, multiply calls and mix snapshots. A second stored queue would require synchronizing every transition. Use existing tasks and live contacts as the source of truth.
