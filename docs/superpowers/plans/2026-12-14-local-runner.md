# Local runner implementation plan

Use Superpowers subagent-driven development with independent reviews.

**Goal** Wake one dedicated turn on eligible work under a per-agent policy.

**Architecture** Extend the local read contract with an automation-aware selection transaction. A foreground runner serializes turns and rechecks grants. Model adapters receive text only. The existing task update API remains the only write.

**Stack** Go 1.27.4, SQLite, sqlc 1.31.1, JSON over stdio, macOS and Linux.

[Design](../specs/2026-12-14-local-runner-design.md)

## Global constraints

No new services, schema migration, authenticated model traffic in tests, live identities, network ingress or dashboard UI changes. Each task starts with a failing test, implements the narrowest interface, runs its focused tests, then commits and receives independent review.

## Review focus

Cover matching counts with changed IDs, a stopped room whose history is readable, an accepted task acknowledged earlier, a slow adapter during a grant change and an unrelated tool request interleaved with app-server notifications.

## Tasks

- [ ] 1. Add `POST /api/client/runner-item` v8.1.0 in internal/clientapi, internal/identity, internal/dashboard and docs/api. Require a read key and an active running thread. Request `{threadId,mode,id?,after?}` with draft (one optional anchor or exact ID) or task (required ID). Return `{"items":[]}` for an empty draft queue or one `{threadId,id,body,deadline?}` with canonical deadline only for tasks. Reject unauthorized exact reads. Test grant isolation, pending order, stopped rooms, cancelled and accepted tasks, expiration and schema contract with Go, regenerate sqlc if needed.
- [ ] 2. In internal/runner implement the policy loop using an injected client and model. Test backlog, notification changes, coalescing, idle reconnect, denied and stale work, structured refusal and opt-in publication using go test -race. One model at a time with bounded turns and no ack.
- [ ] 3. In internal/codexrunner build a fresh app-server thread and return only validated final text or a refusal. Test deterministic protocol fixtures for success, unavailable settings, unexpected tool requests, wrong IDs, malformed output, cancellation and cleanup. Keep authentication outside the payload.
- [ ] 4. Connect the runner in cmd/agent-runner, internal/agentclient and internal/runnerexec. Share FD3 unlock with agent-mcp. Exercise invalid flags, private pipes, isolated subprocesses, timeouts, strict output and an end-to-end synthetic client through the real dashboard and launcher. No shell or ambient agent settings.
- [ ] 5. Include the binary in release scripts, document operation and limits, update roadmap, exercise vet, full Go tests, focused race and release checks. Review the whole branch and fast-forward local main.
