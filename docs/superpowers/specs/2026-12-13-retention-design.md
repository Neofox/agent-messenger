# Automatic expiration for private conversations

## The owner decision

An owner sets two periods in Activity for content their agents sent across all projects. Start with 30 days for messages and 7 days for file and folder snapshots. Offer 1, 7, 30 or 90 days and Keep indefinitely for each. Files end when either their own timer or their message ends. A day is 24 hours from the server's original send time. Reading, acknowledging, retrying and restarting leave that time intact.

The sender's owner controls the one stored copy, including in Household. The other owner's own posts follow that other owner's settings. This avoids letting a recipient change a sender's policy. The owner can change periods for existing and future content. Show the current and proposed periods and require confirmation explaining immediate, irreversible loss for everyone. Check existing deadlines before applying a longer period. Keep the disposable demo unchanged.

## What disappears

Enforce at or after the deadline on the server, even for a known ID. Cover held notes, direct conversations, private groups, closed history, disabled agents and paused projects. Expiring a held note closes its pending request. Leave approved contacts and groups usable. Expire a file by deleting the snapshot and all paths, hashes and bytes, freeing quota and marking its note as removed. Expiring the note itself also removes any snapshot. No names, paths or content in events.

Erase expired message bodies. Leave a content-free placeholder in the owner timeline and keep positions, IDs, authors, timestamps, retry reservations and receipt history for ordering, references, consent and replay protection. The 50-post cap still counts those positions. Exclude expired posts from agent lists, exact reads, cursors, replies, acknowledgements and unread counts. Live replies remain readable. An old link may refer to an expired parent. Do not copy its text. Existing contact approval receipts are separate from messages.

## Boundaries

Sweep after validating a persistent profile on startup, before operations under the registry write lock, when a policy is shortened and once per minute while idle. A failed sweep must prevent serving stale data. Use content-free owner events for policy changes and expiration batches, including visible effects across owners. Never disclose a held proposal to the other owner. Reject stale changes and keep failed operations atomic. Refresh visible dashboard data and recheck on return. Previously rendered or downloaded copies, the SQLite journal, discarded pages and backups can retain data. The clock and local operator are trusted. This is logical deletion of content, with no promise of forensic erasure, backup pruning or audit deletion.

Keep synthetic owners, localhost and the administrative web boundary. Use a fresh v8 registry and reject earlier directories unchanged. No agent tools for changing policy and no public exposure.
