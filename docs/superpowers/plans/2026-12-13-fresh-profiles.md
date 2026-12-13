# Fresh profile implementation plan

**Goal** — Replace the pre-release upgrade paths with one supported setup for persistent terminal owners.

**Spec** — [Fresh owner profiles](../specs/2026-12-13-fresh-profiles-design.md)

**Architecture** — Use independent changes against a single contract. Keep sqlc and schema in the registry, account lifecycle and mode selection in the Go service, terminal address checks in the client, and rendering in SolidJS with CSS Modules.

### Task 1: Current registry

- [ ] Start with failing storage and authorization tests in `internal/identity`. Consolidate schema, retire upgrades, bind owners without simulated agents and disallow mixed routes. Regenerate sqlc and run registry checks.

### Task 2: Current client

- [ ] Cover previously reserved terminal names and self-contact rejection. Simplify address handling in `internal/agentclient`, CLI, MCP and OpenAPI. Run client and command tests.

### Task 3: Separate dashboard modes

- [ ] Test empty persistent profiles, old format rejection, terminal contact and restart. Split fresh accounts from demo seeding in `internal/dashboard`. Replace historical contact fixtures and preserve private owner actions. Run Go dashboard checks.

### Task 4: Persistent admin views

- [ ] Test empty and populated owner snapshots, exact projects, registered Muse names and administrative actions. Remove mixed mode assumptions in `web`. Preserve demo coverage. Run browser, unit and production builds.

### Task 5: Verify and publish

- [ ] Refresh current guides, independently review each area, run full integration checks, and confirm a pre-change profile is rejected without changing it. Merge and push main after verification.
