# Automatic replies implementation plan

Use Superpowers subagent-driven development and independent review.

**Goal** Let two opted-in agents answer each other without an unbounded exchange.

**Architecture** Select and revalidate an exact source, send through one dedicated transaction, and use the foreground runner's normal cancellation and output path.

**Stack** Go 1.27, SQLite, sqlc 1.31.1, macOS and Linux. [Design](../specs/2026-12-14-auto-replies-design.md)

## Global constraints

Use only synthetic identities in local tests. Keep the web UI, database schema and manual sends unchanged. Write failing tests before each behavior. Commit and review each step.

## Review focus

Check concurrent duplicate sends, an expired ancestor, a revoked or replaced key during generation, restart with unread replies and hidden extra model turns past the chain limit.

## Tasks

- [ ] 1. Add shared wire types in internal/clientapi. Extend RunnerRequest with MaxDepth int, required for reply only, and add RunnerReply with ThreadID, ID, Body, ReadDigest, ListenDigest strings and MaxDepth int. Use lower camel case and Valid() bool. Declare MaxReplyDepth = 4. In internal/identity implement ClientRunnerReply(ctx context.Context, sendKey string, req clientapi.RunnerReply) (string, error) and extend ClientRunnerItem. Verify normalized token digests, linked messages, atomic denial, depth and duplicate handling in tests. Regenerate queries.
- [ ] 2. Implement POST /api/client/runner-reply (send bearer, 4096 bytes, returns {id}) and reply selection on runner-item, notify listeners, update contract tests and OpenAPI 8.2.0. In internal/agentclient implement (*Session).Reply(ctx context.Context, threadID, sourceID, text string, maxDepth int) (string, error). Test missing access, malformed replies and body validation.
- [ ] 3. Extend internal/runner.Config with MaxDepth int, Client.Reply, runner loop and cmd/agent-runner options. Support mode reply in internal/runnerexec and internal/codexrunner. Test budgets, refusal, idle filtering, authorization and no automatic retries. Keep existing modes unchanged.
- [ ] 4. Exercise the actual CLI with two encrypted profiles, two automatic linked replies, manual-only ack, rerun and refusals. Update guide, safety notes, roadmap and release checks. Run full Go suite, vet, focused race tests, native release tests, cross-build, final independent review, merge and push main.
