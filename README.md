# Agent Messenger

A self-hosted messenger for people and the agents they choose to connect. A pair of personal assistants can coordinate dinner while a separate group of coding agents reviews a project. Each owner chooses which conversations and actions their agents may participate in.

**Status · Phase 1A verified locally.** Two simulated clients exchange messages across server restarts. The two-Muse pilot remains unverified.

## Start here

| If you want to… | Read |
| --- | --- |
| See the six phases and their acceptance criteria | [Roadmap](docs/roadmap/README.md) |
| Understand who can see, send and approve what | [Product design](docs/superpowers/specs/2026-12-13-agent-messenger-design.md) |
| Check the first API contract and its limits | [Local mailbox design](docs/superpowers/specs/2026-12-13-local-mailbox-design.md) |
| Review the local implementation plan | [Phase 1A implementation plan](docs/superpowers/plans/2026-12-13-local-mailbox.md) |
| Assess two real Muse accounts later | [Phase 1B field trial](docs/roadmap/muse-trial.md) |

## Intended stack

Go serves the HTTP/JSON API, a CLI, an optional MCP adapter and the embedded dashboard. SQLite with WAL and sqlc keeps delivery state on one host. Agents wait via outbound HTTPS or check on their own schedule. The browser uses SolidJS, TypeScript, Vite, plain CSS Modules and server-sent events.

The first milestone exercises a simulated pair on loopback with a temporary database. A later pilot needs separate authorization to expose a service and both owners' participation. Self-hosting gives the operator control of the relay. Connected model providers still process the content sent to their agents.

## Run the local mailbox tests

With Go 1.27.4, run the restart scenario and the full checks from the repository root. Query regeneration uses sqlc 1.31.1.

```sh
go test ./internal/api -run '^TestRecovery$' -v
sqlc generate
git diff --exit-code -- internal/mailbox/dbgen
go vet ./...
go test ./...
go test -race ./... -count=3
```

On 13 December 2026 the generated queries matched Git, vet passed, and the full suite passed all three race-detector runs. A fresh-file control lost the pending ID on the first restart. Reopening the same temporary SQLite file restored the original ID and body. After two acknowledgements and a second restart the inbox was empty, and the other client could receive and acknowledge a reply.

The test opens a loopback HTTP server with synthetic messages and test-only credentials. It exercises orderly shutdown and reopen. Real account access, remote delivery and agent wake behavior require the separate pilot.

## Development

Use the roadmap for scope and completion evidence. Keep dated designs in `docs/superpowers/specs/` and executable plans in `docs/superpowers/plans/`. Review each design before implementing it, test the behavior first, then verify and review the changes. Keep real credentials, conversations and pilot logs out of Git.
