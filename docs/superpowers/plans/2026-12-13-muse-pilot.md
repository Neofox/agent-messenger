# Local HTTPS pilot implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox syntax (`- [ ]`) for tracking.

**Goal:** Run a self-contained, disposable two-client rehearsal that verifies the mailbox, scoped access and shutdown under realistic HTTPS conditions.

**Architecture:** The five existing routes admit a request and recheck its authority at the point of use. An in-process controller survives server restarts. The local runner owns a private temporary directory, an ephemeral TLS identity and the synthetic clients.

**Tech Stack:** Go 1.27.4, existing SQLite store, Go standard library.

**Spec:** [Pilot design](../specs/2026-12-13-muse-pilot-design.md) and [wire contract](../specs/2026-12-13-local-mailbox-design.md).

## Global Constraints

- Only local simulation is approved. Keep all traffic on IPv4 loopback.
- Use no real accounts, real messages, public listeners, tunnels, domain changes or persistent services.
- No administrative network routes or credential files.
- Never log free-form errors, request paths, headers, tokens, keys or message bodies.
- Keep the existing caller cancellation and normal timeout behavior. No changes to the five public routes or the database schema.

## Review Focus

1. A slow uploader loses access before commit. Test this in Tasks 1 and 2.
2. A ready notification races with withdrawal. Test reauthorization and actual cancellation in Tasks 1 and 2.
3. Credential rotation must preserve owner rate budgets. Test this in Task 2.
4. Restart must preserve the original deadline and queue. Test this in Task 3.
5. Expiry and early scenario failures must clean up the private directory. Test this in Tasks 3 and 4.

---

## Files and workflow

Keep authorization hooks in `internal/api`, the in-memory gate and HTTPS lifecycle in `internal/pilot`, and the executable in `cmd/rehearse`. Use `t.TempDir`, bounded contexts, deterministic barriers or `testing/synctest` for clocks. Run the whole suite before each path-scoped commit.

### Task 1 · Recheck authority before every protected operation

**Files:** Create `internal/api/access.go` and `access_test.go`. Modify `internal/api/handler.go` and `wait.go`.

**Interfaces:** Add `type Admit func(ctx context.Context, token string, waitOnly bool) (Grant, int)`. A grant has fields `Agent string`, `Context context.Context`, `Do func(func()) int`, `Release func()`. A zero status admits, otherwise return the empty HTTP error. `Do` executes a short protected callback or returns a denial without calling it. `NewAuthorized(store *mailbox.Store, admit Admit, timing Timing) http.Handler` serves all five operations. Keep `New` compatible for Phase 1A fixtures.

- [x] Write `TestGuardedSend` and `TestGuardedWait`. Pause a valid body after admission, invalidate the grant and finish the body. Expect 401 and zero pending. Deny a ready result at the final check and expect empty 403. Assert denied read, inbox and ack reveal nothing, mutations are absent and each acquired grant is released once.
- [x] Run `rtk go test ./internal/api -run TestGuarded`. Expect missing grant interfaces.
- [x] Implement admission and guard the DB operation for each mailbox route. Keep parsing and socket writes outside `Do`. Poll on the grant context outside the guard, then recheck before returning the result including cancellation. Preserve no-store and fixture behavior.
- [x] Run `rtk go test -race ./internal/api`. All old and new tests must pass.
- [x] Commit `internal/api` with subject `Recheck mailbox authorization at commit and notification delivery`.

### Task 2 · Control the two owners and live revocation

**Files:** Create `internal/pilot/gate.go` and `gate_test.go`.

**Interfaces:** Consume `api.Admit` and `api.Grant`. Add `NewGate(lifetime, tokenTTL time.Duration) (*Gate, error)`, `Credentials{Mailbox, Wait string}`. Methods on `*Gate` are `Admit` matching `api.Admit`, `Enroll(agent string) (Credentials, error)`, `Rotate(agent string, waitOnly bool) (string, error)`, `Revoke(agent string, waitOnly bool) error`, `Withdraw(agent string) error`, `Waiting(agent string) bool`, `Done() <-chan struct{}` and idempotent `Stop()`. Withdrawal terminates the pair and rejects further access while leaving the server available to verify denial. Stop or trial expiry also closes Done.

