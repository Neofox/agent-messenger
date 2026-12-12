# Persistent owner accounts implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Checked steps record the completed local rehearsal.

**Goal:** Give each synthetic owner independent, recoverable passkey access to a persistent local dashboard.

**Architecture:** Store authentication state in the registry that owns the existing agents. A Go WebAuthn verifier handles ceremonies and the loopback service authenticates each owner action. SolidJS mounts the existing dashboard only in the selected, verified mode.

**Tech Stack:** Go, SQLite WAL, sqlc, go-webauthn v0.18.2, SolidJS, TypeScript, Vite, CSS Modules and Playwright virtual authenticators.

**Spec:** [Persistent owners](../specs/2026-12-13-owner-passkeys-design.md)

## Global Constraints

- Keep both modes synthetic, on IPv4 loopback, with no external runtime services, remote agents, personal data or public deployment.
- Use Go 1.27.4, SQLite WAL, sqlc 1.31.1, SolidJS, TypeScript, Vite and plain CSS Modules.
- Use real WebAuthn verification in Go. Test with isolated virtual authenticators. Do not enroll a personal device, change system trust or create a real account.
- Never persist raw session, setup, recovery, owner or agent secrets. Never log passkey payloads, codes, cookies or message text. The operator's initial code display and the owner's recovery screen are deliberate single disclosures.
- Keep the existing mailbox, rehearsal and disposable dashboard usable independently.
- Use the two synthetic owners alex and sam. Issue 32 random bytes per secret with unpadded base64url and store SHA-256 digests. Use separate public IDs. Setup codes last 15 minutes, ceremonies up to 5 minutes (setup also ends at the setup code deadline) and sessions 12 hours. Recheck visible sessions every 30 seconds.
- No owner picker, URL-based identity selection or fallback to demo in persistent mode. Refuse unverified or stale access. Preserve agent and message decisions across restart.

## Review Focus

- A failed start, second process or partially initialized directory must never erase data or restore a revoked key.
- Competing ceremonies, old sessions and previously issued challenges must not undo a completed recovery.
- A signed-in browser visiting the other owner’s URL or submitting an old tab's action must see no private data from that owner.
- A rejected or canceled credential prompt must leave the previous grant usable and discard the provisional code.
- Session loss during a draft, modal or delayed request must remove private UI, with visible, keyboard-accessible recovery.

---

### Task 1 · Persist owner credentials and reopen the registry safely

**Files:** Extend `internal/identity/{schema.sql,queries.sql,dbgen/}`. Add `profiles.go`, `sessions.go` and accompanying tests in that package. Use existing immediate transactions.

**Interfaces:** All registry methods take context.Context first. `InitializeProfile(ctx) error` marks a freshly seeded two-owner registry with both owner and Muse IDs. `ResumeProfile(ctx) ([]RuntimeOwner,error)` returns Handle, Token, MuseID and SendKey strings. `Account(ctx,handle) (Account,error)` returns ID and Handle strings, Revision int64, CredentialID and CredentialJSON []byte. `CheckRecovery(ctx,handle,code string) (Account,error)` returns a matching enrolled account. `CommitPasskey(ctx,update PasskeyUpdate) (Session,error)` takes Handle, Kind, CredentialID, CredentialJSON, Revision and NextRecoveryDigest, with the same types as Account, Kind string and digest []byte. `ResolveSession(ctx,token string) (Session,error)` and `EndSession(ctx,token string) error`. Session has Handle, ID and Token strings plus Expires time.Time. No raw token from resolution. These are trusted Go operations. Task 2 verifies proof and code before commit.

- [x] Write TestResumeProfile and TestPasskeySessions. Expect `go test ./internal/identity` to fail on missing methods. Cover initial registration, duplicate credential IDs, one winner at equal revision, wrong recovery code, old revision denial, rollback, session expiry, end and recovery invalidating all old sessions only for that owner.
- [x] Implement profile marking and validation, digest-only runtime key rebinding and owner authentication rows. Only update existing active send grants. Fail if expected seeds or profile bindings are missing. No grant upsert on restart. Generate with `sqlc generate`.
- [x] Check current revision in every completion, advance on success, bind credential IDs uniquely, preserve recovery on login and rotate it on setup and recovery. Store session digests with absolute expiries, purge expired sessions and return a fresh secret after commit.
- [x] Test reopen with pending and active threads, disabled and revoked grants, preserved IDs, unchanged activity, durable sessions and a forced failure. Require `go test -race -count=3 ./internal/identity` and `go test ./...` to pass. Commit registry and tests.

