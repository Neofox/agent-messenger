# Claude Code runner implementation plan

Use Superpowers subagent-driven development with independent reviews.

**Goal** Run one authorized Claude Code turn and verify a linked two-harness exchange.

**Architecture** Reuse the local runner and subprocess lifecycle. The new Claude Code path validates its own CLI envelope, then uses the shared result contract.

**Stack** Go 1.27.4 on macOS and Linux. [Design](../specs/2026-12-14-claude-runner-design.md)

## Global constraints

Work on a separate branch. Test first for each behavior. Use only synthetic identities and keys. No hosted model calls, live accounts, new dependencies, dashboard UI edits or production endpoint overrides.

## Review focus

Check accidental prompt expansion, tool output, missing or null envelope fields, inherited credentials and cross-agent mix-ups. Denials, cancellation and malformed responses must never release an answer.

## Tasks

- [x] 1. In internal/runnerexec add ClaudeTurn(ctx context.Context, path, key, mode, body string) (string, error) sharing the bounded subprocess transport with Turn. Use bare restricted one-turn print mode, exact JSON input on stdin and fixed system instructions. Keep max stdout at 4096 bytes for custom adapters and 64 KiB for the Claude envelope. Test command flags, environment, malformed results, refusal, timeouts and cleanup with fixtures. Run go test -race ./internal/runnerexec.
- [x] 2. In cmd/agent-runner add -claude as an exclusive model option, validate it before unlock, and share FD 4 handling with Codex. Extend tests and internal/dashboard process coverage with synthetic encrypted profiles, separate keys, local drafts, task results and failures. Verify no send or acknowledgement on draft. Run focused Go tests.
- [x] 3. Exercise two actual CLIs end to end using a temporary test build on localhost. Document operation, authorization boundaries, limitations and checks in the runner and delivery guides and roadmap. Check release contents and help, full dashboard Go tests and vet, focused race, Linux build and local release. Independently review, then integrate locally.

## Verification

The launcher and subprocess changes passed independent review. Two additional cases from review now reject a refused subagent request with zero launches and a null per-model tool count. The full Go suite, vet, focused race tests, Linux cross-build, release checks and documentation links passed.

A temporary test build directed Claude Code and Codex CLI to a loopback service backed by the Mac’s on-device model. Both agents started with empty inboxes, generated one draft each and preserved reply links after separate sends. A follow-up task stayed eligible after acceptance and acknowledgement. Explicit publication returned a linked result. The rehearsal used synthetic profiles and keys throughout. Hosted generation, authentication and billing remain untested.
