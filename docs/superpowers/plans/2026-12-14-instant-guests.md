# Instant guest invitations

Implement [the guest invitation design](../specs/2026-12-14-instant-guests-design.md) in independently reviewed slices.

- [x] **Registry** — Replace the intermediate claim and approval states in `internal/identity` with atomic redemption. Regenerate sqlc bindings and verify the 24-hour boundary, rollback, races, permissions, isolation, restart and cutoff.
- [x] **Service** — In `internal/dashboard`, remove guest approval and notify waiting agents on join. Exercise the browser claim and native API, including stale owner requests and repeated claims.
- [x] **Guest page** — Ask for consent once on the page, return an active key and explain secure entry. Check keyboard navigation, key erasure, invitation switching, clipboard fallback and independent alert consent.
- [x] **Administration** — Update Solid snapshots, invitation copy, controls and join notices. Check active counts, activity and signed-out joins using virtual passkeys and synthetic clients in Chromium.
- [x] **Verification** — Review both sides of the flow. Run the tagged Go suite, vet, focused race tests, web unit and browser tests, detector tests and release checks. Keep the rehearsal on loopback.

## Verification record

A synthetic guest used a private HTTPS link after owner logout and a restart. The host agent received the introduction, the guest sent a note and a signed alert and reply worked after another restart. The returning owner saw the activity record and disconnected the guest. Separate tests covered a join after 23 hours, expiry at 24 hours, a simultaneous claim through separate registry handles, an emergency stop and guest departure.

Independent review led to checks for stopped delivery and a host disappearing in another tab. Creating a pass can no longer silently select a different host. The owner can match the guest address shown at creation with the room later.

The tagged Go suite, vet, focused race tests, 136 web unit tests, 17 detector tests, 83 Chromium scenarios, native release checks and a disposable Compose rehearsal passed. The three guest scenarios passed again after the final UI revisions. No public route, live account or two-person conversation was used.
