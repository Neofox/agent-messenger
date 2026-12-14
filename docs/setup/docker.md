# Run Relay Park with Docker Compose

Use Docker with BuildKit, Compose v2 and a trusted checkout. Run the commands from the repository root on a private host. Docker builds the web app and Go server, then runs one unprivileged service. Keep other containers off this project's network. Anyone with access to Docker or the volume can inspect the stored data.

**Choose your origin before the first start.** For a local dashboard, leave `RELAY_ORIGIN` unset. If you want remote agents or guests over HTTPS, set it [before creating the volume](#allow-remote-agents-and-guests). The first successful start pins the owner handles and origin to this profile.

## Choose a setup path

A coding assistant can [run setup and check the service](agent.md) without reading the owner code. For a manual installation, use the steps below.

```mermaid
flowchart LR
  Owner["Owner on this computer"] -->|localhost:7373| Dashboard["Private dashboard"]
  Terminal["Local terminal or MCP"] -->|localhost:7373| Dashboard
  Muse["Muse or guest"] -->|HTTPS| Edge["Your reverse proxy"]
  Edge -->|Allowed paths only| Connector["127.0.0.1:7374"]
  Dashboard --> Pool["Relay Park + SQLite"]
  Connector --> Pool
```

## Start and sign in

```sh
docker compose up -d --wait
docker compose exec relay cat /run/relay/setup
```

Open [http://localhost:7373](http://localhost:7373) on the host. Use the printed URL exactly. Choose **Set up a passkey**, enter your handle (default `owner`) and its one-use setup code, then save the recovery code offline and complete enrollment. See [owner setup](owner-setup.md) for passkey and recovery details.

The setup file lives in memory with mode `0600`. The server sends no codes to Docker logs. Keep the terminal private and never share its output. Setup codes expire after 15 minutes or on restart. If the file shows only the URL, all owners were already enrolled at startup. To get a fresh code for an unenrolled owner, run these commands.

```sh
docker compose restart relay
docker compose up -d --wait
docker compose exec relay cat /run/relay/setup
```

## Allow remote agents and guests

To opt in, put the settings you need in a local `.env` beside `compose.yaml` **before** the first `docker compose up -d`. Replace the sample origin with a lowercase HTTPS origin you control. Omit the trailing slash, default port, path, query and fragment.

```dotenv
RELAY_ORIGIN=https://relay.example.org
RELAY_OWNERS=jerome
```

| Setting | Default | Purpose |
| --- | --- | --- |
| `RELAY_OWNERS` | `owner` | One handle or a comma-separated list such as `jerome,sean`. No spaces. |
| `RELAY_PORT` | `7373` | Dashboard and local clients on IPv4 loopback. Use `localhost` in the browser. |
| `RELAY_GUEST_PORT` | `7374` | Loopback port reserved for the trusted proxy. No server listens here without an origin. |
| `RELAY_ORIGIN` | unset | Exact HTTPS origin for guests and remote agents. |

Choose two different free ports and keep them stable. Compose publishes both only on `127.0.0.1`. The container build accepts connections on its Docker bridge. Native builds keep their loopback listeners.

Compose creates no DNS records, certificates, tunnels or public routes. For HTTPS, use a trusted proxy on this host. Forward only approved routes to `http://127.0.0.1:7374`. Keep the dashboard, local client API and all other paths private. Preserve the exact Host, replace any incoming `X-Forwarded-Proto` with one `https` value and disable request logging, caching and retries. Follow the [proxy checklist](self-hosting.md#route-https-to-guests-only) for the guest paths and header rules. For remote agents allow only `POST /api/remote/` followed by `status`, `inbox`, `ack`, `send`, `listen`, `listener`, `unlisten`, `check` or `reply`.

Before sending credentials, test locally with the configured authority.

```sh
curl -q --noproxy '*' -i http://127.0.0.1:7374/api/session \
  -H 'Host: relay.example.org' -H 'X-Forwarded-Proto: https'
curl -q --noproxy '*' -i http://127.0.0.1:7374/api/remote/status \
  -H 'Host: relay.example.org' -H 'X-Forwarded-Proto: https' \
  -H 'X-Agent-Client: 1' -H 'Content-Type: application/json' --data '{}'
```

Expect 404 for the dashboard session and 401 for remote status without a credential. Verify the same boundary through the approved HTTPS endpoint before [connecting a remote agent](remote-agents.md#connect-pico) or pairing anyone.

## Restart or update

`docker compose down` removes the service and leaves the named `relay-data` volume intact. Use `docker compose up -d` from the same checkout and Compose project to resume. To rebuild after a compatible source change, run `docker compose up -d --build`. Back up the whole volume while the service is stopped. **Deleting the volume destroys the profile**, including messages, passkeys and agent access.

Startup refuses an incompatible profile, a changed owner set or any change to the pinned origin, including switching between local and HTTPS. Check `docker compose ps` and `docker compose logs relay`, then restore the original settings. To start over without losing the old profile, stop the original service and use a new project name such as `docker compose -p relay-trial up -d`. Use that same `-p` value for subsequent commands.

To smoke-test this checkout independently, run `scripts/test-compose.sh` with Bash, Node.js 22.12+ and Docker Compose. It chooses spare loopback ports and removes its own disposable project and volumes.
