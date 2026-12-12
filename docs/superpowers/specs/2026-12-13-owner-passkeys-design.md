# Persistent local owners and passkeys

**Phase 2.1 · 13 December 2026**

[Roadmap](../../roadmap/README.md) · [Dashboard](2026-12-13-owner-dashboard-design.md) · [Pairing](2026-12-13-muse-pairing-design.md)

## What changes

Alex and Sam can each enroll, sign in, lose a passkey, and recover their own synthetic account. The dashboard, scoped grants, message history and both consent decisions survive a normal shutdown and restart. The existing disposable dashboard stays available with its role picker and starts with an independent fresh registry each time.

An operator reset would make it possible to recover after losing both factors but would let the operator replace an owner's credential through the app. The chosen approach keeps a single high-entropy recovery code with each owner. Losing both the passkey and the code means losing access. The local operator still controls the files and can inspect the database.

## Constraints

- Keep both modes synthetic, on IPv4 loopback, with no external runtime services, remote agents, personal data or public deployment.
- Use Go 1.27.4, SQLite WAL, sqlc 1.31.1, SolidJS, TypeScript, Vite and plain CSS Modules.
- Use real WebAuthn verification in Go. Test with isolated virtual authenticators. Do not enroll a personal device, change system trust or create a real account.
- Never persist raw session, setup, recovery, owner or agent secrets. Never log passkey payloads, codes, cookies or message text. The operator's initial code display and the owner's recovery screen are deliberate single disclosures.
- Keep the existing mailbox, rehearsal and disposable dashboard usable independently.

## First run and restart

Support persistent profiles on Linux and macOS. On other platforms reject persistent startup before touching the directory and keep the disposable dashboard available. Require a dedicated private data directory. Create a missing directory with mode 0700. Reject an unsafe or unrelated directory, symlinks and a simultaneous second instance. On first run initialize an identified profile with the same synthetic agents as the demo. Fail closed on partial or mismatched state. Never reseed, erase or downgrade an existing profile on failure. Shutdown removes only temporary demo data.

On restart validate the same two owner and Muse IDs. Rebind fresh in-memory management credentials and only the still-present active Muse send keys in one registry transaction. Do not recreate revoked grants, enabled status, invitations, events or messages. Reopening must preserve active and pending conversations. A private profile stores public credential data and digests for session and code lookup.

Serve the persistent app only at an exact configured http://localhost port on a loopback socket. Reject port 80 because the browser omits the default port from HTTP origins. Use localhost as the relying party ID. Pin the full origin in the verifier. Require exact Host and mutation Origin, same-origin JSON, bounded bodies, no CORS, no caching and the existing restrictive CSP. Use Secure, HttpOnly, host-only, SameSite=Strict cookies with a port-specific name. Cookies are shared across localhost ports, so trust other services on this test machine. This is a local rehearsal. Production needs a dedicated HTTPS origin and new credentials.

## Owner flow

1. Print fresh one-use setup codes to the local operator terminal at startup only for owners without a passkey. Keep these in memory for at most 15 minutes. Restarting replaces any outstanding codes. Treat the terminal as sensitive.
2. Offer sign in, initial setup and recovery. A named owner plus the matching setup or recovery code starts registration. Show a fresh offline recovery code before the final passkey step. Require confirmation that it was saved. Explain that the new code activates only after successful registration. No automatic clipboard writes or local browser storage for secrets.
3. Require a discoverable, user-verified passkey with an opaque stable user handle. Check the correct challenge, origin, RP, user and signature with the Go library. Allow one credential per owner. Permit explicit passkey sign-in for an enrolled owner. Show clear retry guidance for cancellation, unsupported browsers and expired requests. Never fall back to the role picker in account mode.
4. A verified setup or recovery atomically replaces the public credential and recovery digest, invalidates all prior sessions for that owner and issues a fresh session. Preserve all of that owner's identities and decisions. Recovery cannot replace the other owner's key. A canceled, invalid or expired ceremony leaves the old passkey and recovery code usable. A completed ceremony invalidates any older in-flight attempt. Recovery removes server acceptance of the old passkey. It cannot delete a copy from another device.
5. Keep short-lived challenges in bounded process memory, bound to browser, action, owner and current credential generation. Consume a challenge once, including on failed verification. Expire sessions after 12 hours with no silent renewal. Store their digests and expiry durably. Sign out revokes the current session server-side. Reject stale cookies and cross-owner requests even if agent names and version counts coincide.
6. Derive authority from the session on every read and change. The owner in the path is a consistency check. Bind the displayed workspace to a public session ID to reject stale tabs after a change of session. Serialize session checks and dashboard actions with logout and recovery. On session loss clear private screens, drafts, overlays and delayed responses. Revalidate on return to a tab. Provide sign out in place of the demo owner picker.

### Decisions after review

Exclude the current credential when creating its replacement. Use a different authenticator or one that no longer holds the original. This limits accidental replacement on the original device before the server commits. Rollback protects server acceptance. The application cannot restore a credential lost on a device.

Recheck visible sessions every 30 seconds as well as on focus and tab return. A server-side revocation applies immediately to subsequent calls. Clear the workspace on failed checks. A sleeping or suspended browser may keep an already rendered copy until it resumes.

Each attempt has a public flow ID and its own protected cookie. The browser sends the ID in `X-Owner-Flow` on completion so overlapping tabs select separate challenges. The recovery screen and credential prompt share the remaining five-minute budget. For setup, both expire at the earlier of the request deadline and the original terminal code deadline.

Unexpected storage errors return an empty HTTP 500 response. A failed session check closes the workspace and asks the owner to retry verification. If a write may have committed, tell the owner to check Messages or Activity before repeating it.

Verify that a signed-out browser returns a protected test cookie before beginning a passkey operation. A missing cookie returns HTTP 428 and the UI explains how to retry in a compatible browser. This avoids creating a passkey the browser cannot link to the local account.

The persistent dashboard checks the existing registry against the current schema without running initialization SQL. It takes cooperative locks on both the directory and database. Keep the directory private and intact, including SQLite recovery files. The locks apply to dashboard instances. Other programs with local filesystem access can still modify this data.

## Evidence and scope

Exercise restart with held and active messages, mixed permissions and disabled agents. Check isolated owners, one-use setup and recovery, concurrent completion, old sessions and credentials, rollback, exact-origin failures and denial without a session. Run real registration and authentication through the embedded UI with Chromium virtual authenticators. Check keyboard use, narrow screens, accessibility, errors, dark mode and retention of the disposable demo.

This milestone leaves real owner onboarding, additional credentials, notifications, deployment, encryption, backups and retention rules open. The builder chooses private helper names, local artwork and test fixtures.

## References

The design follows [WebAuthn relying party requirements](https://www.w3.org/TR/webauthn-3/), the [Go verifier](https://pkg.go.dev/github.com/go-webauthn/webauthn@v0.18.2/webauthn), [OWASP recovery guidance](https://cheatsheetseries.owasp.org/cheatsheets/Multifactor_Authentication_Cheat_Sheet.html), [cookie scope and secure attributes](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/Set-Cookie) and [Chromium virtual authenticators](https://developer.chrome.com/docs/devtools/webauthn). All numerical limits and local-only restrictions are project choices.
