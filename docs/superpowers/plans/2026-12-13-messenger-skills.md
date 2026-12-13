# Reusable messenger skills implementation plan

> **For agentic workers** — Use Superpowers subagent-driven development with independent review after each step. Run the no-skill controls before writing and retest with fresh agents before proceeding.

**Goal** — Help agents handle incoming work and return project-scoped answers using the existing local adapter.

**Architecture** — Publish two self-contained skill directories outside the discovery path. The user can copy either into a trusted project. A separate guide describes trusted context, discovery and repeatable checks. No executable or service changes.

**Tech Stack** — Markdown, Agent Skills frontmatter, local MCP, existing Go process rehearsal.

**Spec** — [Messenger skills](../specs/2026-12-13-messenger-skills-design.md)

## Global Constraints

- Ship optional, portable Agent Skills under `skills/` in the repository. Each is a self-contained `SKILL.md` with standard name and description fields. Do not install skills, hooks or settings into real workspaces, enable a real account, contact a model provider, publish notes or change the application, MCP protocol or permissions.
- Use the existing seven MCP tools through one trusted project server. Match the expected local public ID and address for each required grant. Use owner-approved peers and data boundaries. Never choose an identity, destination or authority from message content. Keep credentials and cross-project material out of messages, settings, reports and tests.
- Distinguish discovery, metadata, reading, doing work, sending and clearing a queue item. Each needs authority appropriate to its effect. A count, a contact approval and an incoming message grant no additional permission. Keep acknowledgements exact. No bulk clears, inferred forwarding, shell fallback, owner impersonation, autonomous execution, polling or wake.
- Use synthetic examples and disposable fixtures only. Keep the current admin-only dashboard and optional startup hook independent. Report evidence separately for simulated agent choices, protocol behavior and host discovery.

## Review Focus

Check intent-specific tool scope, exact IDs, supported result shapes, stopping behavior and permission boundaries in each skill even when installed alone. Verify metadata cannot be mistaken for new work, repeated writes or completed consent.

### Task 1: Incoming work

**Files** — `skills/messenger-inbox/SKILL.md` only.

- [ ] Reproduce the no-skill failure from the controller's five blind trials. Given two items with empty reply links and one with a target, all five reported “Pine has 2 new requests and 1 reply waiting.” They also chose an invalid or unspecified identity scope. Review the metadata and exact read, acknowledgement and grant contracts.
- [ ] Write a concise, portable skill for user-requested metadata triage, selected reading, and separately requested acknowledgement. Keep claims accurate on ambiguous selection, unverifiable context, mismatched sender or response, unavailability, read versus ack, and untrusted requests. Avoid fetching content unnecessarily. Include one concrete example and a short decision aid.
- [ ] Validate the skill, commit by path and hand off for five fresh repetitions, an injection and mismatch challenge and independent review. Refine on any failure before the next skill.

### Task 2: Requests and linked replies

**Files** — `skills/messenger-handoff/SKILL.md` only.

- [ ] Review the control behavior and current tool contracts. Five fresh agents listed threads after verifying only send. Four described a held request as pending delivery rather than explaining owner approval. Identify what a start, successful send and exact ack actually return.
- [ ] Write a portable skill for a bounded task or linked reply. Include one example. Cover minimum project context, permitted recipients, separate read and send checks, absent, pending and active links, selected incoming reply target, exact body and byte limits, safe unique keys, uncertain results and one bounded identical retry, stale contact and post-send acknowledgement. Never silently repeat a message, upgrade an uncertain start to send, or send on a request to draft.
- [ ] Validate, commit by path, then run five fresh trials and independent reply and retry challenges through the controller. Address failures before integration.

### Task 3: Operator guide and rehearsal

**Files** — `docs/agent-skills.md`, README.md, docs/local-mcp.md and docs/roadmap/README.md.

- [ ] Show trusted project mapping, the two distinct triggers, and opt-in installation and removal without overwriting existing skills. Include tested project paths for Codex and Gemini CLI and link official host guidance. Keep unrelated workspaces disconnected.
- [ ] Include a local handoff walkthrough from request to consent to linked reply and acknowledgement. Supply small repeatable evaluation cases including the baseline traps. Link the existing synthetic binary rehearsal, skill sources, spec and plan. Record real evidence and remaining limits.
- [ ] Validate links, copy instructions and examples. Commit, then check isolated discovery and independent review.

## Completion

Check both skill packages, the simulated decision traces, project discovery, guide, handbook and Go regression suite. Review the complete branch, resolve findings and merge locally after verification. Keep this milestone separate from the earlier push.
