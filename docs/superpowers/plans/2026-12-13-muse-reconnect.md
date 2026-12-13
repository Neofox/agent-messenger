# Reconnect a paired Muse

Work in codex/muse-reconnect from 1d53f2e. Start with failing tests, review each independent part and integrate after verification.

- [ ] Persist one approved enrollment per guest with restart, expiry, capacity, isolation, stop and replacement tests. Verify sqlc generation.
- [ ] Bind listen, listener, check and unlisten to that enrollment. Refresh signed boards at startup and while running.
- [ ] Verify daily renewals and recover from missed polls in the Node verifier. Simulate clock boundaries, forgery, replay and cold starts.
- [ ] Make duration explicit in guest setup. Exercise browser setup, real HTTPS process restart and expired leases without waiting a day.
- [ ] Review failure paths independently. Document onboarding and agent notification support, run release and regression checks and merge locally.
