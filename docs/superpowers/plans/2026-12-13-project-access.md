# Project access implementation plan

> **For agentic workers** — Use Superpowers subagent-driven development, write failing tests first and independently review each task.

**Goal** — Let owners isolate named personal projects from each other and Household and stop all communication in one project.

**Architecture** — A versioned SQLite policy sits underneath existing verified pair consent. Owners configure it in the passkey dashboard. Clients continue to use the same address and thread operations.

**Tech Stack** — Go, SQLite, sqlc, Solid, CSS Modules and Playwright.

**Spec** — [Project access](../specs/2026-12-13-project-access-design.md)

## Global Constraints

- Use synthetic local profiles only. Keep the disposable demo, client wire contract, credentials, seven MCP tools and session hook unchanged. No real hosts, public listener, work accounts or provider calls. The persistent dashboard is for administration only.
- Each approved terminal has exactly one immutable project, set by its owner. Use the existing name grammar `^[a-z][a-z0-9_-]{0,31}$`. Only `household` allows different owners. Every other project is private to an owner ID. No implicit contact approval or project-wide read access.
- Both endpoints must be eligible at each live operation. Check under the registry transaction before retries or held writes. Failure must not disclose another project, held note or queue metadata. Preserve exact pair consent, grants, audit ownership and read history.
- Pausing one owner's project atomically closes all of its terminals' open links in both directions, including pending reviews. Resuming allows only fresh requests. Never restore an old link or release its backlog.
- Preserve pre-upgrade consent and identities. Only a verified persistent profile can migrate older schemas. Existing approved terminals retain their prior shared reach as Household. A missing assignment after upgrade must fail closed.

## Review Focus

Look for alternate policy paths through pinned Muses, retries, stale decisions, a hidden proposal and historical state. Protect activity and snapshot privacy.

### Task 1: Bind projects and gate live routes

**Files** — `internal/identity` including new `projects.sql`, registry, approval, inventory, queries and tests, `sqlc.yaml`, generated code and `internal/dashboard` approval action, snapshot and Go tests.

- [ ] Test a private coding pair, a different project, another owner using the same name and Household. Require exact consent. Denied starts and retries must leave no residue. Test live metadata, bodies, sends, acknowledgements, pinned Muse routes and a missing assignment. Test v2 migration with existing contacts and an unapproved terminal, wrong marker, future version and restart. Preserve v0 and v1 coverage.
- [ ] Install additive v3 with terminal membership and owner-scoped project state including the paused flag. Enforce membership integrity on open. Check a common routing predicate before start and on every live lookup, separate from structural history and closure. Maintain the original consent and grant checks. Regenerate using sqlc.
- [ ] Require explicit project for terminal approval with strict owner, name and immutable ID checks. Activate and assign atomically, reusing projects without resetting state. Leave nonterminal approval alone. Include the chosen project in owner activity. Expose `project` and `projectPaused` on owner agent inventory with safe zero values for unassigned agents. Keep client identity and message responses unchanged.
- [ ] Wire required `project` on persistent `approve` only. Reject stray projects on other actions and in the demo. Preserve code comparison, stale checks and audit-based versioning. Update terminal approval fixtures explicitly. Run Go tests for identity and dashboard, check generation and commit.

### Task 2: Pause and resume an owner's project

**Files** — `internal/identity` project lifecycle, queries, generated code and tests, `internal/dashboard` owner action and tests.

- [ ] Test through registry and owner HTTP. Cover wrong tokens, other owners, duplicate and stale actions, isolation between names and owners, a pending hidden start, released review, active backlog, unrelated contact, approval during pause, restart, resume and fresh consent. Test rollback on failure.
- [ ] Add persistent owner actions `pauseProject` and `resumeProject` with version and project only. In one write transaction require an existing project of this owner in the expected prior state. Close affected terminal links, preserve peer privacy, and append private activity. Do not reveal a hidden proposal through a close event. Keep sender snapshots fresh after closure. Resume never reopens threads.
- [ ] Verify paused routes are blocked through the shared predicate. Retain scopes, unrelated owner grants and the existing demo. Run affected Go tests with race detection, regenerate and commit.

### Task 3: Administer project membership and stops

**Files** — `web/src` types, decision form, agent profile, contact reviews, activity, workspace helpers and CSS Modules, `web/e2e` persistent browser exercises and relevant unit tests.

- [ ] Write failing tests for owner choices, invalid names, explicit Household choice, activity, visible membership, pause confirmation and resume. Keep passkey and sixteen-digit comparison verification. Use Modern Web Guidance for native labeled form controls, keyboard, focus, validation and responsive layout.
- [ ] In the existing approval decision, offer existing private projects, naming a new private project and explicit Household. Explain scope and permanence. Never infer a shared choice from private input. Show project and state in agent detail, project on contact reviews and comprehensible owner-only activity. Add pause and resume to the project detail on terminal profiles with a confirmation explaining effects and affected scope. Keep controls available for paused projects. Match existing Solid and CSS Module patterns.
- [ ] Exercise an actual terminal start, project isolation, pause and fresh approval using the local dashboard, including narrow-screen and keyboard checks. Preserve demo and persistent no-composer coverage. Run npm unit tests, build and Playwright. Commit.

### Task 4: Demonstrate and document isolation

**Files** — `internal/dashboard/mcp_process_test.go` or companion, `README.md`, `docs/agent-skills.md`, `docs/local-mcp.md`, `docs/roadmap/README.md` and current operator guides as needed.

- [ ] Extend a synthetic process or real client contract rehearsal proving a coding review works while a household agent cannot start with the reviewer or access that conversation. Check pause and stale access using real client operations. Run the focused test.
- [ ] Document project selection with matching synthetic examples, terminal approval action changes, migration and replacement advice, stop and resume effects and limits on forwarded content. Remove obsolete claims, link the spec and plan, update the roadmap without claiming live integrations, groups or directory access. Check links and commit.

## Completion

Run clean generation, dependency, Go test, vet and race checks, web unit tests, typecheck/build and browser tests. Verify a real previous-version profile upgrade. Review the branch as a whole before merging locally.
