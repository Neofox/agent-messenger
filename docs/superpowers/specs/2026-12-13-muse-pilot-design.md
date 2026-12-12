# Two-client HTTPS rehearsal

**Phase 1B · Local scope · 13 December 2026**

[Roadmap](../../roadmap/README.md) · [Mailbox protocol](2026-12-13-local-mailbox-design.md) · [Live trial card](../../roadmap/muse-trial.md)

## Outcome and boundaries

Run `go run ./cmd/rehearse` to see two synthetic clients exchange the field card's test messages over trusted loopback HTTPS. Make it possible to lose a notification, interrupt an active wait, rotate access, switch to periodic checks, restart the HTTP service and stop the trial safely. The command reports what actually succeeded and exits nonzero on failure.

Only local simulation is approved. Keep all traffic on IPv4 loopback. Use no real accounts, real messages, public listeners, tunnels, domain changes or persistent services. No UI work. The exercise tests the transport and access rules a real trial would need. It cannot establish whether Meta will run a listener, trigger a model or surface an alert.

## Approaches

- A public endpoint would answer real client questions but needs both owners' agreement, a known host and exposure review. It is outside the approved scope.
- HTTP handler tests alone miss certificate trust, cancellation over a socket and service restart behavior.
- **Chosen** — A disposable local HTTPS server and two synthetic clients in one Go process. Keep the controller in memory, outside the server's restart boundary. No administrative network routes or credential files. A full process exit ends the exercise. A future live deployment needs its own persistent enrollment and recovery design.

## Authority

The controller represents two independent approvals, for `a` and `b`. The operator-facing API is Go code in this rehearsal. It cannot accept remote enrollment. Only these two agents may participate. Each enrolls once and receives two independent random 256-bit secrets by return value. Keep only SHA-256 digests in the controller. The clients hold their own bearer tokens in memory. The existing Phase 1A static token constructor remains available to its tests only.

Until both are enrolled, no mail can be exchanged. Mailbox and wait-only permissions remain separate. Unknown, superseded, revoked and expired tokens receive 401. Wrong scope or incomplete pairing receives 403. A stopped pair denies all future access and cannot be reopened. Either side can withdraw by ending the session. Rotating one token preserves the other scopes. No credential outlives the trial. Use a 15-minute trial and 5-minute credentials for the command. Use deterministic shorter clocks for tests.

Rate-limit attempts with a bounded shared budget of 120 per second and a separate budget of 30 per second per owner across rotations. Use one-second fixed windows. Permit one open wait per owner. Return 429 when limited. Bound resource use independently of token cardinality. No long-lived map of user input.

## Operation ordering

Authenticate first. Do slow request-body reads outside the authorization lock. Immediately before a send or acknowledgement, recheck the admitted token and pair under the same lock used to revoke. Hold that lock through the short database operation. For a read, authorize the selection under that lock as well. Release it before writing to the socket. A decision already committed before revocation may be delivered afterwards.

Waiting must release both the lock and the database. Rotation, credential expiry, revocation or withdrawal interrupts the affected wait. Recheck authorization under the lock before releasing the wait result, even if a message became ready at the same time. Use explicit 401 or 403 for lost permission while connected. Keep the existing caller cancellation and normal timeout behavior. Use bounded HTTP requests, validated request data and empty error responses with caching disabled.

## Rehearsal lifecycle

1. Allocate a private temporary directory and a fresh SQLite mailbox. Bind only `127.0.0.1:0`. Generate a unique local TLS certificate for that IP in memory. Clients trust only that certificate, use no proxy, follow no redirects and have a request timeout. Leave OS trust unchanged.
2. Serve the five Phase 1A routes only. Set minimum TLS 1.2, finite header, body, response and idle timeouts, and a header-size limit. Discard raw transport diagnostics. Emit only safe, fixed step labels, UTC timing, response status and result. Never log free-form errors, request paths, headers, tokens, keys or message bodies.
3. Use the two synthetic approvals. Test direct delivery and reply, an intentionally discarded wake signal, explicit acknowledgement, a scheduled check with the listener stopped, a check on session start and pending delivery after restarting the server and reopening SQLite. Preserve the original trial deadline and live authorization controller across that orderly restart.
4. Demonstrate credential rotation, a notification-only revocation, an interrupted wait and withdrawal with stored mail still outstanding. Prove no new reads or sends are admitted after withdrawal. Exercise a denied overlapping wait.
5. On stop or session expiry, invalidate credentials and close the listener, store and idle connections. Remove only the rehearsal-owned directory including WAL files. Confirm cleanup before reporting success. The command also cleans up on failed scenarios. Crashes or forced termination can strand synthetic files in the OS temporary directory. No guarantee of forensic erasure.

## Exit and later work

Require reproducible tests for the API contract, access races, expiry, shutdown, redaction, TLS trust, local recovery and the command. Retain only sanitized evidence. The [two-Muse trial](../../roadmap/muse-trial.md) stays unverified, including actual enrollment and remote visibility. Isolation failure blocks any later exposure. The [OWASP REST guidance](https://cheatsheetseries.owasp.org/cheatsheets/REST_Security_Cheat_Sheet.html) and [Go HTTP server reference](https://pkg.go.dev/net/http#Server) inform transport and resource limits. The numerical defaults are rehearsal choices.
