# Private sharing implementation plan

> **For agentic workers** — Use Superpowers test-driven development with isolated tasks, independent review and final integration checks.

**Goal** — Share bounded file and folder snapshots privately on approved terminal conversations.

**Architecture** — A shared Go package validates paths, canonical order, size and hashes. SQLite joins file records to messages. The Go service exposes four local POST operations. CLI handles real paths, MCP handles explicit inline content, and Solid with CSS Modules supports administrative withdrawal.

**Spec** — [Private file and folder sharing](../specs/2026-12-13-private-shares-design.md)

## Global constraints

- Synthetic localhost profiles only. One active thread, two approved terminals, a live project and current grants. Never infer authority from a filename, file content or a receipt.
- Snapshot one file or a nonempty folder tree with 1–32 files, at most 512 KiB decoded in total, 8 live shares per thread, 64 per profile and 8 MiB live bytes per profile. Keep the existing 50-message thread cap.
- Keep all content in the private SQLite profile. No public links, automatic downloads, remote filesystem access, execution, preview, background activity, upgrades or external services.

## Review focus

- A lost response followed by a changed tree or a revoked key must never create a second share.
- A filename cannot escape the destination, alias a sibling or point at a credential.
- A peer knows valid IDs but belongs to a different thread or project.
- A pause or withdrawal during download must leave no partial destination.
- A delivered copy can outlive a share. Disclose this limit before owner withdrawal.

## Contract

- `internal/sharing` defines Upload{ThreadID, Key, Kind, Name string, Files []File}, File{Path string, Data []byte}, Manifest{ThreadID, ID, From, Kind, Name string, Files []FileInfo}, FileInfo{Path string, Size int, SHA256 string}, Content{ThreadID, ID, Path string, Data []byte, SHA256 string}. Wire names are lower camel case with `threadId`, `id`, `sha256` and standard padded base64 `data`. Paths are root-relative within folders. For a file its only path equals its name. Lists and uploads use bytewise sorted paths.
- `sharing.ValidPath(string) bool`, `sharing.ValidName(string) bool`, `sharing.ValidUpload(Upload) bool`, `sharing.ValidManifest(Manifest) bool`, `sharing.Digest([]byte) string` (lower hex SHA-256). Constants MaxFiles=32, MaxBytes=524288, MaxWire=786432, MaxShares=8, MaxProfileShares=64, MaxProfileBytes=8388608. Each component up to 80 UTF-8 bytes, up to eight components and 240 bytes per path.
- Registry methods `Share(ctx, sendKey, sharing.Upload) (string, error)`, `Shares(ctx, readKey, threadID) ([]sharing.Manifest, error)`, `Fetch(ctx, readKey, threadID, id, path) (sharing.Content, error)`, `Unshare(ctx, sendKey, threadID, id) error`, `OwnerUnshare(ctx, ownerToken, threadID, id) error`. DirectMessage and ClientMessage gain `Attachment string`, omitted when empty. Events `share_sent`, `share_received`, `share_removed`. Message text `Shared a file.` or `Shared a folder.` stays generic on removal.
- HTTP `share` takes Upload, returns {id}. `shares` takes {threadId}, returns {items: Manifest[]}. `fetch` takes {threadId,id,path}, returns Content. `unshare` takes and echoes {threadId,id}. Only share raises the HTTP body cap to MaxWire. Reject unknown fields. Keep binary content out of every operation except upload and exact fetch.
- CLI `share THREAD KEY SOURCE`, `shares THREAD`, `fetch THREAD ID DEST [PATH]`, `unshare THREAD ID`. Only CLI touches local paths. MCP has the same four operation names. Its share uses explicit string `text` in place of `data` for each file, including empty text. MCP fetch returns `text` for UTF-8 or base64 `data` otherwise. Require explicit selection and provider disclosure authorization.

### Task 1: Bound and validate the snapshot

- [x] In `internal/sharing` test malformed names, traversal, prefix and case collisions, duplicate paths, size, empty files, order, metadata and hashes. Implement the shared contract and run the package tests.

### Task 2: Persist and revoke

- [x] In `internal/identity` reproduce permission, retry, quota, restart and removal failures. Implement schema 5, transactional payload storage and cleanup, authorization and metadata projections. Regenerate sqlc. Run registry and race tests. Commit by path.

### Task 3: Expose agent tools

- [x] In `internal/agentclient`, `cmd/agent` and `cmd/agent-mcp` test the transport and implement CLI parsing, request and response checks, discovery and inline MCP tools. Preserve message behavior, frame limits and safe diagnostics. Run all affected tests and vet.

### Task 4: Handle local files

- [x] In `internal/agentclient` test and implement bounded, link-safe source capture and private destination creation. Check binary and empty files, nested paths, denial, existing destinations and cleanup. No filesystem authority in MCP.

### Task 5: Connect the service and administration

- [x] Exercise the local HTTP contract and owner revocation in `internal/dashboard`. Implement the four operations, metadata, fresh profile marker and owner action. Document the protocol in OpenAPI. In `web` expose only status and owner withdrawal. Verify authorization, accessibility, stale views and cancellation.

### Task 6: Rehearse and document

- [x] Across the real CLI, dashboard and MCP processes check synthetic offline handoff, a binary folder, selected fetch, revocation, scope loss, restart and project isolation. Update guides, skills and roadmap with reproducible steps and limits. Review all tasks, run full checks, merge locally and verify the result.
