# Reconnect a paired Muse

Work in codex/muse-reconnect from 1d53f2e. Start with failing tests, review each independent part and integrate after verification.

- [x] Persist one approved enrollment per guest with restart, expiry, capacity, isolation, stop and replacement tests. Verify sqlc generation.
- [x] Bind listen, listener, check and unlisten to that enrollment. Refresh signed boards at startup and while running.
- [x] Verify daily renewals and recover from missed polls in the Node verifier. Simulate clock boundaries, forgery, replay and cold starts.
- [x] Make duration explicit in guest setup. Exercise browser setup, real HTTPS process restart and expired leases without waiting a day.
- [x] Review failure paths independently. Document onboarding and agent notification support, run release and regression checks and merge locally.
- [x] Test one temporary personal Muse connection with one synthetic wake across a server restart, then remove both ends. Record [the result](../../roadmap/muse-trial.md#automatic-delivery-after-a-restart).
- [x] Add a [one-shot command](../../integrations/agent-delivery.md#one-shot-listener) for harnesses that can resume a model on background task completion. Test backlog, empty queues, combined counts and withdrawn grants. Keep action permissions separate.
