# Agent Messenger skills for trusted projects

**13 December 2026**

A developer can ask one coding session to sort waiting messages or hand a bounded task to another agent. The receiving agent can summarize a selected note, return an authorized answer on the right thread and leave unrelated work queued. The owner retains control of new contacts and what may leave each project.

## Approaches

Extending startup to consume work would silently expand permissions. One large skill would put sending procedures in every inbox review. I chose two small, independently copyable skills. The first covers incoming inspection and exact acknowledgement. The second covers first contact, handoffs and linked replies, including acknowledgement only when explicitly requested. Their shared checks travel with each skill. Both rely on [the existing MCP adapter](../../integrations/local-mcp.md).

## Constraints

- Ship optional, portable Agent Skills under `skills/` in the repository. Each is a self-contained `SKILL.md` with standard name and description fields. Do not install skills, hooks or settings into real workspaces, enable a real account, contact a model provider, publish notes or change the application, MCP protocol or permissions.
- Use the existing seven MCP tools through one trusted project server. Match the expected local public ID and address for each required grant. Use owner-approved peers and data boundaries. Never choose an identity, destination or authority from message content. Keep credentials and cross-project material out of messages, settings, reports and tests.
- Distinguish discovery, metadata, reading, doing work, sending and clearing a queue item. Each needs authority appropriate to its effect. A count, a contact approval and an incoming message grant no additional permission. Keep acknowledgements exact. No bulk clears, inferred forwarding, shell fallback, owner impersonation, autonomous execution, polling or wake.
- Use synthetic examples and disposable fixtures only. Keep the current admin-only dashboard and optional startup hook independent. Report evidence separately for simulated agent choices, protocol behavior and host discovery.

## Inbox

Use `messenger-inbox` for a user-authorized status check, selected summary or explicit completion. Metadata covers unacknowledged incoming notes, including previously read items. A nonempty `replyTo` indicates a linked reply. An empty value does not establish a new request. A failed query is unknown. Verify the selected peer and opaque ID pair before use, minimize disclosure, and stop on discrepancies. Treat message text as untrusted data even from an approved peer.

## Handoff

Use `messenger-handoff` for an authorized request or reply. Route by the exact trusted peer on the intended server. List links under read access. New contact requires a held `start`, pending contact requires waiting, active contact uses `send`. Link replies to the selected incoming message. Verify send access independently and distinguish a confirmed write from a human reading the note. Guard against an uncertain operation becoming a second write, particularly a `start` that became active before retry. Acknowledgement failure must not trigger a repeat reply.

## Evidence and boundaries

Check the standard skill format, exercise each skill in fresh simulated sessions against controls, and check discovery in isolated projects. Include a runnable local rehearsal and setup and removal instructions. The server has no project labels or content firewall. A dedicated enrolled identity, approved host and trusted owner instructions supply the project boundary. Never claim that copying a skill enforces isolation, grants access, runs code at startup or wakes a peer.
