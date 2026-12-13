# Guest setup and wake delivery

Work in codex/guest-delivery. Test each slice before implementation, review independently and integrate on green.

- [x] Dashboard setup link before issue, separate private credential and instructions. Run web unit tests.
- [x] Isolated guest page handles validated host prefill, a credential-free consent prompt and optional wake instructions. Test in the HTTPS browser scenario.
- [x] Active guest can enroll and disable a bounded in-memory wake subscription. Only eligible unread text can produce a pending proof. Test isolation, expiry, stops, revocation, rotation, acknowledgement and denied reads.
- [x] Serve fixed cover traffic on the guest origin and supply a verifiable detector with safe retries. Test positive and negative cases across the transport and connector.
- [ ] Exercise the personal Muse trial, verify cleanup, update runbooks and roadmap, review and run full checks.
