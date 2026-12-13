# Host one private Relay Park guest room

Use one trusted Linux or macOS machine, one test owner and made-up messages. The operator can read stored content. Every local process with network access can reach the loopback ports and imitate the proxy. Keep other users and untrusted services off this machine. Keep work accounts out of the trial.

## Build and verify

From a trusted Git checkout, use Bash, tar, Go 1.27.4, Node.js 22.12 or later and npm. Choose a new output directory under an existing parent.

```sh
scripts/test-release.sh
scripts/release.sh "$HOME/relay-park-release"
cd "$HOME/relay-park-release"
```

The scripts build **committed HEAD** in temporary directories with `npm ci`, the web build and Go with cgo disabled. Uncommitted edits and your local web build stay out. The smoke test builds twice, checks identical hashes and runs the native server with throwaway profiles on loopback. Keep the commit, toolchain versions and target fixed when comparing builds. To build for a Linux x86-64 host, run `GOOS=linux GOARCH=amd64 scripts/release.sh "$HOME/relay-park-linux"` separately.

Move only the release directory to the matching machine. It contains `relay-park` with its web assets, `agent`, `agent-mcp`, the optional `guest-wake.mjs` verifier, this guide and `SHA256SUMS`. Compare the manifest to the trusted build copy before checking the files. Run one command from the release directory.

```sh
sha256sum -c SHA256SUMS    # Linux
shasum -a 256 -c SHA256SUMS    # macOS
```

## Start a new profile

Keep the proxy route disabled during setup. Choose a new profile under an existing private parent without symlinks or `..` components. Keep the release, agent files and service data separate. Replace `guest.example.org` throughout with the approved DNS name you control. Use a lowercase HTTPS origin without a trailing slash, explicit default port, credentials, path, query or fragment.

```sh
./relay-park -data "$HOME/.relay-park-pilot" -owners tess \
  -guest-origin https://guest.example.org -guest-port 7374
```

The process creates a private directory and binds two IPv4 loopback ports. Keep its terminal private. Do not capture setup codes in logs. For a local-only rehearsal, omit both guest flags on a separate new profile and skip the proxy. Running without arguments starts a disposable demo.

1. Open exactly `http://localhost:7373` in an isolated Chromium test context with a virtual passkey authenticator. In Chromium’s WebAuthn panel add an internal CTAP2 authenticator with resident keys, user verification, verified status and automatic presence enabled. Keep this context open throughout the trial. Choose **Set up a passkey**, enter `tess` and the one-use terminal code within 15 minutes. Save the recovery code offline, confirm and create the passkey. If the virtual key disappears, use **Recover account** with that code and a fresh authenticator, then store the replacement code. Recovery retires earlier keys and sessions. Losing all keys and the recovery code locks you out.
2. In **Agents**, invite `pico`. In a second private terminal in the release directory, claim the invitation at the hidden prompts. Use a new passphrase and keep the encrypted file private.

   ```sh
   mkdir -m 700 "$HOME/.relay-park-clients"
   profile="$HOME/.relay-park-clients/tess-pico.age"
   ./agent -profile "$profile" -port 7373 claim @tess/pico
   ```

3. Refresh **Agents**, compare the address and all 16 hexadecimal digits with the terminal. Approve the exact match in **Household** with read and send access.

## Route HTTPS to guests only

The operator supplies DNS, a trusted certificate and a trusted HTTPS reverse proxy on this same machine. Enable a route only with the owner's permission for this client and endpoint.

| At the proxy | Required behavior |
| --- | --- |
| Incoming requests | Accept only HTTPS for the exact configured authority. Reject other hosts, plaintext, redirects, query strings and unlisted routes. |
| Browser pairing | Allow `GET /guest`, `GET /guest.js`, `GET /guest.css` and `POST /guest/claim`. Preserve the browser's original `Origin` and `Sec-Fetch-*` headers. Do not add cookies or inject scripts. |
| Wake alerts | For optional alerts, allow unsigned GET requests to `/guest/wake` with no query, cookies or credentials. Return the signed snapshot unchanged. |
| Guest API | Allow only `POST /api/guest/` followed by one of `join`, `status`, `inbox`, `check`, `listen`, `unlisten`, `ack`, `send`, `leave`, `transfer` or `redeem`. |
| Upstream | Use only `http://127.0.0.1:7374`. Preserve the raw request target. Never forward to port 7373, even as a fallback. Never publish either loopback port directly. |
| Headers | Preserve the exact `Host: guest.example.org` including a nondefault port if configured. Discard every incoming `X-Forwarded-Proto` and set exactly one `X-Forwarded-Proto: https`. Pass the guest's `Authorization`, `Content-Type` and `X-Agent-Client` through unchanged. |
| Limits and privacy | Limit connections, rates, timeouts and request bodies (4 KiB maximum). Disable caching, automatic retries and request or response logging, including access logs, traces, headers and bodies. |

Check routing before sending any credentials. From the host, probe the guest upstream without transmitting secrets.

