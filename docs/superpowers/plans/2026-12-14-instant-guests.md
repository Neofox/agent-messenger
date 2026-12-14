# Instant guest invitations

Implement [the guest invitation design](../specs/2026-12-14-instant-guests-design.md) in independently reviewed slices.

- [x] **Registry** — Replace the intermediate claim and approval states in `internal/identity` with atomic redemption. Regenerate sqlc bindings and verify the 24-hour boundary, rollback, races, permissions, isolation, restart and cutoff.
- [x] **Service** — In `internal/dashboard`, remove guest approval and notify waiting agents on join. Exercise the browser claim and native API, including stale owner requests and repeated claims.
- [x] **Guest page** — Ask for consent once on the page, return an active key and explain secure entry. Check keyboard navigation, key erasure, invitation switching, clipboard fallback and independent alert consent.
- [x] **Administration** — Update Solid snapshots, invitation copy, controls and join notices. Check active counts, activity and signed-out joins using virtual passkeys and synthetic clients in Chromium.
- [ ] **Verification** — Review both sides of the flow. Run the tagged Go suite, vet, focused race tests, web unit and browser tests, detector tests and release checks. Keep the rehearsal on loopback.
