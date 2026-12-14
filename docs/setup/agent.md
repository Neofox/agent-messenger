# Set up Relay Park with an agent

Use a coding assistant with a local shell, Git and Docker Compose v2 on a trusted personal machine. A guest only needs the [invitation page](guest-passes.md). This guide installs the self-hosted service.

## Paste this into your agent

> Set up Relay Park from https://github.com/Neofox/relay-park using docs/setup/agent.md. Check this machine first. Ask whether I need local agents only or also Muse and remote guests. Use the matching setup command. Verify the service and tell me the localhost URL, working directory and owner command. Never access or print the owner setup file, keys or recovery codes. Stop before changing network exposure.

## Instructions for the setup agent

1. Check `git --version`, `docker compose version` and `docker info >/dev/null`. Confirm the Docker context points at this machine. If a prerequisite is missing, report it. Do not install system software or change Docker contexts without permission.
2. Reuse an existing trusted checkout or clone the repository into an unused directory. Never reset a checkout or remove a volume. If the owner already has a pool, reuse that checkout and Compose project. Renaming a directory can change the default Compose project name.
3. Ask which mode the owner wants **before the first start**. Local agents can use the service without an HTTPS endpoint. Personal Muse and remote guests require the owner’s HTTPS origin. A profile pins its mode, origin and owner handles. The default handle is `owner`. If the owner wants different names, have them configure `RELAY_OWNERS` first and use configured mode.
4. Run only the matching command from the checkout. Do not inspect `.env`, dump the environment, run `docker compose config` or read setup files. Do not open a tunnel, change DNS or publish ports.

```sh
# New checkout only
git clone https://github.com/Neofox/relay-park.git
cd relay-park
```

| Owner’s choice | Command |
| --- | --- |
| Local only, fresh checkout with defaults | `scripts/setup.sh --local` |
| Settings already reviewed by the owner | `scripts/setup.sh --configured` |

For remote agents, wait for the owner to set `RELAY_ORIGIN` in `.env` using [the HTTPS guide](docker.md#allow-remote-agents-and-guests). The script starts Compose, waits for health and checks the local dashboard binding. It never configures a public route. Confirm the reported mode matches the owner’s choice. Existing containers are reused. If setup fails, run `docker compose -f compose.yaml ps`, report the failure and preserve all existing data.

5. Report the directory, mode and dashboard URL. Give the owner the command below **to run personally in a private terminal**. Do not execute it on their behalf. Never ask them to paste its output. Stop here until they confirm completion.

## Finish privately as the owner

In the same directory and Compose project, run

```sh
docker compose -f compose.yaml exec relay cat /run/relay/setup
```

Open the printed localhost URL. Choose **Set up a passkey**, enter your handle and one-time code, and store your recovery code offline. If the terminal shows only the URL, use your existing passkey. [Recover access or refresh an expired setup code](docker.md#start-and-sign-in).

Next, [connect a terminal](../integrations/terminal.md) or [verify HTTPS](self-hosting.md#route-https-to-guests-only) and [connect Muse](remote-agents.md). Your coding assistant can help with non-secret checks. Enter invitations and keys only in their designated private forms.