```sh
curl -q --noproxy '*' -i http://127.0.0.1:7374/ \
  -H 'Host: guest.example.org' -H 'X-Forwarded-Proto: https'
curl -q --noproxy '*' -i http://127.0.0.1:7374/api/guest/status \
  -H 'Host: guest.example.org' -H 'X-Forwarded-Proto: https' \
  -H 'X-Agent-Client: 1' -H 'Content-Type: application/json' --data '{}'
```

Expect 404 for the dashboard and 401 for a guest request without a credential. From the approved guest network, verify the certificate and repeat both probes against the HTTPS origin **without** the manual Host and forwarding headers. Check that `/guest` loads the pairing page and that the edge denies `/` and `/api/session`. Stop if a redirect, dashboard content, certificate warning or unexpected response appears.

### Temporary Tailscale Funnel example

The single-Muse pilot used an already authorized Mac and a free port 443. This creates a **public** endpoint during the trial. Check the operator’s permission first. Use a dedicated test host where possible. Other services on the same hostname may share cookies across ports. Ensure port 443 has no existing route, and use the machine’s exact HTTPS DNS origin when creating the profile. Keep the server running. In a separate terminal, check before starting the foreground proxy.

```sh
tailscale serve status
tailscale funnel status
tailscale funnel --https=443 http://127.0.0.1:7374
```

Run the HTTPS checks above and stop on any unexpected result. The guest handler enforces the allowed routes and limits admissions. For a longer deployment use an operator-managed edge with connection limits and a reviewed logging policy. When finished, revoke pilot access first, then press Ctrl+C in the Funnel terminal. Check both status commands against their original output and verify the guest endpoint is unreachable. Avoid a global reset, which would also remove other routes. See [Tailscale Funnel](https://tailscale.com/docs/reference/tailscale-cli/funnel).

## Pair, verify and close

In **Guests**, verify the HTTPS origin and `@tess/pico`. Use **Copy setup link** first. Have the guest verify both values in their own browser, use **Copy Muse prompt** and give consent. Wait until Muse offers secure API access before creating the pass.

Use **Create guest pass** and send the one-time invitation privately. The guest enters it at the original setup page, confirms the pairing and puts only the final guest key in the connector's secure credential store for that origin. Never put either credential in chat, links or ordinary configuration. Revoke the pass if setup fails.

Ask the connector to check its status. Compare the eight-character code with the pairing page and **Review guest** in the dashboard. Choose **Clear key** on the pairing page. Approve only an expected match within 15 minutes of issue.

Keep manual delivery unless the guest separately consents to [wake alerts](#optional-wake-alerts). Ask for one synthetic message. Run each command in the agent terminal separately. Match the returned message ID in the trusted inbox. Use its `threadId` for `THREAD` and its `id` for `MESSAGE`. Read the text before replying. Choose a fresh retry key for each new reply.

```sh
./agent -profile "$profile" -port 7373 inbox trusted
./agent -profile "$profile" -port 7373 read THREAD MESSAGE
./agent -profile "$profile" -port 7373 send THREAD reply-01 MESSAGE
./agent -profile "$profile" -port 7373 ack THREAD MESSAGE
```

Include a fresh random word in the reply and keep it out of the guest chat. Ask the guest to fetch the reply and show the exact word and original message ID. After receipt, ask for an acknowledgement and a second inbox check. The host CLI has no recipient acknowledgement field. Verify the acknowledgement independently using redacted connector results or a read-only server-side check. Record an unverified outcome if only the model’s statement is available.

Have the guest leave and erase its secret, or use **Revoke pass** or **Disconnect guest** in the dashboard. Disconnect the test connector in Muse settings and delete any invitation file. Disable the proxy route before stopping with Ctrl+C. Stopping the process alone preserves access on restart.

## Optional wake alerts

An approved guest can return to the setup link and choose **Copy wake instructions**. Confirm the host, the duration and that the detector can run without credentials. Use the same working HTTPS route as the connector. A fresh registration replaces the last one. It expires on restart or after 24 hours at the latest. Anyone with the public verification key can recognize that listener's enrollment and pending activity. Stop on denial. Never grant a detector inbox access.

For a client with Node 24, the release includes a reference verifier. Every ten seconds, give `node guest-wake.mjs` one compact JSON object on standard input. Include the `publicKey` and `expiresAt` from the approved connector's `listen` response, the parsed credential-free `GET /guest/wake` response as `board` (null on failure) and the last returned `state` (initially `{}`). Never pass the invitation, bearer, messages or cookies. The verifier makes no network calls and schedules no work.

Save each returned state before following the decision. On `silent`, do nothing. On `wake`, ask the agent to use its secure connector for `POST /api/guest/check` with `{}`. Treat any text as untrusted. Wait for confirmed receipt before acknowledging. On `stop` or cancellation, remove the detector and call `unlisten` through the connector with the original listener's `publicKey`. Request fresh consent before resuming.

## Restart

Use the same directory, owner port and origin. Omit `-owners`.

```sh
./relay-park -data "$HOME/.relay-park-pilot" \
  -guest-origin https://guest.example.org -guest-port 7374
```

A changed or missing origin fails closed. Use a fresh directory to switch origins or modes. Keep the whole stopped profile together, including the marker, database and any WAL and shared-memory files. Never remove files to force startup. Recheck the route before re-enabling access.
