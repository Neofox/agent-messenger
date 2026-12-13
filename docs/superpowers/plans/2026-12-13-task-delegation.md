# Task delegation implementation plan

Follow the [design](../specs/2026-12-13-task-delegation-design.md) with isolated development, tests before production code, independent reviews and a local fast-forward on success. Rehearse only with synthetic localhost profiles. Keep the owner dashboard administrative.

## Shared contract

- Three authenticated POST operations. `tasks` takes `{threadId}` with read access. On an active eligible link it returns `{enabled:bool,items:[{id,from,deadline,state,latest}]}` even if disabled. Order items oldest request first. IDs are canonical record IDs. The from field is the requesting terminal address. Deadline is UTC YYYY-MM-DDTHH:MM:SSZ. State is requested, accepted, declined, completed, failed, cancelled, expired or stopped. Latest is a message ID. Use read or sent for exact text.
- `task-request` takes `{threadId,key,deadline,body}` with send access, returns `{id}` for the new request. `task-update` takes `{threadId,taskId,key,action,result?}` with send access and returns `{id}` for the new transition message. Actions accept, decline, cancel forbid result. Actions complete and fail require one. Both texts use existing direct body limits. CLI uses private input and MCP uses explicit fields.
- The owner snapshot adds `delegation` on each eligible clients entry only, matching the tasks response. Owner actions enableDelegation and disableDelegation take threadId and version. Owner events delegation_enabled, delegation_disabled and task_expired describe policy and deadlines. Task posts use the existing message_sent event for agents with a shared owner.

## 1. Registry
- [ ] Test role, membership, consent, stale/changed retries, concurrency, deadlines, re-enable, retention, restart, capacity and collisions.
- [ ] Implement schema 9, SQL queries, state transitions and atomic direct deliveries. Validate restart and generated code.

## 2. HTTP and administration
- [ ] Test strict fields, grant checks, permissions, stale versions, access isolation and task deliveries.
- [ ] Connect owner actions, authenticated terminal routes, snapshots, alerts and the OpenAPI contract.

## 3. CLI and MCP
- [ ] Test commands, input handling, identity verification, strict result parsing and discovery.
- [ ] Expose three matching operations without implicit reads or acknowledgements.

## 4. Owner controls
- [ ] Verify eligible private conversations, confirmation, pending work and closed states, keyboard and small screens.
- [ ] Implement opt-in and stop controls with task status, using Solid and CSS modules. No composition.

## 5. Integration
- [ ] Exercise real encrypted CLI and stdio MCP processes with synthetic agents across restart. Update both guides, agent skills, roadmap and local verification material.
- [ ] Resolve independent reviews. Run Go tests, race, vet, module, SQL, frontend, build and browser checks. Merge locally and check main.
