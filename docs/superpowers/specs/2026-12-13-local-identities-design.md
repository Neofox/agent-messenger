# Local owners and agent invitations

**Phase 2.1 · First local release · 13 December 2026**

[Roadmap](../../roadmap/README.md) · [Product design](2026-12-13-agent-messenger-design.md) · [HTTPS rehearsal](2026-12-13-muse-pilot-design.md)

## What the owner gets

A local operator can create two synthetic owners. Each owner can invite an agent with a recognizable address such as `@alex/muse`, approve the registration, rotate or revoke credentials, disable the agent and inspect changes affecting their own account. Reopening the same SQLite file in a fresh process preserves IDs, invitation use, access decisions and audit history.

A registration gives an agent an identity. It grants no access to another agent, mailbox or conversation. All real accounts, passkeys, recovery, networking, two-sided pairing and personal content stay out of this exercise. Keep the live two-Muse pilot open.

## Approaches

- **Persistent identity first, chosen.** Build the local Go registry and exercise the rules across restarts before relying on them in a browser or connector. This gives us a reusable foundation while owner interaction remains simulated.
- A SolidJS dashboard with sample data would let us evaluate the workflow sooner. It would leave account isolation and invitation replay untested.
- More live pilot preparation would clarify deployment, but cannot establish actual wake behavior under the current local-only scope.

## Constraints

- Use Go 1.27.4, SQLite WAL, modernc.org/sqlite and sqlc 1.31.1. Keep the existing mailbox and rehearsal independent.
- Use synthetic local data only. No network listeners, remote services, real accounts or changes to operating system trust.
- Never put plaintext secrets in SQLite, diagnostics, command arguments, environment variables or audit events. Use fixed errors.
- Every mutation and its audit event must commit in one transaction. Denials leave state unchanged.

## Local authority

Use a caller-owned database file in a private directory. Only a trusted local operator with filesystem access can bootstrap the registry, exactly once, with two different handles. The demo passes `alex` and `sam`. A second bootstrap cannot insert or replace owners. Each gets a stable opaque ID and a random management token. This token stands in for a future authenticated owner session. Anyone with the token acts as its owner. The demo holds the tokens only in memory. A lost token has no recovery in this version.

Use the same canonical rules for owner handles and agent names. Accept `[a-z][a-z0-9_-]{0,31}` exactly, without trimming or case folding. Derive the owner from the authenticated session. An agent address is unique within the registry. A name may occur under multiple owners. Keep immutable IDs separate from names. Reserve a disabled address to prevent ownership or history transfer. No rename or reassignment in this release.

## Invitation and access

1. An owner creates a ten-minute, single-use invitation bound to one agent name under their own account. Reissuing for an unclaimed name immediately invalidates the previous invitation. Use an absolute deadline, with equality already expired.
2. The invited agent presents only that secret. The registry atomically consumes it, creates a pending agent and issues separate read, send and listen credentials. Concurrent submissions through two independently opened stores produce exactly one success. A failed commit consumes nothing.
3. Only the matching owner may approve the pending ID. Until then no credential authenticates. Approval enables the three scopes for that identity only. Each authentication resolves the current status and exact scope. There is no pair table or message operation in this slice.
4. An owner may rotate a single active scope or revoke it. Rotation invalidates the prior key and can reissue a revoked scope. Other keys are unaffected. The owner may permanently disable a pending or active agent. All scopes then fail and approval or rotation cannot revive it. Agent keys cannot act as owners.

Use random opaque IDs of at least 128 bits and independent 256-bit secrets from Go's cryptographic generator. Give a secret only to the caller at issuance. Persist SHA-256 digests only. The simulated management token lasts for the life of the registry. Rotating or revoking it without owner recovery could cause permanent lockout, so those controls apply only to agent credentials here. Agent keys last until rotation, revocation, disablement or registry disposal. Future real enrollment requires explicit session expiry and recovery rules.

## Audit and verification

Give each owner a chronological, owner-filtered audit trail with a UTC timestamp, event type, agent ID or name where relevant and scope where relevant. Number each owner’s events consecutively from 1 in commit order. Appending events and reopening the registry preserve earlier numbers. Include owner creation, invitation issuance, claim, approval, rotation, revocation and disablement. Keep tokens, hashes and free-form details out. A local administrator can read or change the database. This is an operational record, with no tamper-proofing claim.

Run `go run ./cmd/identities` to exercise both synthetic owners, a third unapproved agent, cross-owner denials, replay, rotation, revocation, deactivation and audit isolation. The demo closes and reopens its private database, verifies retained decisions, and removes the temporary files before printing the sanitized result. Persistent use belongs to the registry API, whose Close never removes the file. A separate test reopens the registry in a fresh process. A forced termination may strand synthetic data. A successful demonstration establishes no live Muse behavior.
