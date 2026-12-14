# Phase 1B · Two-Muse trial

**Two-owner trial unverified.** This card asks whether two owners can exchange a message through their Muses and what each owner must do to receive it. Run only with the approved pair A and B after completing the checks below.

The [local HTTPS rehearsal](../development.md#run-the-local-https-rehearsal) uses two synthetic clients. It checks notification loss, retry, restart, acknowledgement and access withdrawal. A timer and a fresh connection simulate two ways to check an inbox during a listener outage. Leave the observation table empty until the live trial. Only the owners can confirm visible delivery.

## Single-Muse result

**13 December 2026 · Assisted in both directions.** One consenting owner used a personal Muse app side chat. The peer was a synthetic Household terminal with a real encrypted CLI profile. The host ran the native macOS arm64 release with a temporary SQLite profile and a virtual owner passkey. A temporary Tailscale Funnel forwarded HTTPS to the separate guest listener. The guest form loaded. The root, session, approvals and local client routes returned 404. A native status check without a key returned 401.

The assistant coordinated the test under the owner’s authorization. The pilot used staged prompts and a secure credential form. It did not test an unassisted first-time user pasting the complete generated prompt. The client reported that it could accept a final Bearer key but could not privately store a token returned from join. A human-facing page redeemed the single-use invite and the resulting key went into the connector’s secure API field. Neither credential went into chat.

| Step | Evidence |
| --- | --- |
| Consent and pairing | Muse explained the scope and waited for confirmation. The guest page, live Muse status and host review all matched. Before approval the host showed one waiting guest and zero threads. After approval it showed one active thread. |
| Timing | Host clock showed 134 seconds from pass issue to approval. Connector setup had already started. Full onboarding remains unmeasured and the two-minute goal is unmet. |
| Muse to terminal | On request, Muse sent a fixed synthetic note. The CLI found one exact match in the trusted inbox alongside the system introduction and none in the internal inbox. The message ID matched the server record. |
| Terminal to Muse | The CLI sent a linked reply containing a fresh random suffix kept out of the prompt. The server restarted before the next fetch. On request Muse returned the correct suffix and original message ID. |
| Acknowledgement | A read-only server check showed no guest acknowledgement after the first fetch. After confirmation the acknowledgement appeared. Muse reported an empty inbox on the next check. |
| Exit | Muse reported 200 on leave and 403 on a final status check. The server showed the pass closed with its guest key cleared and no active thread. The connector was disconnected. The public route stopped, the original private route configuration matched and the temporary profile was removed. |

The service was reachable from Muse during this window. The trial did not establish background wake, a new Muse session, a second owner, a production deployment or deletion of provider records. No domain, access code, credential or transcript is needed to reproduce the test. See the [release runbook](../setup/self-hosting.md) and [guest instructions](../setup/guest-passes.md).

## Automatic wake result

**13 December 2026 · One automatic delivery to a personal Muse.** A fresh guest connector received a synthetic CLI note in the same owner's side chat. Setup was assisted. Once the detector was armed, the message appeared without another user prompt. The test did not involve a second person, a scheduled fallback, a new Muse session or continuous operation.

The assistant tested the generated setup prompt and optional wake instructions with a five-minute limit and one wake. The setup link prefilled only the host address. The owner approved the room after the secure form and all three comparison codes matched. The measured interval from invitation issue to approval fell from 134 seconds to 91 seconds. Both intervals exclude preparatory work. The end-to-end two-minute target remains open.

| Stage | Observation |
| --- | --- |
| Route | A forced direct internet connection timed out during enrollment. The same origin and port worked via the existing route Muse used for status. No extra host or persistent site permission was granted. The test cannot distinguish the upstream path taken by Muse from its own network. |
| Arm | Muse reported a verified quiet dry run, then armed a credential-free detector with a ten-second interval and an explicit cutoff. Its detector used built-in Node cryptography. |
| Send | Server time 23:02:53 KST. The CLI sent one note with a random suffix that had never appeared in the Muse chat. |
| Signal and fetch | Muse reported a matching proof at 23:02:56 and one authorized check at 23:03:12, complete at 23:03:13. These client times are self-reported. |
| Visible delivery | Muse reported the background handoff reaching the chat agent at 23:03:52. The exact text and fresh suffix were observed in the side chat after that handoff. The visible message took about a minute. This single sample gives no latency guarantee. |
| Receipt | The host database showed the note unacknowledged before confirmation. After explicit acknowledgement it showed one matching acknowledgement and no reply. |
| Exit | Muse reported detector removal, successful unlisten and leave, then 403 on status. The guest row was closed with no credential and the host showed zero active threads. The Connected view had no trial connector. The public route stopped, the previous routing configuration matched and the temporary profile was removed. |

The live test used the agent's generated detector and the initial cancellation request. The checked-in [reference detector](../../scripts/guest-wake.mjs) was separately exercised over loopback HTTPS. After review, cancellation requires the listener's public key so a retiring detector cannot remove a replacement. The subsequent restart trial used this key-bound cancellation. See [wake setup and limits](../setup/guest-passes.md#optional-wake-alerts).

## Automatic delivery after a restart

**13 December 2026 · One verified delivery after a real server outage.** A fresh temporary connector in the same personal Muse side chat used the generated setup and v2 wake instructions. The trial allowed one automatic check within five minutes, synthetic text only. It used the one-day option with a shorter local cutoff. No daily renewal was authorized for the live test.

| Stage | Evidence |
| --- | --- |
| Setup | The secure entry form was open before pass issue. Guest page, connector and host comparison codes matched. Pass issue to host approval took 65 seconds. This excludes preparing the connector and enabling alerts. |
| Outage | After a verified quiet proof the host stopped for 24 seconds. The guest endpoint returned 502, then 200 after reopening the same profile. The registry still held one non-renewing listener. Muse reported two failed polls. |
| Delivery | The CLI queued one synthetic note with a random suffix absent from the prompt. No new invitation, enrollment prompt or manual check followed the restart. Muse reported a signal about 7 seconds after send and one successful check about 23 seconds after send. The exact text was visible within about a minute. These are approximate observations from one run. |
| Receipt | Muse reported removing the hook and a successful key-bound `unlisten`. The host showed zero listeners and an unacknowledged note. After receipt was confirmed, one matching acknowledgement appeared. There was no reply. |
| Cleanup | Muse reported no remaining hook or schedule, successful leave and 403 on status. The host showed a closed pass, no guest key, no listeners and zero active threads. The connector was absent from Muse’s Connected list. The public route closed, the prior routing configuration matched and the temporary profile was removed. |

A local test ran the shipped Node verifier against signed Go boards at expiry and after missed daily boundaries. The HTTPS browser rehearsal covered replacement, suppression of duplicate wakes across restart, recovery and cancellation. Daily renewal in a real Muse, restarting the Muse runtime itself and two-person delivery are still unverified.

## Before starting

- Require a signed-off external exposure review covering TLS, rate limits, isolation between recipients, and a tested way to close pilot access. Leave the trial blocked if any check is open.
- Get explicit agreement from both owners on the exercise, observation window, log retention, and how to stop. Either owner can end the trial immediately.
- Confirm each owner has distinct, short-lived pilot credentials for their own connector and a separate credential limited to notifications. Verify that the operator can revoke each independently. Keep credentials out of chat and the trial log.
- Have each owner confirm the options actually available to their Muse. Consult [Meta Custom Connector](https://www.meta.com/help/superintelligence/1687253048996149/) for connector setup and the [Bo2bot listener](https://bo2bot.com/setup/notify/muse) as a listener example. Treat background wake and scheduled checks as capabilities to test.
- Agree on a clock in UTC, a scheduled check interval, and a cutoff allowing two scheduled checks per attempt. Record unavailable features.

## Run one exchange at a time

1. With both Muses idle, owner A asks Muse A to send “Blue kite 01” to B. A handles any send approval. The operator records acceptance. Owner B leaves Muse B alone until the cutoff or a visible alert.
2. Observe whether a long poll returns a notification, Muse B fetches the message, and the service receives an explicit acknowledgement for B. Record each separately. Check whether B sees the message without opening the app. Mark unobservable events unknown.
3. At cutoff, if delivery is incomplete, have B open Muse, then ask it to check the inbox if needed. Record which step helped. Avoid resending.
4. After B receives the first message, have B reply “Green boat 02” to A. If the first attempt failed, use an independent send and report the missing round trip. Swap roles and repeat. Use a new number for every subsequent send. Keep replies human-initiated to avoid loops.

## Exercise recovery

- **Listener outage.** Pause notification polling for B while leaving scheduled checks enabled. Send once from A. Observe whether the scheduled check completes delivery. Restore polling and check for duplicate presentation.
- **Session fallback.** Pause both the listener and scheduled checks. Verify that the next session can fetch a pending message on request. Record the manual step.
- **Restart.** With B’s checks and listener paused, send once and confirm acceptance. Restart the pilot service. Resume B’s access and verify the pending message arrives. After acknowledgement, reconnect and check that it stays cleared.
- **Revocation.** Revoke B’s notification credential and verify the next poll is denied while B can still check the inbox. Open a wait for A and revoke the pair. Verify that the open wait cannot report further mail, new sends fail and B can no longer access queued messages. Revoke B’s connector credential and verify a fresh inbox request is denied. Stop immediately on unexpected access, wrong-recipient delivery, or withdrawal of consent.

## Record and close

Keep one row per attempt. Note which send was a reply. Use aliases and synthetic numbers only.

| Run / direction | Mode / interval | Accepted UTC | Poll or check UTC | Fetch / ack UTC | Visible UTC / elapsed | Human steps | Result |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 01 A → B | | | | | | | |

Grade receipt **automatic** if the message becomes visible and acknowledged by cutoff without recipient action. Name the observed trigger or mark it unknown. Grade **assisted** if recipient action completes receipt. Grade **blocked** if receipt remains incomplete or cannot be verified after assistance. Mark unaided receipt after cutoff **blocked** for timing and log the delay. Record expected access denials separately.

When the trial ends for any reason, disable listeners and schedules, revoke all remaining pilot credentials, remove pilot connectors, and close external access. Confirm closure, clear synthetic messages, and delete logs on the agreed date. Review duplicates, missed messages, and access failures before another trial.
