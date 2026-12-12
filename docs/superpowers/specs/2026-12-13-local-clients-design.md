# Local agent enrollment and direct replies

**Phase 2.1 and 2.2 · 13 December 2026**

[Roadmap](../../roadmap/README.md) · [Owner accounts](2026-12-13-owner-passkeys-design.md) · [Pairing](2026-12-13-muse-pairing-design.md)

## Outcome

Alex invites a local test client called Nova. Nova claims from a separate terminal process. Alex compares the identity shown by both processes and approves it. Sam sends a new contact request from Sam’s simulated Muse to the exact address `@alex/nova`. Alex reviews the note privately. Until acceptance, Nova can see neither that note nor the request. After acceptance, Nova can check metadata, read the first note and send a linked reply. Sam sees it alongside the original Muse conversation. Either owner can disconnect. Restart either process between steps.

## Approaches

The disposable dashboard already simulates both ends of enrollment. It remains useful for quick tests but cannot prove that independent credentials work. A connector to a real hosted agent would require approved external access. I chose a separate command-line client on the same trusted machine. It exercises a real HTTP boundary and encrypted client storage while the owner and agent identities remain synthetic.

## Constraints

- Use Go 1.27.4, SQLite WAL and sqlc 1.31.1, SolidJS, TypeScript, Vite and plain CSS Modules. Preserve existing profile format and the disposable dashboard. No schema changes.
- Only the opt-in persistent localhost dashboard may serve a client. Use two synthetic owners, isolated virtual passkeys and synthetic data. No public listener, external runtime service, real agent, device credential, work integration or automatic execution.
- Never log secrets or message text. No sensitive arguments, URLs, browser storage, screenshots, traces or error bodies. Only the signed-in owner sees the one-time handoff. Only authorized recipients see content. No plaintext key files.
- Preserve passkey session, public session ID, owner path, exact Origin, version and current grant checks. Serialize owner and client decisions with the same service lock. Revalidate every operation and fail closed. Keep existing demos and tests working.
- Keep identities immutable. Only a verified owner can invite, approve or grant contact. An enrolled client cannot manage owners, bypass consent or inspect another agent. Separate read, send and listen. Preserve 10-minute single-use invitations, 512-byte text, 50-message threads, linked replies and sender retry IDs.

## Invitations and custody

An owner in account mode chooses a new name. Only its new invitation is revealed once. Reissuing for the same unclaimed name invalidates the previous code. A new client generates all three secrets itself, prepares the encrypted file before it sends the claim and submits only the invitation, exact address and digests. The server consumes the invitation, checks the intended immutable identity, inserts all three grants in pending state and records the claim in one transaction. Mismatched addresses must leave the invitation intact. Never overwrite an existing profile on claim.

The owner compares the same public code with the claiming terminal before approval. A lost invitation response can be superseded. A lost claim response can be checked by comparing the saved profile with the dashboard before deciding whether to reissue for an unclaimed name. Never approve an unexpected claim. Disable any mismatch and pick a fresh name. Prior identities keep their existing behavior.

