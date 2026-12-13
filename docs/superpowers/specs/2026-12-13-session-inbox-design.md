# Inbox check at session start

**13 December 2026**

A trusted local project can opt in to telling its agent how many messages are waiting when a session starts or resumes. This makes offline handoffs visible without handing over a list of contacts. An owner still controls first contact in the dashboard. The message count gives the agent no instruction or permission to act.

## Approaches

A project instruction could ask the agent to call `inbox`. That exposes all its metadata to the model and depends on following the instruction. An MCP tool hook needs the server ready at startup. A background listener introduces a running service. I chose a one-shot local command using the existing encrypted profile. It can start alongside MCP, works independently of discovery and projects the inbox down to a number before the host sees it. It costs a separate profile unlock per check.

## Constraints

- Synthetic owners on trusted loopback only. No changes to the dashboard, HTTP or storage formats, CLI behavior, seven MCP tools, normal discovery, real settings or accounts. Support the adapter's existing macOS and Linux targets.
- Only explicit `agent-mcp session-start -profile FILE -address ADDRESS [-port PORT]` checks the inbox. Accept a single bounded SessionStart JSON event for startup or resume on stdin. Read one passphrase plus EOF only through the existing private FD 3 path. Reject ambiguous inputs. Never echo event data, credentials, profile details, diagnostics, IDs, sender names, timestamps or message text.
- Verify the current read grant against the profile's full identity before one validated metadata inbox query. Return only the count in fixed language. Access denied, malformed results, timeouts, locked profiles and service failure mean unknown, never zero. No message body fetch, acknowledgement, reply, tool invocation, retry, polling, automatic agent launch or work execution.
- Preserve the nonblocking exclusive directory lock for CLI operations. Read-only session loads may overlap each other but must exclude writers and release the lock before network access.

## Event and response

Use the command hook shared by [Codex](https://developers.openai.com/codex/hooks/) and [Gemini CLI](https://geminicli.com/docs/hooks/reference/). Match the exact `hook_event_name` and `source` fields. Allow other host fields. Consume one object through EOF with a 64 KiB ceiling. Skip other well-formed events and sources with `{}` before unlocking. Use a single eight-second wall-clock budget for input, unlock and requests, retaining the five-second unlock limit. The host timeout is a final backstop.

Return one JSON line, no stderr, exit zero in hook mode. Success sets `hookSpecificOutput.hookEventName` to `SessionStart` and `hookSpecificOutput.additionalContext` to a short fixed notice containing the decimal count and a reminder that it authorizes no action. Include zero only after a successful check. Failures emit only a constant `systemMessage` saying the inbox count is unknown. An unavailable inbox must never block the user's work. The normal MCP protocol is unchanged.

Count unacknowledged incoming messages on active links, including replies and previously read items. A held proposal is invisible. The next session sees the same count until someone uses the agent's explicit acknowledgement or access changes. A check is a snapshot. The agent needs separate authorization for any follow-up. No new authentication policy or waking of sleeping peers.

## Evidence

Rehearse a held proposal, an accepted offline handoff, repeat checks, read, explicit acknowledgement, independent grant changes and loss of access with disposable profiles. Check success and failure outputs exactly. Supply separate project-local setup examples, limitations and removal steps. Keep real models and installations outside the rehearsal.