### Task 2 · Verify passkeys and gate the local HTTP API

**Files:** Add `internal/dashboard/{auth.go,passkey.go,auth_test.go}` with focused helpers and tests as needed. Modify `http.go`, server handler literals, `go.mod` and `go.sum`. Keep profile startup and front end for later.

**Interfaces:** Use Task 1's registry methods in the identity package. Provide a private `newAccounts(registry *identity.Registry, host string) (*accounts, map[string]string, error)` for the exact localhost host:port and unclaimed setup codes. Add an optional accounts pointer to the existing handler. Use GET /api/session for both modes. Return {"mode":"demo"} for the disposable dashboard. Return {"mode":"accounts","owner":"","sessionId":""} when signed out and the same fields with the signed-in handle and a public session ID when authenticated. Persistent POST /api/auth/begin takes {kind,owner,code?} with kind setup, recover or login. Only setup and recover take code. Respond with {flowId,publicKey,recoveryCode?}. The publicKey object is the inner creation or request options in WebAuthn JSON and only creation includes recoveryCode. Use publicKey.timeout in milliseconds for the remaining time to save the code and respond to the credential prompt. Each attempt has a public flowId and its own protected HttpOnly cookie. POST /api/auth/finish requires the matching cookie and X-Owner-Flow header containing flowId. It takes the WebAuthn credential JSON directly and returns the current session response with a fresh session cookie. POST /api/auth/logout takes {} and returns the signed-out response. Send X-Owner-Session with the public session ID on logout and all persistent owner API calls. Require the secret cookie too. Return 401 on missing, invalid or replaced sessions. Return a bodyless 500 on unexpected storage failure. Reject cross-owner paths. No HTML redirects, user enumeration endpoint or automatic retries.

- [x] Write tests for mode, exact host and origin, owner isolation, unauthenticated requests, wrong codes, expired or repeated flows, logout and replay. Run `go test ./internal/dashboard` to see the missing behavior.
- [x] Use github.com/go-webauthn/webauthn v0.18.2 for registration and named login, RP localhost, pinned HTTP origin including port, verification and discoverable registration required, opaque user ID and no identifying attestation. The local browser posts WebAuthn JSON. Do not implement custom cryptography. Exclude current credential during replacement. Persist the verified credential including counter. Reject invalid signatures, stale state, mismatched handles and clone warnings. Never trust caller-supplied session state.
- [x] Bound outstanding flows to 128, bind to a random one-use browser cookie and the verified operation and account revision, consume before verification and prune expired flows. Generate a provisional recovery secret on authorized setup or recovery, retain only its digest. Never replace an enrolled account via setup.
- [x] Require a protected browser cookie before enrollment or sign-in and return 428 if it is missing. Keep exact JSON and origin checks, the 4 KiB owner action limit and at most 64 KiB for credential completion. Use port-specific Secure HttpOnly SameSite=Strict host cookies. Serialize authenticated reads and commands against session invalidation. Preserve the old demo API. Confirm `go test -race -count=3 ./internal/dashboard` and `go test ./...` pass. Commit verifier, handler, dependencies and tests.

### Task 3 · Add opt-in persistent startup

**Files:** Update `internal/dashboard/{server.go,service.go}`, add `persistent.go` and tests, extend `internal/identity/registry.go` with existing-only validation, update `cmd/dashboard/main.go` and command tests if useful.

**Interfaces:** `dashboard.StartPersistent(assets fs.FS, dir string, port int) (*Server,map[string]string,error)` creates a new profile via NewService then InitializeProfile, or reopens via ResumeProfile. Use newAccounts and the existing embedded dashboard. No arguments keeps the disposable demo. With `-data DIR`, serve http://localhost:7373 by default. Allow `-port 0` for an automatic port. Restrict persistence to Linux and macOS. Reject unsupported platforms and port 80 before opening the profile. Print URL first then one line per unclaimed handle as `Setup alex CODE` or `Setup sam CODE`. Never emit secrets to ordinary server logs.

