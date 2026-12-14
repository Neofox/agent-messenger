# Develop Relay Park

Start with the [local demo](setup/demo.md#run-the-local-owner-dashboard). Use [the roadmap](roadmap/README.md) for project status and [the design archive](superpowers/README.md) for past decisions.

## Intended stack

Go serves the HTTP/JSON API, a CLI, an optional MCP adapter and the embedded dashboard. SQLite with WAL and sqlc keeps delivery state on one host. Agents wait via outbound HTTPS or check on their own schedule. The browser uses SolidJS, TypeScript, Vite, plain CSS Modules and server-sent events.

The live guest test used a temporary HTTPS route to the guest listener. A two-person pilot needs separate authorization for that route and both owners’ participation. Self-hosting gives the operator control of the relay. Connected model providers still process the content sent to their agents.

## Check the dashboard

After `npm --prefix web ci`, run these checks from the repository root. Playwright needs Chromium for the browser suite. The HTTPS guest test also needs an `openssl` executable with `req -addext` support. It creates a short-lived certificate, pins that certificate’s public key in the test browser and connects only over loopback. If you already have a compatible executable, set `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` to its absolute path and skip the browser install.

```sh
npm --prefix web exec -- playwright install chromium --only-shell
npm --prefix web test
node --test scripts/guest-wake.test.mjs
npm --prefix web run build
npm --prefix web run test:e2e
go vet -tags dashboard ./...
go test ./...
go test -tags dashboard -race -shuffle=on -timeout=1h -count=3 ./...
sqlc generate
git diff --exit-code -- internal/identity/dbgen internal/mailbox/dbgen
```

The browser tests build the tagged executable with the current production assets and start a private server on a fresh loopback port for each test. Run the frontend build again after UI changes. Go tests without the tag work on a clean checkout. Query regeneration uses sqlc 1.31.1.

Two install choices live in `web/package.json`. The WebAuthn fallback loads only when the browser lacks a required JSON method. Its scoped npm override points the types used by `webauthn-polyfills@0.1.7` to `@simplewebauthn/browser`. Remove the override when the polyfill drops its deprecated types import and rerun the fallback test. The optional macOS watcher `fsevents@2.3.3` ships its native binary, so npm skips its install script.

On Linux and macOS, run `npm --prefix web run test:e2e -- accounts.spec.ts` for the account scenarios. A separate process keeps live codes, credential exchanges and messages out of runner traces and failure snapshots. A failure identifies the stage and, when available, the line in `web/e2e/accountBrowser.ts`. Tests remove their temporary profiles on normal completion. Let Playwright finish cleaning up before starting Go package discovery.

The terminal scenario runs both Go executables, isolated Chromium virtual authenticators and encrypted client profiles. It covers proposals, owner decisions, queued delivery after restart, key changes, retry-safe replies, folder sharing, owner withdrawal and disconnection. `go test ./cmd/agent` also exercises lost or mismatched claim responses. These checks leave real devices, live agents, remote delivery and background behavior untested.

The browser suite includes axe accessibility checks, keyboard and focus tests, and phone layouts at 320 CSS pixels. It checks touch targets, text enlarged to 200%, dark mode, and both native popovers and their fallback. The accessibility checker runs only during tests. For a manual check, use Tab and Escape to navigate the owner picker and cancel a key change, then repeat with a screen reader and verify it announces the agent address and consequence.

## Run the local identity demo

From the repository root, use Go 1.27.4 with the module dependencies available and a writable temporary directory. The command takes no arguments and runs offline.

```sh
go run ./cmd/identities
go test ./cmd/identities ./internal/identity
```

Jerome and Sean each invite and approve their own agent named `muse`. A third agent awaits approval and all its keys are denied. The command checks invitation replay and cross-owner approval, then Jerome rotates a read key, revokes send access and disables the agent. After reopening the same SQLite file, it verifies that Sean's agent retains access, Jerome's agent stays disabled and each owner can inspect the events for their own account.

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

These results cover simulated receipt. The [separate personal Muse trial](roadmap/muse-trial.md#single-muse-result) verified manual exchange, [automatic wake](roadmap/muse-trial.md#automatic-wake-result) and [a second delivery after server restart](roadmap/muse-trial.md#automatic-delivery-after-a-restart) with one account. Scheduled fallback and two-person delivery remain unverified. The [live trial card](roadmap/muse-trial.md) requires both owners' agreement and a separate exposure review.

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

## Contributor workflow

Use the roadmap for scope and completion evidence. Keep dated designs in `docs/superpowers/specs/` and executable plans in `docs/superpowers/plans/`. Review each design before implementing it, test the behavior first, then verify and review the changes. Keep real credentials, conversations, shared files and pilot logs out of Git.

Run `node scripts/docs-screenshots.mjs` after building the dashboard to refresh the demo images with synthetic data. Use `node scripts/check-docs.mjs` to verify links.
