# Guest setup and wake delivery

Work in codex/guest-delivery. Test each slice before implementation, review independently and integrate on green.

- [x] Dashboard setup link before issue, separate private credential and instructions. Run web unit tests.
- [x] Isolated guest page handles validated host prefill, a credential-free consent prompt and optional wake instructions. Test in the HTTPS browser scenario.
- [x] Active guest can enroll and disable a bounded in-memory wake subscription. Only eligible unread text can produce a pending proof. Test isolation, expiry, stops, revocation, rotation, acknowledgement and denied reads.
- [x] Serve fixed cover traffic on the guest origin and supply a verifiable detector with safe retries. Test positive and negative cases across the transport and connector.
- [x] Exercise the personal Muse trial, verify cleanup, update runbooks and roadmap, review and run full checks.

## Results

[Live trial evidence](../../roadmap/muse-trial.md#automatic-wake-result) records the single wake, separate delivery handoff and teardown. Release smoke tests, Go tests and vet, SQL regeneration, 82 browser scenarios, 129 web unit tests and 10 Node verifier tests passed. The identity package exceeded the default ten-minute race-test timeout in a single run. All 170 identity tests then passed in six independent race-test batches. Targeted race tests covered guest, ingress and listener changes after review.
