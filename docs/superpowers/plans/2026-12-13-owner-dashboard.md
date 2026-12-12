# Local owner dashboard implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox syntax (`- [ ]`) for tracking.

**Goal:** Make the local identity registry usable through a responsive dashboard for synthetic owners.

**Architecture:** Go serves an embedded SolidJS build and a same-origin JSON API. Each process owns a disposable registry shared by browser tabs. The client reloads authoritative owner snapshots after changes.

**Tech Stack:** Go 1.27.4, SQLite, sqlc 1.31.1, SolidJS, TypeScript, CSS Modules, Vite, npm and Playwright.

**Spec:** [Owner dashboard](../specs/2026-12-13-owner-dashboard-design.md).

## Global Constraints

- Serve only a temporary synthetic demo on IPv4 loopback. Never connect a real agent or mount the mailbox or pilot routes.
- Keep owner, invitation and agent secrets in Go. Expose no raw secrets, digests, database paths or driver errors in HTTP, client state, audit events or logs.
- Use Go 1.27.4, SQLite WAL and sqlc 1.31.1. Use SolidJS, TypeScript, Vite and plain CSS Modules. Bundle all assets locally.
- The owner picker is a simulation. Keep Alex and Sam distinct across requests and tabs. Switching owners must clear the old view and pending actions.
- Registration authenticates an identity only. It grants no contacts, conversation access or permission to run tools.

## Review Focus

1. A pending or disabled agent still has stored key digests. Verify all its effective scopes are off in Task 1.
2. Two tabs can submit a decision against one version. Accept exactly one and reject the other in Tasks 1 and 4.
3. Foreign origins, non-loopback hosts and malformed action bodies must cause no state change. Test in Task 2.
4. A late response must never restore an earlier owner's controls. Test in Tasks 3 and 4.
5. A mobile or keyboard user can lose focus after approving, filtering or dismissing an action. Verify navigation and recovery in Task 4.

---

## Shared contract

The API uses `GET /api/owners/{owner}` and `POST /api/owners/{owner}/actions`, with `owner` equal to `alex` or `sam`. A successful response is a full JSON snapshot. Fields are `owner` (handle), `version` (integer count of owner events), `agents` and `events` (arrays). Each agent has `id`, `name`, `address`, `status` (`active`, `pending` or `disabled`) and three effective booleans `read`, `send`, `listen`. Events in ascending order have `sequence`, `at` (UTC RFC3339), `kind`, `agentId`, `name`, `scope` as in the registry. Never return secrets.

Every action includes `version` and `kind`. An `invite` takes `name` and performs a simulated claim. An `approve` or `disable` takes `agentId`. A `rotate` or `revoke` takes `agentId` and `scope` (`read`, `send` or `listen`). Rotation also restores a revoked key. Return 409 if stale, 403 on registry denial, 400 on malformed input, 404 for unknown routes/owners. HTTP failures have fixed or empty bodies. A client must reconcile stale or uncertain state before further edits.

Run tests before each path-scoped commit. Preserve `go test ./...` with no built frontend. The `dashboard` Go build tag enables only the embedded bundle and executable. Use a fresh private directory for all fixtures. CLI commands assume the repository root.

### Task 1 · Owner-scoped inventory and actions

**Files:** Modify `internal/identity/queries.sql`, regenerate `internal/identity/dbgen`, add `inventory.go` and `inventory_test.go` in that package. Add `internal/dashboard/service.go` and `service_test.go` with focused helpers as needed.

**Interfaces:** Use `identity.Registry` and add `Agents(ctx context.Context, ownerToken string) ([]AgentState, error)`. Add `dashboard.NewService(ctx context.Context, registry *identity.Registry) (*Service, error)`, methods `Snapshot(ctx context.Context, owner string) (Snapshot, error)` and `Apply(ctx context.Context, owner string, action Action) (Snapshot, error)`. Follow the shared contract with exported Go structs, matching JSON tags and fixed errors that HTTP can distinguish. Caller owns the registry.

- [ ] Add `TestAgents`, `TestDemoOwners`, `TestDashboardActions` and `TestStaleDecision`. Check isolation, pending and disabled grants, zero-key agents, simulated claims, wrong owner, invalid or duplicate names, all actions, event version, secret omission and competing edits against the same version.
- [ ] Run `rtk go test ./internal/identity ./internal/dashboard`. Expect missing interfaces.
- [ ] Implement inventory and serialized demo reads and writes. Use the exact fixtures from the design. Each invite creates a pending agent via the existing registry. Regenerate with `rtk sqlc generate`.
- [ ] Run `rtk go test -race -shuffle=on -count=3 ./internal/identity ./internal/dashboard` and `rtk go test ./...`. Expect clean results and unchanged mailbox queries.
- [ ] Commit registry and dashboard changes with subject `Expose owner inventories and versioned synthetic dashboard actions`.