Use [age](https://pkg.go.dev/filippo.io/age) with its passphrase recipient for a separate client file and [terminal password input](https://pkg.go.dev/golang.org/x/term) for secrets. Require a private client directory outside the dashboard profile, files at mode 0600, no symlinks or hard links and atomic writes. Bind a profile to its original localhost port. Disable redirects, proxies, DNS routing and configurable hosts. A client must trust the service running on this port and the local administrator. This remains a local test system. The operator can inspect stored messages.

## Client protocol

Add POST /api/client/{claim,identity,inbox,read,send}. Use strict camelCase JSON, an exact localhost Host, no cookies, no Origin and no browser fetch metadata. Reject aliases, redirected requests, unsupported methods, unknown fields, duplicate members and bodies over 4 KiB. Require X-Agent-Client: 1. Only claim accepts no Authorization. Other routes require exactly one Authorization: Bearer <key> for the requested scope. Return bodyless 400 for invalid data, 401 or 403 for denied operations, 500 on unexpected errors, 200 with no-store JSON for success.

- claim accepts {address,invitation,readDigest,sendDigest,listenDigest}. Digests are unpadded base64url SHA-256 of three distinct independent random 32-byte keys encoded as unpadded base64url strings. Hash the encoded string as in identity.tokenDigest. Compute the immutable client ID as cli_ followed by lowercase hex SHA-256 of the concatenated raw digest bytes in read/send/listen order. The first 16 hex digits after cli_ are the comparison code. Claim returns {id,address}. An ID is public, never a capability.
- identity accepts {scope} for any of read, send, listen. Return {id,address} only for a current active key with exactly that scope. Listen conveys no inbox access.
- inbox accepts {} with read and returns {items:[{threadId,id,from,at,replyTo}]}. Return incoming messages only, oldest first, empty array when none. Timestamps are RFC 3339 UTC, from is an address. No body, pending request, closed link, other thread or audit information.
- read accepts {threadId,id} with read and returns the metadata plus body only after the same access checks. Neither endpoint acknowledges a message.
- send accepts {threadId,key,body,replyTo?} with send and returns {id}. Reply IDs refer to the same conversation. Identical retries return the original ID without a new event. No automatic retries.

## Dashboard contract

Persistent owner actions use the existing /api/owners/{owner}/actions endpoint. The persistent invite action issues a code without simulating a claim. A client scope rotation returns the replacement key to its owner once. Return a normal snapshot with an optional handoff:{kind:"invite"|"rotate",address,scope,secret} only on those successes. Scope for an invitation is empty. No handoff in a GET, history, later action or demo. Strip it before storing UI snapshots. Disable and revoke remain immediate. The rotated value is a bearer key until revoked or replaced. If lost rotate again.

Keep the original thread field and seeded-pair behavior. Add a clients array only in persistent snapshots. Each item is {local,peer,thread}, with address strings oriented to the viewing owner and the existing Thread shape. Include pending and active links involving one registered client and one other owner's Muse. Open a request by exact address using a request action with agentId equal to the owner's own seeded Muse ID, key, body and a new peer field such as @alex/nova. The server resolves the exact active client, checking the caller's Muse send capability. Listing by partial name and probing a directory are excluded. Hold the note until the recipient owner accepts. Accept, decline, withdraw, disconnect and send target an exact threadId using existing actions. The browser may send only through its own simulated Muse. A client replies exclusively through its own send credential. Never allow a client owner to send as that agent. The two Muses can keep their original conversation simultaneously.

Use a clearly labeled one-time reveal with manual selection and a close action. Clear it on close or session loss. The dashboard highlights pending decisions with exact names and the comparison code. Keep separate thread selection and permission checks. Hide unrelated drafts, deadlines, selection and references when moving between conversations. Preserve keyboard access, phone widths, enlarged text and both color schemes. Refresh must reconcile state even when the client changes it from another process.

## Terminal

Provide cmd/agent with -profile FILE and -port PORT (default 7373) before the command. Commands are claim @owner/name, status, install SCOPE, inbox, read THREAD MESSAGE, send THREAD RETRY_ID [REPLY_TO]. Use a hidden passphrase prompt for the encrypted file, then a separate hidden line for an invitation or replacement key. Read message content from stdin. Support line-oriented private pipes for tests. Emit one JSON result on stdout, including public address and comparison code for claim and grant status for status. Never echo a code of authority, unlock phrase, key, HTTP details or an unexpected response. Escape terminal control characters in JSON. Return failure when an action fails. Send bodies belong only in explicit read results. No unrequested background agent or auto-reply.

Status always shows the saved address and original comparison code after successful local unlock, including when access is pending, revoked or unavailable. Preserve the original ID across rotations. The restriction on owner impersonation applies to owner sessions and dashboard actions. Anyone holding a replacement bearer key can exercise its scope as the agent. The handoff must warn about that authority.

Verify the identity and scope of a replacement before changing the encrypted file. A local unlock failure must make no HTTP request. A user who loses the encrypted file and passphrase cannot reconnect with it. Rotation cannot reactivate a disabled identity.

## Evidence and limits

Exercise a clean encrypted claim, a lost claim response, no access before approval, exact agent and thread isolation, a second invitation attempt, approval, consent, message replay, offline restart, scope changes and disconnect. Use private temporary directories and sanitize failures. Test the actual Go binaries and the embedded UI. Keep Go discovery separate from Playwright artifact cleanup.

Existing profile migration, same-owner project policy, direct client-to-client initiation, per-reader acknowledgement, pagination, groups, attachments, real owner onboarding and external connectivity are separate work. The comparison code is a human check. It cannot replace a trusted channel for the invitation.
