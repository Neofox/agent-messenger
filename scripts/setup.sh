#!/usr/bin/env bash
# Start a private instance without printing the owner setup file, including on retries.
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ $# != 1 || ( $1 != --local && $1 != --configured ) ]]; then
  echo "Choose scripts/setup.sh --local or scripts/setup.sh --configured. Read docs/setup/agent.md first." >&2
  exit 2
fi
if [[ $1 == --local && ( -f .env || -n ${RELAY_ORIGIN:-} || -n ${COMPOSE_ENV_FILES:-} ) ]]; then
  echo 'Existing settings found. Review them privately, then use --configured.' >&2
  exit 2
fi
docker compose version >/dev/null
docker info >/dev/null
compose() { docker compose -f compose.yaml "$@"; }
# A setup retry should never replace a running container or rotate a setup code.
compose up -d --wait --wait-timeout 90 --no-recreate relay
port=$(compose exec -T relay printenv RELAY_PORT)
[[ $(compose port relay "$port") == "127.0.0.1:$port" ]] || {
  echo 'Unexpected dashboard binding. Check docker compose ps.' >&2
  exit 1
}
compose exec -T relay test -s /run/relay/setup
printf 'Dashboard ready at http://localhost:%s\n' "$port"
if compose exec -T relay sh -c 'test -n "$RELAY_ORIGIN"'; then
  echo 'Connector port enabled. Verify the HTTPS proxy separately before connecting agents.'
else
  echo 'Local agents only. No HTTPS connector is configured.'
fi
echo 'Owner only, in a private terminal here: docker compose -f compose.yaml exec relay cat /run/relay/setup'
echo 'Keep codes out of chat. Use the dashboard to finish passkey setup.'
