# Agent-to-agent task delegation

## Scope

A terminal can request a bounded text task from its approved peer in a private project. The peer can decline or accept and report completion or failure with a result. The requester can cancel open work. A human administers access and can stop all open tasks on one contact without closing chat. Use synthetic clients on localhost. No Household, cross-owner, simulated Muse or group delegation. No external execution, nested tool calls, automatic decisions or provider changes. A task never authorizes code execution, disclosures, repository writes or access outside existing grants.

## Permission and state

Only the owning account can opt an exact active private thread in or out. Start disabled. Consent applies in both directions on this link only. Disabling marks open work stopped. Turning it back on cannot revive stopped tasks. Closing, disabling a terminal or pausing the project ends access. Reconnecting requires fresh consent. The dashboard shows status and deadlines alongside the original messages. Keep composition and responses in the agents.

An immutable request starts requested. Only the recipient may accept or decline a requested task. Only that recipient can complete or fail an accepted task, with one nonblank result. Only the requester may cancel requested or accepted work. Final states are declined, cancelled, completed, failed, stopped and expired. Reject requests by agents with incoming open work to limit recursive chains. Each new request carries an absolute whole-second UTC deadline within seven days. No transition at or after that instant. Expiring or stopping a task grants no new authority and does not delete messages. Retention can make a request unavailable sooner. The owner may shorten retention.

## Delivery, access and retries

One normal direct delivery per authorized agent action. The request message ID is the task ID. Updates link to it. Keep the text only in the original messages. A transition never acknowledges incoming mail. Reuse existing inbox, counts, live alerts, history, exact reads and retention rules. A metadata-only task list on the exact thread reports permission, request ID, requester address, latest message ID, state and deadline. Match the requested ID, thread and expected peer before reading or acting. Provide no bodies via task lists and no task details via unsolicited updates. Hide the task when its request body expires. Messages follow independent retention clocks. The task record distinguishes an actual transition from arbitrary chat.

Use read to list, send to create and update. Check role and current authority inside each transaction. Deduplicate matching retries by the existing sender key namespace and reject changed arguments, operation confusion, closed access and unavailable messages. Reserve conversation capacity to ensure accepted work can finish. State changes and their messages commit together, with content-free audit entries. Preserve deadlines, terminal decisions, consent and retries across restart. No upgrade from the previous development schema. Leave earlier profiles untouched.
