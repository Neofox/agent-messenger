# Private group sharing implementation plan

Use Superpowers subagent-driven development, test first, with independent review for each area. Follow the [design](../specs/2026-12-13-group-sharing-design.md). All work stays local with synthetic identities.

## Shared interfaces

- Add four distinct POST /api/client operations and matching CLI verbs and MCP tools. Keep direct operations intact. Closed fields, existing canonical IDs, keys, snapshot limits and empty error responses apply. Send grant for group-share and group-unshare. Read for group-shares and group-fetch.
- `group-share GROUP AUDIENCE KEY SOURCE` accepts HTTP {groupId,audience,key,kind,name,files:[{path,data}]} and returns {id}. Files are padded base64 on HTTP. MCP replaces data with inline text as in share. Every new upload and retry checks the exact current audience. Reserve the sender key across every direct and group write. Retry only identical live shares, distinct from plain text.
- `group-shares GROUP` accepts {groupId} and returns {items:[{groupId,id,from,kind,name,files:[{path,size,sha256}]}]} in post order. `group-fetch GROUP SHARE DEST [PATH]` uses HTTP {groupId,id,path} and returns {groupId,id,path,data,sha256}. CLI verifies and publishes the requested selection privately. MCP returns inline text with the same limits and shape as fetch, using groupId. `group-unshare GROUP SHARE` takes and echoes {groupId,id}. Sender only, safe to repeat while authorized.
- Parent provides sharing.GroupUpload{GroupID,Audience,Key,Kind,Name string, Files []File}, GroupManifest and GroupContent mirroring existing types with GroupID replacing ThreadID. Use sharing.ValidGroupUpload and sharing.ValidGroupManifest. Strict GroupContent decoding.
- Registry methods on identity.Registry start with ctx context.Context. GroupShare(ctx, sendKey string, u sharing.GroupUpload)(string,error), GroupShares(ctx, readKey, groupID string)([]sharing.GroupManifest,error), GroupFetch(ctx,readKey,groupID,id,path string)(sharing.GroupContent,error), GroupUnshare(ctx,sendKey,groupID,id string)error. ManageGroup(ctx,ownerToken,"unshareGroup",groupID,messageID)error for owner withdrawal. GroupItem gains Attachment string. Group notices have body "Shared a file." or "Shared a folder.", empty replyTo and optional attachment omitted for plain text or equal to file, folder or removed for shares. Never infer a share from body text. Apply to owner messages and group inbox, history and read.
- Persistent owner action {kind:"unshareGroup",version,groupId,messageId}. Audit group_share_sent and group_share_removed with scope group name and sender as subject. These replace group_message for uploads. No names, paths, hashes or bytes in audit, owner snapshot or group message metadata.
- Keep the demo unchanged. Reject schema 6 without modifying the directory. No legacy routes.

### Task 1: Registry

- [ ] Add failing tests in internal/identity for audience, joins and removal, owner and grant isolation, corruption, quota and retry conflicts, independent deliveries, lifecycle cleanup and atomicity.
- [ ] Implement group share storage in schema v7, SQL, registry and lifecycle hooks. Reuse manifest validation and combined quotas. Regenerate sqlc. Test, race, vet and commit internal/identity only.

### Task 2: CLI and MCP

- [ ] Write failing tests in cmd/agent, cmd/agent-mcp and internal/agentclient for four new operations, attachment markers, response checks and selection safety.
- [ ] Implement discovery, scope validation, disclosure and group transport with existing file capture and private download safety. Verify CLI and MCP. Race, vet and commit only those paths.

### Task 3: Dashboard controls

- [ ] Add failing web tests for generic markers, changed messages, owner withdrawal, focus and stale decisions.
- [ ] Use Solid and CSS Modules. Confirm withdrawal with context, keep names and data out, update activity and permission copy, check narrow screens and accessibility. Test, build and commit web only.

### Task 4: Shared types, HTTP and integration

- [ ] Write failing tests in internal/sharing and internal/dashboard for wire validation, closed routes, v6 refusal, owner authority and real CLI/MCP transfers.
- [ ] Add shared types, exact HTTP and owner operations, marker bump and OpenAPI contract. Use 768 KiB upload cap and 4096 bytes otherwise. Verify synthetic persistent dashboard and CLI/MCP after restart and revocation.

### Task 5: Operator guidance and review

- [ ] Update README, agent and MCP guides, both skills and roadmap. Verify real calls against OpenAPI, browser flow and old directory refusal.
- [ ] Resolve independent findings, run Go tests including race, vet, module and SQL checks and frontend build, unit and browser tests. Review and verify local integration.
