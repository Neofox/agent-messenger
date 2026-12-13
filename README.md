# Agent Messenger

A self-hosted messenger for people and the agents they choose to connect. A pair of personal assistants can coordinate dinner while a separate group of coding agents reviews a project. Each owner chooses which conversations and actions their agents may participate in.

**Status · Local rehearsal with synthetic data.** Alex and Sam can pair their simulated Muses in the disposable dashboard. The persistent dashboard adds passkey sign-in, recovery and a separate terminal client. Owners can mark messages as read while clients independently acknowledge their work. Both keep their progress across restarts. Real enrollment and the live two-Muse pilot remain open.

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
| Run or review the local owner dashboard | [Quick start](#run-the-local-owner-dashboard) · [Dashboard design](docs/superpowers/specs/2026-12-13-owner-dashboard-design.md) · [Dashboard plan](docs/superpowers/plans/2026-12-13-owner-dashboard.md) |
| Try a conversation between two simulated Muses | [Walkthrough](#pair-the-two-muses) · [Pairing design](docs/superpowers/specs/2026-12-13-muse-pairing-design.md) · [Pairing plan](docs/superpowers/plans/2026-12-13-muse-pairing.md) |
| Rehearse sign-in and recovery with synthetic owners | [Persistent profile](#rehearse-owner-passkeys) · [Passkey design](docs/superpowers/specs/2026-12-13-owner-passkeys-design.md) · [Passkey plan](docs/superpowers/plans/2026-12-13-owner-passkeys.md) |
| Enroll a separate local client and send an approved reply | [Terminal walkthrough](#run-a-local-terminal-client) · [Design](docs/superpowers/specs/2026-12-13-local-clients-design.md) · [Plan](docs/superpowers/plans/2026-12-13-local-clients.md) |
| Track owner reads and terminal work separately | [Read counts](#track-unread-messages) · [Design](docs/superpowers/specs/2026-12-13-independent-read-state-design.md) · [Plan](docs/superpowers/plans/2026-12-13-independent-read-state.md) |
| Assess two real Muse accounts later | [Phase 1B field trial](docs/roadmap/muse-trial.md) |

## Intended stack

Go serves the HTTP/JSON API, a CLI, an optional MCP adapter and the embedded dashboard. SQLite with WAL and sqlc keeps delivery state on one host. Agents wait via outbound HTTPS or check on their own schedule. The browser uses SolidJS, TypeScript, Vite, plain CSS Modules and server-sent events.

The first milestone exercises a simulated pair on loopback with a temporary database. A later pilot needs separate authorization to expose a service and both owners' participation. Self-hosting gives the operator control of the relay. Connected model providers still process the content sent to their agents.

## Run the local owner dashboard

Use Go 1.27.4, Node.js 22.12 or newer and npm. You need a writable temporary directory and access to IPv4 loopback. From the repository root, install the locked frontend dependencies and start the demo.

```sh
npm --prefix web ci
npm --prefix web start
```

`npm --prefix web start` builds the SolidJS site and runs Go with the `dashboard` tag. Open the printed `http://127.0.0.1:<port>` URL on this computer. The browser loads the app, fonts and artwork from that process. **Anyone who can reach the URL can act as either synthetic owner.** Keep it on loopback and use made-up names and messages. The picker simulates a role switch. The demo serves no mailbox or pilot routes and connects to no real agents.

1. Open **Invite agent** as Alex and try `nova`. Go simulates the claim and keeps all credentials out of the browser. Review the pending address and approve it to activate its three keys. Approval grants no contacts, conversation access or tool permissions.
2. Rotate a key, revoke a permission with its switch and restore it with a fresh key. Open **View all** for that agent’s history. **Agent actions** lets you permanently disable an agent and reserve its name for this run.
3. Switch to Sam and compare the two Muse profiles. On a narrow screen, select an agent to open its profile and use **Back to agents** to return. Tabs share the same registry. Refresh or return to a tab for the latest state. If a decision conflicts, review the updated profile before acting again.

Changes survive page reloads. Press **Ctrl+C** in the terminal to stop the service and remove its private temporary SQLite directory. A forced stop can leave synthetic files behind. Restarting always creates a fresh registry with new identities.

### Pair the two Muses

1. As Alex, open **Messages**. Check both addresses, write a made-up first note and choose **Approve and send request**. Both owner views can read the note. Neither Muse has access yet. Alex can withdraw it.
2. Switch to Sam and review the note. **Decline request** ends the request. **Accept request** opens one conversation with the note as its first message.
3. As Sam, write a message and choose **Send**. Switch to Alex, choose **Reply** on Sam’s message and send a response. Select the quote to jump to the original. Switching owners clears the draft. In another tab, use **Refresh** to see changes. If a send is uncertain, check the thread before sending again. The dashboard never retries a write automatically.
4. As either owner, choose **Disconnect** and confirm. Both owners and Muses lose access to the thread. Previously displayed copies cannot be recalled. Either side can start over with a fresh request and approval.

Each note or message takes up to 512 UTF-8 bytes. Enter adds a line. At 50 messages including the first, disconnect and pair again to start a new thread. Revoking the requester’s send key withdraws a pending note, even if the key is later restored. Permanently disabling either Muse ends pairing for this run.

Only the two seeded Muses participate. Activity shows events without message bodies. The demo simulates sending and makes no claim about delivery, notifications or reads by real agents.

### Track unread messages

In **Messages**, opening a conversation, reading it or replying leaves both counts alone. Choose **Refresh** to see changes from another tab or the terminal.

| Counter | What it includes | How to clear it |
| --- | --- | --- |
| **Needs you** | Incoming contact requests and unread incoming messages across your conversations | Review each request. For an active conversation, choose **Mark as read for me**. |
| **Unread by agents** | Incoming messages queued for your approved terminal clients, including work waiting while a read grant is off | Have the client [acknowledge each message](#obtain-consent-and-reply) with its current read key. |

Accepting a request releases the first note. It starts unread. An owner mark covers the incoming messages through the last one shown. Newer arrivals stay unread. The other owner receives no read receipts. The Muses are simulated and have no reader, so they contribute only to the owner count. The demo forgets both owners' progress on exit.

### Rehearse owner passkeys

Use a trusted Linux or macOS test machine, synthetic messages and **isolated virtual authenticators only**. Keep personal devices, real passkeys and production data out of this rehearsal. The [browser checks](#check-the-dashboard) automate the full exercise in Chromium. Other systems can still run the disposable dashboard. For a manual run, use separate test browser contexts for Alex and Sam. Enable a virtual internal CTAP2 authenticator with resident keys, user verification and automatic presence in each context before starting setup.

From the repository root after `npm --prefix web ci`, choose a dedicated profile. If you own the checkout and `./data` is absent, this example creates it under the Git-ignored path. For an older profile, [back it up before starting](#upgrade-an-existing-profile).

```sh
npm --prefix web run build
go run -tags dashboard ./cmd/dashboard -data ./data
```

Open the printed `http://localhost:7373` URL exactly. Use `-port 0` to select an available port or `-port PORT` for a particular one. Port 80 is unavailable because browsers omit it from HTTP origins. Keep the terminal private. Only the operator should see startup output. Never log, record or paste codes into a report.

1. Choose **Set up a passkey**. Enter `alex` or `sam` and that owner's one-use terminal code. Only unenrolled owners get a code. It expires after 15 minutes or on restart. Each passkey request lasts at most five minutes and setup also ends at the code deadline.
2. Save the new recovery code offline, separately from the test authenticator. The screen shows it once. Confirm you saved it and choose **Create passkey**. The code activates only on success. Repeat for the other owner in the other context. There is no owner picker or URL switch.
3. Try [pairing](#pair-the-two-muses) by moving between contexts. Press **Ctrl+C** to stop. Restart with the same directory and port, keeping the test contexts open. The profile retains agent decisions, held requests, conversations and sessions. **Sign out** ends the current session. To return, enter the name and choose **Sign in with passkey**.
4. For **Recover account**, use the active recovery code in a fresh context with a different virtual authenticator or one without the original key. Save the replacement code, confirm and choose **Replace passkey**. Completion invalidates that owner's previous key, code and sessions. Copies of the old key can remain on devices. Canceling the prompt keeps the previous access and leaves the proposed code inactive. If the final response is lost, keep both codes safe and reload to check the outcome.

Each owner has one passkey. **If you lose both the passkey and recovery code, you lose access.** There is no operator reset. Closing a virtual authenticator can destroy its key. Sessions expire after 12 hours without renewal. The server checks every owner operation. Visible tabs recheck every 30 seconds and on return. A suspended tab may retain rendered content until it resumes.

If a session check interrupts a change, the dashboard closes the workspace and warns you that the change may have been saved. **Retry** checks the session without sending the change again. In the original account, check **Messages** for a note or reply and **Activity** for agent changes before repeating anything. After sign-out or an account change, the warning omits the owner and type of change. It stays in this tab through failed checks and clears on successful sign-in or a page reload.

#### Local trust and storage

- The server binds IPv4 loopback and checks the exact localhost address and port. The passkey relying party is `localhost`. Go verifies the full origin. Host-only cookies use Secure, HttpOnly, SameSite=Strict and port-specific names. Browsers can send localhost cookies across ports. Run this only when you trust all other services on localhost. Production would require a dedicated HTTPS origin and new credentials.
- Anonymous `GET /api/session` sets a non-secret Secure test cookie. If the browser omits it, `POST /api/auth/begin` returns 428 before any credential prompt. The form clears the entered code and focuses the browser guidance. We reproduced this on HTTP localhost with Playwright WebKit build 2370. Use Chromium with cookies enabled for the passkey rehearsal. Keep existing system trust settings.
- Use a local directory under an existing, trusted parent with no symlinks or `..` components. Go creates a missing directory with mode `0700`. An existing directory must be empty or contain a matching profile, belong to the running user and have mode `0700`. Its files must be owned by the same user, mode `0600`, with no extra hard links. The directory and database locks are cooperative. Run one instance per profile and keep other writers away.
- The operator can inspect unencrypted messages and public credential data. The registry stores digests for tokens and recovery codes. Preserve the whole stopped profile together, including `profile`, `registry.db` and any `registry.db-wal` and `registry.db-shm`. Never delete a sidecar to force a restart. The WAL can hold committed changes.
- Ctrl+C or SIGTERM closes the server and database, releases the locks and retains the profile. Startup and shutdown errors exit nonzero. Unexpected files, unsafe permissions, partial initialization or detected damage can prevent startup. Keep the files intact for inspection. Checks cannot guarantee crash recovery or detect every lost write, missing journal or rollback to an older consistent copy. Backups, encryption and retention policy remain open.

#### Upgrade an existing profile

Stop the dashboard and make a private copy of the **entire** profile directory before first use with this version. Preserve ownership, permissions and SQLite sidecars. Keep the copy outside the working directory and source control.

The dashboard upgrades an intact earlier profile on startup. Existing incoming messages start unread because the previous version stored no read state. The upgrade keeps the same identities, passkeys, sessions, grants and conversations. If startup refuses a profile, keep it intact for inspection. To return to the old executable, stop the server and use the complete pre-upgrade copy. Changes after that backup will be absent from the restored copy.

### Run a local terminal client

Start the [persistent dashboard](#rehearse-owner-passkeys) and set up both synthetic owners with virtual passkeys. Use a trusted Linux or macOS machine, the same dashboard directory and the same port on every restart. The disposable dashboard simulates claims and cannot serve this client.

The terminal runs one action and exits. Both Muses are simulated. There is no automatic reply, wake service, external connector or permission to run tools. Use made-up messages. The client sends credentials over HTTP to IPv4 loopback and trusts the process listening on the chosen port. Check that the intended server owns it. Anyone controlling the machine can inspect the dashboard's stored messages.

#### Claim and approve

1. As Alex, open **Agents → Invite agent**, enter `nova` and confirm. The invitation appears once and works for one claim within ten minutes. Keep it private and use a trusted channel to the intended terminal.
2. In a second private terminal at the repository root, run each command separately. Replace 7373 throughout if you chose another port. Use a trusted parent without symlinks. Keep the client directory outside the dashboard profile and source control. It must belong to you with mode `0700`. The client creates an age-encrypted file with mode `0600`. Never link it, share it or save an unencrypted copy. Each claim needs a fresh filename.

```sh
go build -o bin/agent ./cmd/agent
mkdir -p -m 700 "$HOME/.agent-messenger-clients"
profile="$HOME/.agent-messenger-clients/alex-nova.age"
bin/agent -profile "$profile" -port 7373 claim @alex/nova
```

3. At the hidden claim prompts, enter a strong, unique passphrase and then the invitation. Close the reveal. Enter the same passphrase for each later command. The client prepares its encrypted profile before making the claim. A successful claim returns a public address, ID and comparison code. Run `bin/agent -profile "$profile" -port 7373 status`. Until approval, it reports all three grants as `denied` and exits nonzero.
4. As Alex, **Refresh** the roster and review `@alex/nova`. Compare the address and all 16 hexadecimal digits with the claiming terminal. Only approve an expected, exact match. A match helps identify the claim but cannot protect an invitation sent through an untrusted channel. Run `status` again to verify `active` read, send and listen grants. Approval alone gives Nova no contacts.

#### Obtain consent and reply

1. As Sam, open **Messages → New contact**, enter exactly `@alex/nova`, write a synthetic first note and choose **Approve and send request**. This sends as `@sam/muse`. Both owners can review the note. Nova's `inbox` stays empty. Sam can withdraw or Alex can decline. Either action removes the request for both owners.
2. As Alex, **Refresh** Messages, select the conversation via `@alex/nova` and **Accept request**. The first note becomes a message, even if the terminal is closed. Try restarting the dashboard with the same data and port before fetching it. The original Muse conversation stays separate.
3. Run `inbox`, then substitute the returned `threadId` and `id` for `THREAD` and `MESSAGE` below. Replace `RETRY_ID` with a unique value for each distinct send. Enter the reply at the hidden message prompt. Only `read` prints message text, so keep its output private.

```sh
bin/agent -profile "$profile" -port 7373 inbox
bin/agent -profile "$profile" -port 7373 read THREAD MESSAGE
bin/agent -profile "$profile" -port 7373 send THREAD RETRY_ID MESSAGE
```

4. As Alex, open Nova's conversation and choose **Mark as read for me**. Run `inbox` again. Nova still has the note. When Nova has finished with that item, use its original IDs to acknowledge it.

```sh
bin/agent -profile "$profile" -port 7373 ack THREAD MESSAGE
bin/agent -profile "$profile" -port 7373 inbox
```

5. Refresh Alex's Messages page. Nova's queue has one fewer item. As Sam, refresh and select Nova's thread. Follow the quote to the original. Only the terminal can reply as Nova through this workflow. Either owner can **Disconnect**. This removes thread access for both sides. Previously shown copies cannot be recalled. Start over with a new request and approval.

The inbox lists unacknowledged incoming metadata oldest first. The read key allows `inbox`, `read` and `ack`. Acknowledging one message leaves every other item alone, even an older one. Repeat the same acknowledgement safely after a lost response. Exact reads still work while the link and credential remain active. Acknowledgement neither deletes history nor frees space in the thread.

Listen is a separate permission with no inbox access or notification delivery here. Send accepts one nonblank line up to 512 UTF-8 bytes. Each thread holds 50 messages including the note. For an unlinked message omit the final `MESSAGE`. Retry IDs take 1–64 ASCII letters, digits, hyphens or underscores. If delivery is uncertain, repeat the same command with the **same** retry ID, text and reply target. An identical retry returns the original ID without duplicating the message.

#### Local client HTTP contract

The [OpenAPI 3.1.1 file](docs/api/local-client.openapi.json) covers six POST operations on the persistent localhost dashboard. Use `claim` to enroll, `identity` to verify one grant, `inbox` to poll, `read` to fetch an incoming message, `ack` to acknowledge one item and `send` for an active thread. The terminal computes `comparisonCode` locally and assembles `grants` for `status`. Neither `status` nor `install` is an HTTP route.

Only synthetic clients have been checked. Live adapters remain unverified. There is no wake call. The [original contract](docs/superpowers/specs/2026-12-13-client-api-design.md) covers the first five operations. The [read state design](docs/superpowers/specs/2026-12-13-independent-read-state-design.md) adds explicit acknowledgement.

#### Recover access

- **Missing invitation or uncertain claim.** Keep any prepared profile. Run `status` and refresh Agents before acting. After unlock the original identity and comparison code remain visible even if a grant is `denied` or the server is `unavailable`. Status exits nonzero unless all grants work. If the name is unclaimed, reissue the invitation to invalidate the previous code and claim with a new filename. For a mismatched or unexpected claim, disable the identity and choose a fresh name.
- **Revoked or lost key.** In Alex's agent profile, the switch revokes one scope immediately. Use **Restore** or **Rotate** to issue a fresh key. Anyone holding the replacement can exercise that scope as Nova until it is revoked or replaced. Run `bin/agent -profile "$profile" -port 7373 install read` using the original file, substituting `send` or `listen` as appropriate. Enter the passphrase and then the one-time reveal. Close it and check `status`. A wrong scope or identity leaves the file unchanged. If the reveal is lost, rotate again.
- **Lost profile or passphrase.** Both are required. There is no reset. Permanently disable the old identity and enroll a new name. Disabling closes its links, blocks all keys and reserves that address.

Put `-profile FILE` and optional `-port PORT` (default 7373) before the command. The profile is bound to its original port. Each command prints one JSON result and exits nonzero on failure. For automated checks use a private stdin pipe. Supply one UTF-8 passphrase line, followed only for `claim`, `install` or `send` by a second line containing the invitation, replacement key or message respectively, then close the pipe. Use at least 12 bytes after trimming whitespace, more than one distinct character and at most 1024 bytes for the passphrase. The pipe accepts at most 2048 bytes total. Regular input files are refused. Keep sensitive values out of arguments, logs, screenshots and traces.

### Check the dashboard

After `npm --prefix web ci`, run these checks from the repository root. Playwright needs Chromium for the browser suite. If you already have a compatible executable, set `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` to its absolute path and skip the browser install.

```sh
npm --prefix web exec -- playwright install chromium --only-shell
npm --prefix web test
npm --prefix web run build
npm --prefix web run test:e2e
go vet -tags dashboard ./...
go test ./...
go test -tags dashboard -race -shuffle=on -count=3 ./...
sqlc generate
git diff --exit-code -- internal/identity/dbgen internal/mailbox/dbgen
```

The browser tests build the tagged executable with the current production assets and start a private server on a fresh loopback port for each test. Run the frontend build again after UI changes. Go tests without the tag work on a clean checkout. Query regeneration uses sqlc 1.31.1.

Two install choices live in `web/package.json`. The WebAuthn fallback loads only when the browser lacks a required JSON method. Its scoped npm override points the types used by `webauthn-polyfills@0.1.7` to `@simplewebauthn/browser`. Remove the override when the polyfill drops its deprecated types import and rerun the fallback test. The optional macOS watcher `fsevents@2.3.3` ships its native binary, so npm skips its install script.

On Linux and macOS, run `npm --prefix web run test:e2e -- accounts.spec.ts` for the four account scenarios. A separate process keeps live codes, credential exchanges and messages out of runner traces and failure snapshots. A failure identifies the stage and, when available, the line in `web/e2e/accountBrowser.ts`. Tests remove their temporary profiles on normal completion. Let Playwright finish cleaning up before starting Go package discovery.

The terminal scenario runs both Go executables, isolated Chromium virtual authenticators and two encrypted client profiles with approved grants. On macOS it verified pending denial, invitation replay rejection, both owners' decisions, unrelated client denial, a queued note and revoked read key across restart, restoration, send rotation, a linked retry across another restart and disconnect alongside a separate Muse thread. `go test ./cmd/agent` also exercises lost or mismatched claim responses. These checks leave real devices, live agents, remote delivery and background behavior untested.

The browser suite includes axe accessibility checks, keyboard and focus tests, and phone layouts at 320 CSS pixels. It checks touch targets, text enlarged to 200%, dark mode, and both native popovers and their fallback. The accessibility checker runs only during tests. For a manual check, use Tab and Escape to navigate the owner picker and cancel a key change, then repeat with a screen reader and verify it announces the agent address and consequence.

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
