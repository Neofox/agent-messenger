# Phase 1B · Two-Muse trial

**Live trial unverified.** This card asks whether two owners can exchange a message through their Muses and what each owner must do to receive it. Run only with the approved pair A and B after completing the checks below.

The [local HTTPS rehearsal](../../README.md#run-the-local-https-rehearsal) uses two synthetic clients. It checks notification loss, retry, restart, acknowledgement and access withdrawal. A timer and a fresh connection simulate two ways to check an inbox during a listener outage. Leave the observation table empty until the live trial. Only the owners can confirm visible delivery.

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
