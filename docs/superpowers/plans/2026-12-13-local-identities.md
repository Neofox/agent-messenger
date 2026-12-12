# Local identities implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox syntax (`- [ ]`) for tracking.

**Goal:** Let two simulated owners independently enroll and manage durable agent identities, with a runnable offline demonstration.

**Architecture:** A file-backed registry in `internal/identity` owns transactions, authentication and audit. An isolated `cmd/identities` uses that package. There is no change to the five mailbox routes.

**Tech Stack:** Go 1.27.4, modernc.org/sqlite, sqlc 1.31.1 and standard library tests.

**Spec:** [Local owners and agent invitations](../specs/2026-12-13-local-identities-design.md).

## Global Constraints

- Use Go 1.27.4, SQLite WAL, modernc.org/sqlite and sqlc 1.31.1. Keep the existing mailbox and rehearsal independent.
- Use synthetic local data only. No network listeners, remote services, real accounts or changes to operating system trust.
- Never put plaintext secrets in SQLite, diagnostics, command arguments, environment variables or audit events. Use fixed errors.
- Every mutation and its audit event must commit in one transaction. Denials leave state unchanged.

## Review Focus

1. Two simultaneous bootstraps must never replace an owner. Test independent SQLite handles in Task 1.
2. Two claims, or a claim at the expiry instant after a restart, must never grant extra credentials. Test both in Task 2.
3. A failed audit write must roll back the matching state change. Force a database failure in Tasks 1–3.
4. Disablement must survive a new process and defeat stale keys. Test fresh process access in Task 3.
5. A broken output stream must leave the demonstration directory empty. Test in Task 4.

---

## Files and conventions

Keep the four tasks in order. Use context as the first argument on registry operations. Each SQL change includes `internal/identity/queries.sql` or `schema.sql` as needed, regenerated `internal/identity/dbgen` and a check for zero mailbox changes. Run `rtk sqlc generate` with the pinned CLI on PATH. Use private temporary directories, deterministic time and bounded concurrency in tests. Run `rtk go test ./...` before each scoped commit.

### Task 1 · Store the owner pair and private audit history

**Files:** Add a second generation target in `sqlc.yaml`. Create `internal/identity/{schema.sql,queries.sql,dbgen/,registry.go,registry_test.go}`. Separate shared helpers or audit code if useful.

**Interfaces:** `Open(path string) (*Registry, error)`, `(*Registry).Close() error`, `Bootstrap(ctx context.Context, first, second string) ([2]Owner, error)`, `Audit(ctx context.Context, ownerToken string) ([]Event, error)`. Owner has string fields ID, Handle and Token. Event has Sequence int64, At time.Time (UTC), Kind, AgentID, Name and Scope strings. Use empty strings for inapplicable values. Use stable `ErrDenied` for authorization failure. Internally share name validation, ID and token helpers, owner lookup, transaction and audit helpers. Allow a package-private clock for tests.

- [ ] Write `TestBootstrap`, `TestBootstrapConcurrent`, `TestOwnerAudit` and `TestBootstrapRollback`. Check duplicate, invalid and 32/33-character names, two independent sessions, invalid token denial, one winner across two handles, private ordered events and unchanged IDs on reopen. Force audit failure with a SQLite trigger and retry after removing it.
- [ ] Run `rtk go test ./internal/identity`. Expect a missing registry.
- [ ] Implement owner and audit storage, two-owner bootstrap with an `owner_created` event per owner, and reusable transaction helpers. Use WAL, per-connection foreign keys, finite busy timeout and serialized writes before validation of mutable state. Use random IDs of at least 128 bits and 256-bit tokens, store only SHA-256 token digests. Generate the queries.
- [ ] Run `rtk go test -race -count=3 ./internal/identity` and `rtk git diff --exit-code -- internal/mailbox`. Require three clean passes and no mailbox diff.
- [ ] Commit the generation config and registry paths with subject `Persist two local owners and their isolated audit trails`.

### Task 2 · Issue, claim and approve invitations

**Files:** Add `internal/identity/{invitations.go,invitations_test.go}`, a focused credentials file if needed and the registry SQL changes.

**Interfaces:** Use the existing Registry, owner token, Event, clock and transaction helpers. Add `Invite(ctx context.Context, ownerToken, name string) (string, error)`, `Claim(ctx context.Context, invitation string) (Agent, Keys, error)`, `Approve(ctx context.Context, ownerToken, agentID string) error`, `Authenticate(ctx context.Context, token, scope string) (Agent, error)`. Agent has string ID, OwnerID and Address. Keys has string Read, Send and Listen. The only scope strings are `read`, `send` and `listen`. Add events `invited`, `claimed` and `approved` with agent name and, once claimed, ID.

