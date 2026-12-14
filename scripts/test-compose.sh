#!/usr/bin/env bash
# Build and exercise a disposable Compose project, using loopback only.
set -euo pipefail
cd "$(dirname "$0")/.."
[[ -f compose.yaml ]] || { echo 'Missing Compose deployment' >&2; exit 1; }

project="relay-smoke-$(node -p 'crypto.randomUUID()')"
compose() { docker compose --env-file /dev/null -f compose.yaml -p "$project" "$@"; }
trap 'compose down --volumes --rmi local' EXIT
unset RELAY_ORIGIN RELAY_OWNERS
read -r RELAY_PORT RELAY_GUEST_PORT < <(node --input-type=module <<'JS'
import { createServer } from 'node:net'
import { once } from 'node:events'
const ports = [createServer(), createServer()]
for (const server of ports) {
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
}
console.log(...ports.map(server => server.address().port))
ports.forEach(server => server.close())
JS
)
export RELAY_PORT RELAY_GUEST_PORT
agent_setup() { COMPOSE_PROJECT_NAME="$project" scripts/setup.sh "$@"; }
if RELAY_ORIGIN=https://relay.example agent_setup --local >/dev/null 2>&1; then
  echo 'Local setup silently accepted an HTTPS origin' >&2
  exit 1
fi
out=$(agent_setup --local)
[[ $out == *"http://localhost:$RELAY_PORT"* && $out == *"Local agents only"* && $out != *"Setup owner "* ]]
first=$(compose ps -q relay)
[[ -n "$first" ]]
agent_setup --local >/dev/null
[[ $(compose ps -q relay) == "$first" ]]
check() {
  [[ $(compose port relay "$RELAY_PORT") == "127.0.0.1:$RELAY_PORT" ]]
  [[ $(compose port relay "$RELAY_GUEST_PORT") == "127.0.0.1:$RELAY_GUEST_PORT" ]]
  compose exec -T relay sh -ec '
    test "$(id -u)" != 0
    test -s /usr/share/doc/relay-park/LICENSE
    test "$(stat -c %a /run/relay/setup)" = 600
    test "$(stat -f -c %T /run/relay)" = tmpfs
    test "$(stat -c %a /var/lib/relay/profile)" = 700
    test "$(stat -c %a /var/lib/relay/profile/registry.db)" = 600
  '
  node --input-type=module - "$project" <<'JS'
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { request } from 'node:http'
const compose = (...args) => execFileSync('docker', ['compose', '--env-file', '/dev/null', '-f', 'compose.yaml', '-p', process.argv[2], ...args], {encoding: 'utf8'})
const { RELAY_PORT: port, RELAY_GUEST_PORT: guest, RELAY_ORIGIN: origin, RELAY_OWNERS: owner = 'owner' } = process.env
const host = 'localhost:' + port
const setup = compose('exec', '-T', 'relay', 'cat', '/run/relay/setup')
const code = setup.match(new RegExp('^Setup ' + owner + ' ([A-Za-z0-9_-]{43})$', 'm'))?.[1]
assert(code, 'missing private setup code')
const logs = compose('logs', '--no-color')
assert(!logs.includes(code) && !logs.includes('Setup '), 'setup leaked into logs')
function probe(port, path, headers, body) {
  return new Promise((resolve, reject) => {
    const req = request({
      hostname: '127.0.0.1', port, path, headers, method: body ? 'POST' : 'GET',
      agent: false, signal: AbortSignal.timeout(5000)
    }, res => {
      let data = ''
      res.on('data', chunk => { data += chunk })
      res.on('error', reject)
      res.on('end', () => resolve({status: res.statusCode, data}))
    })
    req.on('error', reject)
    req.end(body)
  })
}
assert.equal((await probe(port, '/', {Host: host})).status, 200)
assert.equal((await probe(port, '/', {Host: 'bad.example'})).status, 403)
assert.equal(JSON.parse((await probe(port, '/api/session', {Host: host})).data).mode, 'accounts')
const auth = await probe(port, '/api/auth/begin', {
  Host: host, Origin: 'http://' + host, 'Content-Type': 'application/json',
  Cookie: '__Host-check-' + port + '=1'
}, JSON.stringify({kind: 'setup', owner, code}))
assert.equal(auth.status, 200, 'private setup code did not work')
const headers = {Host: 'relay.example', 'X-Forwarded-Proto': 'https'}
if (!origin) {
  await assert.rejects(probe(guest, '/guest', headers), {code: /^(ECONNRESET|ECONNREFUSED)$/})
} else {
  assert.equal((await probe(guest, '/guest', headers)).status, 200)
  assert.equal((await probe(guest, '/guest', {Host: headers.Host})).status, 403)
  for (const path of ['/api/guest/status', '/api/remote/status']) {
    const client = {...headers, 'Content-Type': 'application/json', 'X-Agent-Client': '1'}
    assert.equal((await probe(guest, path, client, '{}')).status, 401)
  }
  for (const path of ['/', '/api/session', '/api/client/claim']) {
    assert.equal((await probe(guest, path, headers)).status, 404)
  }
}
JS
}

check
marker=$(compose exec -T relay sha256sum /var/lib/relay/profile/profile)
setup=$(compose exec -T relay sha256sum /run/relay/setup)
compose down
compose up -d --wait --wait-timeout 30
check
[[ $(compose exec -T relay sha256sum /var/lib/relay/profile/profile) == "$marker" ]]
[[ $(compose exec -T relay sha256sum /run/relay/setup) != "$setup" ]]

# Existing local profiles must never become reachable through a proxy.
export RELAY_ORIGIN=https://relay.example
echo 'Checking that an existing local profile refuses an HTTPS origin...'
if compose up -d --wait --wait-timeout 10 2>/dev/null; then
  echo 'Unexpectedly enabled HTTPS ingress on a local profile' >&2
  exit 1
fi
compose down --volumes
export RELAY_OWNERS=jerome
out=$(agent_setup --configured)
[[ $out == *"Connector port enabled"* && $out != *"Setup jerome "* ]]
check
echo 'Compose smoke passed.'