- [x] Add `TestEnrollment`, `TestRevocation`, `TestExpiry` and `TestLimits`. Reject unknown and duplicate owners. Assert 403 before the second enrollment, 401 on revoked, rotated or expired secrets, 403 on a wrong scope or withdrawn pair. One open wait per owner, 30 attempts per owner and 120 overall per one-second window, then 429. Test reset, rotation preserving counters and unknown-token traffic.
- [x] Use the actual handler with the gate. Hold an admitted upload, withdraw, then finish and assert no insert. Interrupt a long wait by rotation, revocation, expiry or withdrawal with no pending flag leaked. Test the other scope remains usable after single-key revocation.
- [x] Run `rtk go test ./internal/pilot`. Expect missing gate implementation.
- [x] Implement a synchronized gate, independent 256-bit secrets from crypto/rand, SHA-256 digests, immutable trial deadline and cancellable grants. Serialize the `Do` callback with control mutations. Use bounded counters. Ensure idempotent cleanup. Do not hold a lock while waiting or writing HTTP responses.
- [x] Run `rtk go test -race -count=3 ./internal/pilot`. All three runs must pass.
- [x] Commit the gate files with subject `Limit and revoke two-owner rehearsal credentials`.

### Task 3 · Serve disposable loopback HTTPS

**Files:** Create `internal/pilot/server.go` and `server_test.go`. Use a small sibling `tls.go` if needed.

**Interfaces:** Consume `*Gate`, `api.NewAuthorized` and `mailbox.Open`. Add `Start(gate *Gate) (*Server, error)`. Methods on `*Server` are `Client() (*http.Client, string)` returning a dedicated verifying client and its base URL, `Restart() error`, `Close() error` and `Done() <-chan struct{}`. Dispose clients on restart and reacquire them. Close also stops the gate. No listen, proxy or trust override flags.

- [x] Write `TestLocalTLS`, `TestRestart` and `TestCleanup`. Verify the IP and scheme, untrusted and mismatched client trust failure, successful verified TLS, no admin route, HTTP timeouts and unchanged OS trust. Verify the same pending ID after restart, stale credentials still refused and the old listener closed. Confirm expiry and stop close active waits and remove the exact private directory including sidecars.
- [x] Run `rtk go test ./internal/pilot -run 'Test(LocalTLS|Restart|Cleanup)'`. Expect no server implementation.
- [x] Generate a unique in-memory certificate for 127.0.0.1 and listen only on `127.0.0.1:0`. Use minimum TLS 1.2, bounded HTTP timeouts, custom trust roots, no redirects or proxy, no raw logs. Keep the gate and file on restart. On shutdown close HTTP before SQLite and then remove only owned files. Ensure errors reach callers and cleanup executes on failures.
- [x] Run `rtk go test -race -count=3 ./internal/pilot`. All checks must pass.
- [x] Commit the lifecycle files with subject `Serve and clean up a private HTTPS rehearsal`.

### Task 4 · Reproduce the field card safely

**Files:** Create `cmd/rehearse/main.go`, `main_test.go` and a focused client helper if useful. Update `README.md`, `docs/roadmap/README.md` and `docs/roadmap/muse-trial.md`.

**Interfaces:** Consume the gate and server from Tasks 2–3. Add `run(out io.Writer) error` to drive a complete exercise using real HTTPS requests. The entry point accepts no arguments, reports sanitized failures only and exits nonzero on failure.

- [x] Test `TestRehearsal` for both directions, deliberate lost notification, restart after read, retry, acknowledgement, periodic and session fallback, rotated/revoked token denial, interrupted open wait, overlapping wait 429, terminal withdrawal, shutdown and cleanup. Assert only fixed labels, UTC timing, safe statuses and results appear. Test an early failure still closes and removes data.
- [x] Run `rtk go test ./cmd/rehearse`. Expect missing runner.
- [x] Implement the bounded exercise using a 15-minute trial with 5-minute credentials and synthetic messages. Assert response contents privately. Separate simulated receipt from human visibility. Fail any unexpected result. Document prerequisites, limits, commands and remaining Phase 1B work.
- [x] Run `rtk go run ./cmd/rehearse`, `rtk go vet ./...`, `rtk go test ./...` and `rtk go test -race -shuffle=on -count=3 ./...`. Require a clean exit, all scenarios passing and no raw credentials or payloads.
- [x] Commit the command and docs with subject `Rehearse two-way HTTPS delivery and withdrawal locally`.

Leave the real-account field trial unverified. Do not connect a Muse or deploy any endpoint.