- [x] Test restart, two processes, unrecognized paths, missing/corrupt profile, symlinks, startup failure, safe permissions and unchanged demo cleanup. Establish failure with `go test ./internal/dashboard`.
- [x] Use a dedicated owner-only directory, keep an exclusive process lock through close and reject unsafe inputs before opening SQLite. Bind only 127.0.0.1, advertise localhost, and avoid generating credentials on a failed bind or lock. Never delete a persistent directory. Ensure the lifetime lock also protects the raw registry and the actual profile file checks, not only an incidental path name. Fail closed on mismatched state, never recover by starting the disposable service.
- [x] Verify active sessions and actual held or active threads survive a restart without reintroducing removed permissions. Run `go test -race -count=3 ./internal/dashboard` and `go test -tags dashboard ./...` with the built site. Commit startup and tests.

### Task 4 · Build the owner sign-in and recovery UI

**Files:** Update `web/src/{main.tsx,api.ts,workspace.ts}`, affected copy, CSS Modules and tests. Add `Account.tsx`, `Account.module.css` and passkey request helpers. Update web package and lock for bundled webauthn-polyfills 0.1.7 if needed.

**Interfaces:** Use GET /api/session for both modes. Return {"mode":"demo"} for the disposable dashboard. Return {"mode":"accounts","owner":"","sessionId":""} when signed out and the same fields with the signed-in handle and a public session ID when authenticated. Persistent POST /api/auth/begin takes {kind,owner,code?} with kind setup, recover or login. Only setup and recover take code. Respond with {flowId,publicKey,recoveryCode?}. The publicKey object is the inner creation or request options in WebAuthn JSON and only creation includes recoveryCode. Use publicKey.timeout in milliseconds for the remaining time to save the code and respond to the credential prompt. Each attempt has a public flowId and its own protected HttpOnly cookie. POST /api/auth/finish requires the matching cookie and X-Owner-Flow header containing flowId. It takes the WebAuthn credential JSON directly and returns the current session response with a fresh session cookie. POST /api/auth/logout takes {} and returns the signed-out response. Send X-Owner-Session with the public session ID on logout and all persistent owner API calls. Require the secret cookie too. Return 401 on missing, invalid or replaced sessions. Return a bodyless 500 on unexpected storage failure. Reject cross-owner paths. No HTML redirects, user enumeration endpoint or automatic retries.

- [x] Test failed session discovery, session replacement, no stale writes, recovery cancellation, payload conversion and ignored late results. Establish failure with `npm --prefix web test`.
- [x] Offer explicit sign in, setup and recovery using named owners, native forms, accessible code handling, visible intent, keyboard focus and safe cancel. Display the provisional code only long enough to save and acknowledge it before calling credentials.create. Use credentials.get for login. Load the JSON serialization fallback when needed. No browser persistence, URL or logging of secrets. Keep current artwork and light/dark layout.
- [x] Key the entire workspace by session. Remove demo-only text and role switching for signed-in owners. Preserve version checks and clear sensitive content on session loss, failure and logout. Revalidate on focus, visibility and 30-second visible intervals. Make stale callbacks harmless. Explain failed verification and advise checking Messages or Activity before repeating a write with an uncertain outcome. Keep demo behavior intact.
- [x] Run `npm --prefix web test`, `npm --prefix web run build` and the existing browser tests. Verify the embedded UI. Commit frontend and tests.

### Task 5 · Rehearse and document the complete lifecycle

**Files:** Add `web/e2e/accounts.spec.ts` and a dedicated test fixture. Adapt `web/e2e/demo.ts` or Playwright settings as needed. Update `README.md`, `docs/roadmap/README.md` and verified defects only.

**Interfaces:** Exercise the actual tagged Go binary with `-data DIR -port 0` in a private test directory. Restart at the prior port. Capture initial codes in memory only. Use separate isolated Chromium contexts with CDP virtual authenticators, resident keys and user verification. No real devices, existing demo sessions or stored test credentials.

- [x] Add real-browser checks for enrollment, login, logout, unauthorized access, recovery and code replay, replaced authenticator, stale session, fresh sign-in and cross-owner isolation. Test cancellation, a lost response after a committed send, messages and grant persistence across process restart. Check startup output through EOF for unexpected lines. Exercise at least one keyboard, phone and axe flow. Establish a failing negative control. Avoid exposing secrets in logs or test artifacts.
- [x] Resolve any integration defects with regression tests. Document startup, trust limits, session lifetime, lost factors, offline storage, test method and remaining work. Link the design and plan and preserve all previous demos.
- [x] Run frontend tests, build and complete browser suite, `go vet -tags dashboard ./...`, `go test ./...`, `go test -tags dashboard -race -shuffle=on -count=3 ./...` and `sqlc generate` with a clean generated diff. Commit tests and documentation.
