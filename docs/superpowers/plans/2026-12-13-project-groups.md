# Project group implementation plan

**Goal** Implement the [group design](../specs/2026-12-13-project-groups-design.md) in the persistent synthetic dashboard, Go registry, CLI and stdio MCP. Use Superpowers subagent-driven development with tests first and independent review of each area.

## Shared contract

- Seven POST /api/client operations, CLI verbs and MCP tools with identical names. Use existing closed JSON shapes, 16-byte canonical record IDs (including audience), retry keys and address formats. No omitted fields except optional inputs and next. Always send arrays including when empty.
- Send grant. `group-start NAME KEY PEER [PEER...]` takes {name,key,peers:string[]} and returns {id} for the group. `group-send GROUP AUDIENCE KEY [REPLY_TO]` takes {groupId,audience,key,body,replyTo?} and returns {id} for a message. Body via stdin as for send.
- Read grant. `groups` takes {} and returns {items:[{groupId,name,project,state,members:string[],unread:int,audience}]}. Pending groups visible to proposer only with unread 0 and audience "". Active groups have an audience ID. Members include self and are sorted by full address. State pending or active.
- `group-inbox GROUP [AFTER]` takes {groupId,after?}. `group-history GROUP [BEFORE]` takes {groupId,before?}. Both return {items:[{groupId,id,from,at,replyTo}],remaining:int,next?}. replyTo is "" or an ID. Pages exclude anchor, at most 25, next equals last returned ID only when more remain. Allow acknowledged incoming anchors. `group-read GROUP ID` takes {groupId,id} and returns one such entry in either direction plus body. `group-ack GROUP ID` takes and echoes {groupId,id}, incoming only, idempotent.
- Registry methods all start with ctx context.Context. GroupStart(sendKey,name,key string,peers []string)(string,error), ClientGroups(readKey string)([]ClientGroup,error), GroupSend(sendKey,groupID,audience,key,body,replyTo string)(string,error), GroupInbox(readKey,groupID,after string)(GroupPage,error), GroupHistory(readKey,groupID,before string)(GroupPage,error), GroupRead(readKey,groupID,id string)(GroupMessage,error), GroupAck(readKey,groupID,id string)error. ClientGroup{GroupID,Name,Project,State,Audience string, Members []string, Unread int}, GroupItem{GroupID,ID,From,ReplyTo string, At time.Time}, GroupPage{Items []GroupItem, Remaining int, Next string}, GroupMessage{GroupItem embedded, Body string}.
- OwnerGroups(ctx,ownerToken string)([]OwnerGroup,error). OwnerGroup{GroupID,Name,Project,State,Proposer string, Members []string, Messages []GroupMessage, OwnerUnread,AgentUnread int}. Persistent snapshot groups array with matching lower camel JSON (groupId, proposer full address, members full addresses, messages oldest first). Owner unread counts posts, agent unread sums outstanding recipient deliveries. ManageGroup(ctx,ownerToken,kind,groupID,target string)error. Owner actions {kind,version,groupId} for approveGroup,declineGroup,closeGroup. Add member field (address) for addMember,removeMember. Add messageId for markGroupRead. target empty or the extra field value.
- Audit group_proposed, group_approved, group_declined, group_closed, group_joined, group_removed, group_message, group_read. Scope is group name. Name is agent slug. Keep messages out of events.

### Task 1: Registry

- [x] Write failing tests in internal/identity for consent, project and scope checks, lifecycle, retries, limits, pagination, isolation on rejoin and independent progress. Verify failure.
- [x] Implement registry methods and transactional guards in internal/identity, update schema to v6, regenerate sqlc and check all lifecycle paths. Run package race tests and vet. Commit only those paths.

### Task 2: Agent interfaces

- [x] Add failing tests in internal/agentclient, cmd/agent and cmd/agent-mcp for the seven operations, credentials and strict input/output checks. Confirm failure before implementation.
- [x] Wire CLI and MCP discovery, validation and transport. Keep overrides and malformed replies out and explain untrusted data. Run package race tests and vet. Commit only those paths.

### Task 3: Owner controls

- [x] Add failing tests under web for persistent-only review and management, stale actions and independent reading.
- [x] Build the Groups screen in Solid and CSS Modules, activity entries and scope copy. Confirm destructive actions, accessible navigation, focus and narrow layout. Run web tests and build. Commit web only.

### Task 4: Dashboard service and protocol

- [x] Test closed inputs, owner isolation and real CLI and MCP exchanges in internal/dashboard. Verify failure.
- [x] Implement owner actions and agent routes, refresh persistent directory format and document all operations in docs/api/local-client.openapi.json. Test the dashboard and verify real exchanges against the schema.

### Task 5: Guidance and integration

- [x] Update README, local MCP and agent guidance, skills and roadmap. Rehearse with synthetic agents, verify previous directory refusal and restart behavior.
- [x] Review each area, resolve findings, run the full Go suite with race and vet, module and SQL checks, frontend build and browser tests. Review combined changes and verify the local merge.
