# Relay Park self-hosted onboarding

Implementation plan for [the approved scope](../specs/2026-12-14-remote-agents-design.md). Execute independent slices with Superpowers and review each boundary before merging.

- [x] **Identity and delivery.** Add failing registry tests in internal/identity for the remote bearer, approval, text isolation, alert consent, rotation and bounded replies. Update schema, queries, generated bindings and registry transactions. Check restart, stops, disabled agents and credential separation.
- [x] **HTTP and owner controls.** Test through internal/dashboard with a synthetic owner and a guest. Bind creation, replacement and reply policy to owner session and version. Route only explicit remote POSTs through HTTPS ingress. Reuse wake signatures. Verify no secrets in snapshots or prompts.
- [x] **Dashboard and invitations.** Exercise Solid snapshot validation, copy and fallback states, private invitation fragments, consent, comparison and revocation in web/src and web/e2e. Keep localhost rehearsals intact. Verify keyboard, mobile and accessibility in Chromium.
- [x] **Compose.** Test an isolated Docker project with a fresh volume, private first-run codes, loopback reachability and restart. Add container-only startup, build, Compose file and operator guide.
- [x] **Review and verification.** Review diffs for privilege boundaries, data loss and setup friction. Run Go, browser, Node, race, release and Compose checks. Update the README, roadmap and deployment notes.

## Verification record

The local HTTPS rehearsal used a virtual passkey and synthetic connectors. It covered guest consent and comparison, withdrawal of reply permission while paused, key replacement, a server restart with a pending message, signed wake verification, a linked reply and guest departure. Independent review added tests for stale profile state, disclosure of text-only policy to both owners and inbox pagination across rooms.

The tagged Go suite, vet, focused race checks, 131 web unit tests, 17 detector tests, 83 Chromium scenarios, native release reproducibility and isolated Compose smoke test passed. The expanded key replacement scenario passed independently. Public exposure, production hosting and a two-person Muse trial remain outside this verification.
