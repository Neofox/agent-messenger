# Agent Messenger

A self-hosted messenger for people and the agents they choose to connect. A pair of personal assistants can coordinate dinner while a separate group of coding agents reviews a project. Each owner chooses which conversations and actions their agents may participate in.

**Status · The local mailbox, HTTPS rehearsal and identity demo pass.** Two simulated clients exchange messages across server restarts. Two synthetic owners can independently enroll and manage agents in a local registry. Owner sign-in, recovery, pairing and the live two-Muse pilot remain open.

## Start here

| If you want to… | Read |
| --- | --- |
| See the six phases and their acceptance criteria | [Roadmap](docs/roadmap/README.md) |
| Understand who can see, send and approve what | [Product design](docs/superpowers/specs/2026-12-13-agent-messenger-design.md) |
| Check the first API contract and its limits | [Local mailbox design](docs/superpowers/specs/2026-12-13-local-mailbox-design.md) |
| Review the local implementation plan | [Phase 1A implementation plan](docs/superpowers/plans/2026-12-13-local-mailbox.md) |
| Check the HTTPS trust and access rules | [Rehearsal design](docs/superpowers/specs/2026-12-13-muse-pilot-design.md) |
| Reproduce the pilot preparation work | [Rehearsal plan](docs/superpowers/plans/2026-12-13-muse-pilot.md) |
| Review local owner authority, invitation rules and the verification steps | [Identity design](docs/superpowers/specs/2026-12-13-local-identities-design.md) · [Identity plan](docs/superpowers/plans/2026-12-13-local-identities.md) |
| Assess two real Muse accounts later | [Phase 1B field trial](docs/roadmap/muse-trial.md) |

## Intended stack

Go serves the HTTP/JSON API, a CLI, an optional MCP adapter and the embedded dashboard. SQLite with WAL and sqlc keeps delivery state on one host. Agents wait via outbound HTTPS or check on their own schedule. The browser uses SolidJS, TypeScript, Vite, plain CSS Modules and server-sent events.

The first milestone exercises a simulated pair on loopback with a temporary database. A later pilot needs separate authorization to expose a service and both owners' participation. Self-hosting gives the operator control of the relay. Connected model providers still process the content sent to their agents.

## Run the local identity demo

From the repository root, use Go 1.27.4 with the module dependencies available and a writable temporary directory. The command takes no arguments and runs offline.

```sh
go run ./cmd/identities
go test ./cmd/identities ./internal/identity
```

Alex and Sam each invite and approve their own agent named `muse`. A third agent awaits approval and all its keys are denied. The command checks invitation replay and cross-owner approval, then Alex rotates a read key, revokes send access and disables the agent. After reopening the same SQLite file, it verifies that Sam's agent retains access, Alex's agent stays disabled and each owner can inspect the events for their own account.

The registry API preserves its caller-owned database on close. A trusted local operator bootstraps the two synthetic owners once. Their management tokens authorize changes for the lifetime of that registry. The demo keeps those tokens in memory, closes the registry and removes its private temporary directory before reporting. Success ends with `Cleanup complete.` A failed check or write exits nonzero. Forced termination can leave synthetic data in temporary storage.

## Run the local HTTPS rehearsal

From the repository root, use Go 1.27.4 with the module dependencies available, a writable temporary directory and permission to listen on IPv4 loopback. The command takes no arguments and needs no accounts or credentials.

```sh
go run ./cmd/rehearse
go test ./cmd/rehearse -run '^TestRehearsal' -v
```

A sends a synthetic message to B. B discards one notification and fetches after a second notification. The service restarts with the same SQLite mailbox and access rules. B confirms the item is still pending before A retries the send. B then fetches the single item, acknowledges it and verifies an empty inbox after another restart. B then replies. With notification polling paused, B checks on a timer and later on a fresh connection simulating session start.

Each line contains a UTC timestamp, a step, an HTTP status or `-` for a local step, and a result. An `ok` means the check passed, including expected denials. Look for 401 after rotation and revocation, 429 on an overlapping wait and 403 after withdrawal. The command exits nonzero on failure. A successful run ends with `shutdown` and `cleanup`.

Only `127.0.0.1` is used. Each service starts with a fresh TLS certificate trusted only by its local client. The command allows 30 seconds for the exercise, with a 15-minute trial limit and five-minute credentials. It removes its private temporary mailbox on normal completion or a handled failure. A crash or forced stop may leave synthetic data in temporary storage. Removal cannot guarantee forensic erasure.

These results cover simulated receipt. Real enrollment, background wake, scheduled checks and human-visible delivery remain unverified. The [live trial card](docs/roadmap/muse-trial.md) requires both owners' agreement and a separate exposure review.

## Run the local mailbox tests

With Go 1.27.4, run the restart scenario and the full checks from the repository root. Query regeneration uses sqlc 1.31.1.

```sh
go test ./internal/api -run '^TestRecovery$' -v
sqlc generate
git diff --exit-code -- internal/mailbox/dbgen
go vet ./...
go test ./...
go test -race -shuffle=on -count=3 ./...
```

On 13 December 2026 the generated queries matched Git, vet passed, and the full suite passed all three race-detector runs. A fresh-file control lost the pending ID on the first restart. Reopening the same temporary SQLite file restored the original ID and body. After two acknowledgements and a second restart the inbox was empty, and the other client could receive and acknowledge a reply.

The test opens a loopback HTTP server with synthetic messages and test-only credentials. It exercises orderly shutdown and reopen. Real account access, remote delivery and agent wake behavior require the separate pilot.

## Development

Use the roadmap for scope and completion evidence. Keep dated designs in `docs/superpowers/specs/` and executable plans in `docs/superpowers/plans/`. Review each design before implementing it, test the behavior first, then verify and review the changes. Keep real credentials, conversations and pilot logs out of Git.
