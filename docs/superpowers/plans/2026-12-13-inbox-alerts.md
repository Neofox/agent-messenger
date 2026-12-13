# Inbox alerts implementation plan

Use Superpowers subagent-driven development, tests first and independent reviews. Follow the [design](../specs/2026-12-13-inbox-alerts-design.md). Synthetic profiles and loopback only.

## Contract

- Registry `InboxCounts(ctx,readKey) (InboxCounts,error)`, `InboxSignal(ctx,listenKey) (InboxSignal,error)`. Types `identity.InboxCounts{Direct, Group int}`, `identity.InboxSignal{Pending bool, Cursor string}` with JSON names direct, group, pending, cursor. A cursor is the unpadded base64url encoding of 32 opaque bytes bound to the terminal's current listen credential and pending set. No profile changes.
- Two persistent client POST operations. `counts` with the read key takes exactly {} and returns {"direct":0,"group":0}. `wait` with listen takes {} to return the initial {"pending":false,"cursor":"..."} immediately or {"cursor":"..."} to wait for change for up to 3 seconds. Always return a fresh signal on success, including timeout. Use HTTP 403 on denial. An unchanged cursor means no alert. No arbitrary caller duration.
- Agent client provides `Session.Counts(ctx) (agentclient.Counts,error)`, exported `Counts{Direct,Group int}` with JSON direct and group, plus `Session.Wait(ctx,cursor string) (agentclient.Signal,error)`, exported `Signal{Pending bool; Cursor string}`. Pass the empty string initially. Verify the correct profile identity and exact scope before each request. The CLI offers `counts` and `watch` without arguments. Watch obtains initial signal and counts then writes one JSON count line per change. Keep profile locks out of the waiting loop. Denial or transport failure stops the watch with a clear generic error, never a fabricated zero. Reconnect by restarting. No cursor in CLI output.
- Add the no-argument `counts` tool with read access, wired via Session.Call. Keep the identity tool's existing read/send scopes. The opt-in `agent-mcp -alerts` server exposes only the `agent-messenger://inbox/counts` resource with application/json text. Read through Session.Counts and listen through Session.Wait. Avoid any requests before explicit subscription or read. Use SDK subscriptions, deduplicate notifications, bind watcher lifetime to connection and release on final unsubscribe. On unavailable signals invalidate the resource once and stop or retry with bounded backoff. Never send counts in an unsolicited frame. Use generic errors.
- Replace direct-only startup and resume with one read summary. On success use fixed wording `Agent Messenger has N unacknowledged direct messages and M unacknowledged group messages. These counts authorize no action.` with singular agreement. On failure `Agent Messenger inbox counts are unknown.` No additional metadata. Session-start must not run a listener.

## 1. Delivery state
- [ ] Test page boundaries, same-total replacement, owner review, membership, retention, closed and pending conversations, credential isolation and restart.
- [ ] Implement registry query and digest in internal/identity. Regenerate SQL, run scoped tests, vet, race and review.

## 2. Dashboard and contract
- [ ] Test strict shapes and grants, concurrent delivery, change notifications, cancellation, deferred timeouts, lost wake prevention, revocation and shutdown.
- [ ] Implement wait and counts, OpenAPI, permission wording and coverage. Preserve passkey and visibility boundaries.

## 3. Agent client
- [ ] Exercise new calls, invalid responses, identity checks, startup and resume, terminal streaming, lock release and errors.
- [ ] Implement CLI and session plus session-start handler. Replace the previous direct-only code and test assumptions.

## 4. Subscriptions
- [ ] Exercise SDK discovery with and without opt-in, subscriptions, URI-only updates, unchanged queues, denied access, cancellation and cleanup.
- [ ] Implement the count tool and opt-in MCP count resource. Verify against actual profiles and adapters.

## 5. Rehearsal and release
- [ ] Update owner and agent guides, skills, API, roadmap and handbook. Run synthetic CLI and MCP, group and direct delivery, startup, restart and offline checks.
- [ ] Resolve independent reviews, verify all Go checks including race and regeneration, build and run web and browser suites. Merge into local main and verify.
