# Relay Park self-hosted onboarding

Implementation plan for [the approved scope](../specs/2026-12-14-remote-agents-design.md). Execute independent slices with Superpowers and review each boundary before merging.

- [ ] **Identity and delivery.** Add failing registry tests in internal/identity for the remote bearer, approval, text isolation, alert consent, rotation and bounded replies. Update schema, queries, generated bindings and registry transactions. Check restart, stops, disabled agents and credential separation.
- [ ] **HTTP and owner controls.** Test through internal/dashboard with a synthetic owner and a guest. Bind creation, replacement and reply policy to owner session and version. Route only explicit remote POSTs through HTTPS ingress. Reuse wake signatures. Verify no secrets in snapshots or prompts.
- [ ] **Dashboard and invitations.** Exercise Solid snapshot validation, copy and fallback states, private invitation fragments, consent, comparison and revocation in web/src and web/e2e. Keep localhost rehearsals intact. Verify keyboard, mobile and accessibility in Chromium.
- [ ] **Compose.** Test an isolated Docker project with a fresh volume, private first-run codes, loopback reachability and restart. Add container-only startup, build, Compose file and operator guide.
- [ ] **Review, verification and delivery.** Review diffs for privilege boundaries, data loss and setup friction. Run Go, browser, Node, race, release and Compose checks. Update the README, roadmap and deployment notes. Merge locally and verify the pushed main commit.
