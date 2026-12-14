#!/usr/bin/env bash
# Exercise the shipped directory with no source tree or web server beside it.
set -euo pipefail
cd "$(dirname "$0")/.."

if [[ ! -x scripts/release.sh ]]; then
  echo "Missing executable release builder" >&2
  exit 1
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
echo "Building two independent native releases..."
scripts/release.sh "$work/first" >"$work/first.log" 2>&1 &
first=$!
scripts/release.sh "$work/second" >"$work/second.log" 2>&1 &
second=$!
failed=0
wait "$first" || { cat "$work/first.log" >&2; failed=1; }
wait "$second" || { cat "$work/second.log" >&2; failed=1; }
if (( failed )); then exit 1; fi
if scripts/release.sh "$work/first" 2>/dev/null; then
  echo "Builder reused an existing directory" >&2
  exit 1
else
  [[ $? == 2 ]]
fi

cd "$work"
node --input-type=module <<'JS'
import assert from 'node:assert/strict'
import { execFileSync, spawn, spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { once } from 'node:events'
import { lstatSync, readdirSync, readFileSync } from 'node:fs'
import { request } from 'node:http'
import { createServer } from 'node:net'
import { createInterface } from 'node:readline'

const files = ['LICENSE', 'agent', 'agent-mcp', 'agent-runner', 'guest-wake.mjs', 'local-runner.md', 'relay-park', 'remote-agents.md', 'self-hosting.md']
for (const dir of ['first', 'second']) {
  assert.deepEqual(readdirSync(dir).sort(), ['SHA256SUMS', ...files].sort())
  const manifest = files.map(name => {
    const file = dir + '/' + name
    const stat = lstatSync(file)
    assert(stat.isFile() && stat.size > 0, file)
    if (name === 'LICENSE') assert(readFileSync(file, 'utf8').includes('GNU AFFERO GENERAL PUBLIC LICENSE'))
    else if (!name.includes('.')) assert(stat.mode & 0o100, file)
    return createHash('sha256').update(readFileSync(file)).digest('hex') + '  ' + name + '\n'
  }).join('')
  assert.equal(readFileSync(dir + '/SHA256SUMS', 'utf8'), manifest)
  const help = execFileSync(dir + '/agent-runner', ['-help'], { encoding: 'utf8' })
  assert(help.includes('-mode draft') && help.includes('-mode task') && help.includes('-mode notify'))
  assert(help.includes('-mode reply') && help.includes('-max-depth') && help.includes('-limit'))
  assert(readFileSync(dir + '/remote-agents.md', 'utf8').includes('/api/remote/OPERATION'))
  assert(readFileSync(dir + '/local-runner.md', 'utf8').includes('## Allow automatic replies'))
  assert(help.includes('-claude ') && help.includes('-codex ') && help.includes('FD 4'))
  assert(readFileSync(dir + '/local-runner.md', 'utf8').includes('### Claude Code'))
  const noProfile = spawnSync(dir + '/agent-runner', ['-profile', 'missing', '-address', '@jerome/nova'], { encoding: 'utf8' })
  assert.equal(noProfile.status, 1)
  assert.equal(noProfile.stdout, '')
  const result = execFileSync(process.execPath, [dir + '/guest-wake.mjs'], { input: '{}', encoding: 'utf8' })
  assert.deepEqual(JSON.parse(result), { decision: 'stop', state: {} })
}
assert.equal(readFileSync('first/SHA256SUMS', 'utf8'), readFileSync('second/SHA256SUMS', 'utf8'))
for (const name of ['agent', 'agent-mcp', 'agent-runner', 'relay-park']) {
  const cmd = name === 'relay-park' ? 'dashboard' : name
  const info = execFileSync('go', ['version', '-m', 'first/' + name], { encoding: 'utf8' })
  assert(info.includes('path\tagent-messenger/cmd/' + cmd + '\n'), name)
  assert(info.includes('CGO_ENABLED=0') && info.includes('-trimpath=true'), name)
}

// Choose a spare guest port. Connect only to IPv4 loopback, even for the guest Host.
const socket = createServer()
socket.listen(0, '127.0.0.1')
await once(socket, 'listening')
const guest = socket.address().port
socket.close()
await once(socket, 'close')

function probe(port, path, host, method = 'GET') {
  return new Promise((resolve, reject) => {
    const headers = { Host: host }
    if (port === guest) headers['X-Forwarded-Proto'] = 'https'
    if (method === 'POST') headers['X-Agent-Client'] = '1'
    const req = request({
      hostname: '127.0.0.1', port, path, method, headers, agent: false,
      signal: AbortSignal.timeout(5000)
    }, res => {
      const chunks = []
      res.on('data', chunk => chunks.push(chunk))
      res.on('error', reject)
      res.on('end', () => resolve({ status: res.statusCode, body: Buffer.concat(chunks) }))
    })
    req.on('error', reject)
    req.end()
  })
}

const origin = 'https://guest.example.org'
const proxy = ['-guest-origin', origin, '-guest-port', String(guest)]
const binary = './first/relay-park'
const args = ['-port', '0', '-data']

async function launch(...extra) {
  const child = spawn(binary, [...args, ...extra], { stdio: ['ignore', 'pipe', 'inherit'] })
  const closed = once(child, 'close')
  const timer = setTimeout(() => child.kill('SIGKILL'), 15000)
  try {
    // Only inspect the URL and owner handle. Never echo or save setup codes.
    const lines = createInterface({ input: child.stdout })[Symbol.asyncIterator]()
    const url = (await lines.next()).value
    assert(/^http:\/\/localhost:\d+$/.test(url), 'owner listener did not start')
    assert((await lines.next()).value?.startsWith('Setup tess '), 'missing owner setup')
    const { port, host } = new URL(url)
    const page = await probe(port, '/', host)
    assert.equal(page.status, 200)
    const assets = page.body.toString().match(/\/assets\/[\w.-]+/g) ?? []
    for (const ext of ['.js', '.css']) assert(assets.some(asset => asset.endsWith(ext)), ext)
    for (const asset of assets) {
      const res = await probe(port, asset, host)
      assert(res.status === 200 && res.body.length, asset)
    }
    if (extra.includes('-guest-origin')) {
      assert.equal((await probe(guest, '/', 'guest.example.org')).status, 404)
      for (const path of ['/guest', '/guest.js', '/guest.css', '/guest/wake']) {
        const res = await probe(guest, path, 'guest.example.org')
        assert(res.status === 200 && res.body.length, path)
      }
      assert.equal((await probe(guest, '/api/guest/status', 'guest.example.org', 'POST')).status, 401)
      assert.equal((await probe(port, '/api/guest/status', host, 'POST')).status, 404)
    }
  } finally {
    child.kill('SIGTERM')
    const [code] = await closed
    clearTimeout(timer)
    assert.equal(code, 0, 'dashboard failed')
  }
}

function refused(...extra) {
  const run = spawnSync(binary, [...args, ...extra], { timeout: 5000, stdio: 'ignore' })
  assert.ifError(run.error)
  assert.equal(run.status, 1, 'unexpected startup with ' + extra.join(' '))
}

await launch('local', '-owners', 'tess')
refused('local', ...proxy)
await launch('profile', '-owners', 'tess', ...proxy)
refused('profile')
refused('profile', '-guest-origin', 'https://other.example.org', '-guest-port', String(guest))
refused('profile', '-owners', 'jo', ...proxy)
await launch('profile', ...proxy)
console.log('Release contents, checksums, embedded assets and profile restarts passed.')
JS
