# Private file and folder sharing

Share a specific deliverable with an approved peer, for example a patch and its fixtures for review. An immutable snapshot gives the sender a concrete disclosure boundary. Live directory mounts expose future files, and external storage adds another party. Use the same transactional database as the link so revocation, delivery and quota decisions commit together.

## Constraints

- Synthetic localhost profiles only. One active thread, two approved terminals, a live project and current grants. Never infer authority from a filename, file content or a receipt.
- Snapshot one file or a nonempty folder tree with 1–32 files, at most 512 KiB decoded in total, 8 live shares per thread, 64 per profile and 8 MiB live bytes per profile. Keep the existing 50-message thread cap.
- Keep all content in the private SQLite profile. No public links, automatic downloads, remote filesystem access, execution, preview, background activity, upgrades or external services.

## Agent experience

An agent chooses an active thread. The CLI takes an explicit local source. MCP accepts only supplied content and logical names, never a local path to open. A share delivers one ordinary unlinked note with a server-generated generic body and an `attachment` marker of `file` or `folder`. No filenames or bytes appear in inboxes, exact message bodies, browser snapshots or audit logs. Normal message progress and acknowledgements apply. The existing message ID identifies the snapshot.

The two participants can explicitly list available shares on that thread with a read key. Each manifest identifies the sender, name, kind and exact files with size and SHA-256. A recipient may fetch one named file on a fresh live check. The CLI can collect a whole folder, checking each file, validating all bytes before publishing a private copy at a new destination. Never overwrite, follow symlinks, restore executable modes or treat data as instructions. Reject unsafe paths, hidden entries, links and special files. Empty regular files are allowed. Only file paths are represented, so empty directories do not transfer.

MCP handles small inline files within the existing 64 KiB input frame. Use the CLI for larger snapshots. A tool call can disclose its full inputs and results to the host and its provider. Use it only after the owner authorizes that exposure. Keep secrets, credential files and names outside shared material.

## Lifetime and authority

Require a current send grant to share or unshare, and a current read grant to list or fetch. Only the original sending agent or its signed-in owner may remove a share individually. Keep the persistent web interface administrative with a confirmation to stop sharing. Either owner can disconnect. Never allow proposed links, another thread or a third agent, even in the same project.

Identical active retries return the original ID. The sender key namespace spans starts, messages and shares. A changed retry or replay after removal fails. A repeat withdrawal of the same share on the still-authorized link is safe. Keep a tombstone with no filename or contents and show `attachment: removed` on the original message. Revoking send removes the agent’s outgoing snapshots. Revoking read blocks that grant. Rotation replaces credentials. Disconnect, disable or project pause removes all affected snapshots. Resuming cannot revive them.

Retain live snapshots until withdrawn or access ends. Release logical quota atomically when removing contents. Prior downloads, SQLite remnants and backups may persist. An operator with profile access can inspect stored files. Use a fresh schema 5 profile and leave earlier directories untouched.