- [ ] Write `TestInvite`, `TestClaimRace`, `TestClaimRollback` and `TestApproval`. Exercise a replaced invitation, rejection exactly ten minutes after issue across reopen, simultaneous claims through independent connections, forced audit failure and retry, same name with two owners, duplicate registration denial, pending keys denied, wrong owner or key type denied, all three scopes after approval, and no secret bytes in SQLite.
- [ ] Run `rtk go test ./internal/identity -run 'Test(Invite|Claim|Approval)'`. Expect missing invitation methods.
- [ ] Add owner-bound invites, atomic consumption and pending agent creation, owner approval and scoped authentication. Derive the address from the stored owner and name. Do not accept caller-supplied ownership. Regenerate queries.
- [ ] Run `rtk go test -race -shuffle=on -count=3 ./internal/identity`. Require one successful claim in every race, no retries after consumption and no partial state.
- [ ] Commit only the identity files with subject `Claim one-time invitations and require owner approval`.

### Task 3 · Rotate, revoke and disable an agent

**Files:** Create `internal/identity/{lifecycle.go,lifecycle_test.go}` and update registry SQL and authentication as needed.

**Interfaces:** Consume Bootstrap, Audit, Invite, Claim, Approve, Authenticate, Agent and Keys. Add `Rotate(ctx context.Context, ownerToken, agentID, scope string) (string, error)`, `Revoke(ctx context.Context, ownerToken, agentID, scope string) error`, `Disable(ctx context.Context, ownerToken, agentID string) error`. Audit a successful change as `rotated`, `revoked` or `disabled`. Include the agent ID and name plus scope for rotation and revocation.

- [ ] Write `TestKeyLifecycle`, `TestDisable`, `TestRotateRollback` and `TestFreshProcess`. Check all scopes independently, wrong owner, invalid scope, pending denial, rotation after revocation, failed audit preserving the old key, permanent disablement and address reservation. Pass synthetic credentials via stdin to a bounded test subprocess. It must reopen the same file and check used invitations, live and invalid keys, disabled status, stable IDs, ordered isolated events and redaction.
- [ ] Run `rtk go test ./internal/identity -run 'Test(KeyLifecycle|Disable|Rotate|FreshProcess)'`. Expect missing controls.
- [ ] Implement ownership and status checks in the same transaction as each change. Reject repeated no-op revocations and disablements. Regenerate queries. Neither a new key nor approval can restore a disabled identity.
- [ ] Run `rtk go test -race -shuffle=on -count=3 ./internal/identity`. Require clean restart, rollback and isolation results.
- [ ] Commit the registry changes with subject `Make scoped credential changes and agent disablement durable`.

### Task 4 · Demonstrate two independent owners locally

**Files:** Add `cmd/identities/{main.go,main_test.go}` and optional scenario helper. Update `README.md` and `docs/roadmap/README.md`.

**Interfaces:** Consume all three earlier tasks through the public registry API. Use `run(out io.Writer) error` and an argument-free `go run ./cmd/identities`. End with a fixed cleanup result. A failed assertion, argument or write must return a failing exit status. No user-controlled text or secrets in output.

- [ ] Write `TestIdentities` and `TestOutputFailure`. Assert the exact sequence of sanitized results, zero leftover files, an untouched sibling, and cleanup before a failing write. Include the two synthetic addresses and scoped audit evidence.
- [ ] Run `rtk go test ./cmd/identities`. Expect missing runner.
- [ ] Demonstrate approval for `@alex/muse` and `@sam/muse`, denial of a pending third agent, replay and cross-owner denial, rotation, revocation, permanent disablement, unaffected owner access, reopen and independent audit inspection. Use a disposable private directory and finish cleanup before printing. Document persistence boundaries and reproduction. Keep passkeys, owner recovery, pairing and real Muse results open. Link the design and plan.
- [ ] Run `rtk go run ./cmd/identities`, `rtk go run ./cmd/rehearse`, `rtk go vet ./...` and `rtk go test -race -shuffle=on -count=3 ./...`. Require all checks to pass. Regenerate SQL and require a clean diff against committed query packages.
- [ ] Commit the command and documentation with subject `Demonstrate local identity enrollment and isolation`.
