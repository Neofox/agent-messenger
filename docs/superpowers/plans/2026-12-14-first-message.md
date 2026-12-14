# First message with Muse

Implement [the onboarding design](../specs/2026-12-14-first-message-design.md).

- [x] Split the manual host prompt from optional alert instructions in the Solid app. Exercise both prompts and verify they include the right address, consent and protocol details without credentials.
- [x] Route the setup and profile shortcuts to the selected host. Test explicit issuance, keyboard navigation and changes in another tab.
- [x] Guide the guest through a manual hello and show meaningful room progress for the host. Test introductions, real guest text, replies, expiration and isolation across rooms.
- [x] Update the quick start and operator guides. Review both sides independently. Run unit, local HTTPS, browser and release checks before merging.

## Verification

For a sample host and agent, the manual setup prompt went from 650 words to 247. A synthetic guest claimed the link and sent the suggested greeting. The synthetic host checked its inbox, sent a linked reply and acknowledged both the join notice and the greeting. The guest fetched the reply and left. Neither side enabled a listener or automatic replies.

Independent review prompted two changes. The room instructions now distinguish a pending join notice from guest text, and the dashboard describes the manual reply request without overriding existing automation. Tests cover a second host, stale selection, expired messages and unrelated rooms.

Go tests and vet with the dashboard tag, 140 web unit tests, 17 detector tests, 84 Chromium scenarios and the native release checks passed. The four onboarding scenarios passed again with the revised prompt and inbox checks. No public service or personal Muse account was used. The two-minute target still needs a timed live trial.