### Task 2 · Run a private, disposable server

**Files:** Add `internal/dashboard/{http.go,server.go,http_test.go,server_test.go}`, tagged `web/assets.go` and `cmd/dashboard/main.go`.

**Interfaces:** Use Task 1 service and an `fs.FS` containing a built site. Implement `dashboard.Start(assets fs.FS) (*Server, error)`, `URL() string`, `Close() error` and failure signaling as needed. Serve exactly the shared contract and built site files. The CLI takes no arguments, prints a single loopback URL with a demo reset notice and stops on interrupt or termination.

- [ ] Test the service with real loopback HTTP and a small in-memory filesystem. Verify Host and Origin enforcement, methods, content type, body limits, malformed and extra fields, unknown owners, versions, no secret-bearing diagnostics, asset confinement and cleanup on exit or startup failure.
- [ ] Run `rtk go test ./internal/dashboard`. Expect missing server.
- [ ] Bind only `127.0.0.1:0`, require exact Host and matching Origin for POST, refuse foreign Origins, set CSP, no-store and timeouts. Allow no cross-origin reads or framing. Close sockets and SQLite before removing only the private directory. Embed built assets via Go build tags. Exercise the tagged build with temporary test assets if needed.
- [ ] Run `rtk go test -race -count=3 ./internal/dashboard` and `rtk go test ./...` with no built site. Require all checks to pass.
- [ ] Commit the service, embedded asset adapter and command with subject `Serve the synthetic owner dashboard on loopback`.

### Task 3 · Build the SolidJS owner workspace

**Files:** Create `web/package.json`, lockfile, TS and Vite config, `web/index.html`, `web/src/` components, state/API modules, tests, local artwork and `*.module.css`. Leave `web/assets.go` intact. Exclude generated bundles, dependencies and test artifacts.

**Interfaces:** Use the shared API contract. Provide npm scripts `build` (typecheck plus Vite), `test` (noninteractive) and `start` (build and run Go with the dashboard tag). Use a relative same-origin API and local fonts/icons. Support the two simulated accounts and refresh their authoritative snapshots.

- [ ] Write frontend tests for owner selection, stale responses, filters, invite validation and controlled mutations. Set up the minimal SolidJS/Vite and test dependencies with a lockfile.
- [ ] Run `rtk npm --prefix web test`. Expect missing client behavior.
- [ ] Build the roster, profile, grants, invitations, approvals, owner selector, confirmations and filtered activity per design. Group by state with pending first. Include loading, empty and error states, disabled actions during writes, clear recovery, keyboard and phone flows. Keep the selected account on refresh without storing secrets. Use the original pixel artwork and restrained violet palette.
- [ ] Run `rtk npm --prefix web test`, `rtk npm --prefix web run build` and `rtk go test -tags dashboard ./...`. Verify the actual embedded page in a local browser.
- [ ] Commit the frontend with subject `Build the SolidJS agent roster, approvals and private activity views`.

### Task 4 · Check real browser workflows and document the demo

**Files:** Add Playwright configuration and browser tests under `web/`, update npm scripts and lockfile as needed. Adjust affected client files for verified usability issues. Update `README.md`, `docs/roadmap/README.md` and generated output ignores as needed.

**Interfaces:** Run against the real embedded service from Task 2, using the UI built in Task 3. Expose `npm --prefix web run test:e2e` after a production build. Never mutate any existing dashboard instance. Stop all test servers.

- [ ] Write real-browser tests for a desktop and phone. Cover invite through approval, key controls, cancellation and permanent disablement, refresh, isolation after switching owners, activity, conflicting tabs, keyboard/focus, errors and horizontal overflow.
- [ ] Run the new tests on a fresh local server. Verify assertions catch an intentionally missing behavior or a negative control. Restore the control.
- [ ] Resolve reproducible problems, document install, build, start, local access limits, disposal, use and remaining roadmap items. Link the new design and plan. Keep all previous demos and links.
- [ ] Run the frontend suite, build, browser suite, `rtk go vet -tags dashboard ./...`, `rtk go test ./...` and `rtk go test -tags dashboard -race -shuffle=on -count=3 ./...`. Verify SQL regeneration has no diff. Require a clean exit and no failed assertions.
- [ ] Commit browser tests and documentation with subject `Verify and document the local owner dashboard`.
