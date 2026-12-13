# Guest delivery and setup

A host shares a credential-free setup link before issuing a short-lived pass. The link names only the HTTPS origin and public host address. A guest can prepare a secure connector first. Consent, short-lived invite, verification code and host approval stay mandatory. The admin interface remains separate.

Muse reports that detectors cannot use vault tokens. Use an opt-in public verification key per active guest. Serve one common fixed-size board of fresh Ed25519 signatures over a time and nonce. Each live, running room enrolled in delivery signs pending for unread host text or quiet to rearm the detector. Fill every other slot with cover signatures and shuffle all slots. No credential, guest selector or message is sent to the detector. A holder of the public verification key can correlate enrollment and pending activity while enrolled. Explain this before enabling. Use TLS and a bounded freshness window, suppress repeated wakes, and always check the authenticated queue again. Stop on denial. No replies, actions or implicit acknowledgements. Scheduled authenticated checks are the fallback.

Only the personal test Muse and a synthetic guest room may participate in the temporary trial. Cap the trial at two automatic checks, revoke the connector, stop the detector and remove the public route. Record observed results separately from capabilities.
