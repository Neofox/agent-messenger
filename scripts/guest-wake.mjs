import { createPublicKey, verify } from "node:crypto";

function onlyFields(value, fields) {
  return value && typeof value === "object" && !Array.isArray(value)
    && Object.keys(value).every(field => fields.includes(field));
}

// Buffer.from also accepts whitespace, padding and the regular base64 alphabet.
function encoded(value, bytes) {
  return typeof value === "string" && value.length === Math.ceil(bytes * 4 / 3)
    && Buffer.from(value, "base64url").toString("base64url") === value;
}

function verifyBoard(board, publicKey, lastAt, now) {
  if (!onlyFields(board, ["at", "nonce", "proofs"])
    || !Number.isSafeInteger(board.at) || board.at <= lastAt || Math.abs(now - board.at * 1000) > 30_000
    || !encoded(board.nonce, 16) || !Array.isArray(board.proofs) || board.proofs.length !== 16
    || !board.proofs.every(proof => encoded(proof, 64)) || new Set(board.proofs).size !== 16) return;

  const key = createPublicKey({ format: "jwk", key: { kty: "OKP", crv: "Ed25519", x: publicKey } });
  const prefix = `relay-park-wake-v1|${board.at}|${board.nonce}|`;
  const signatures = board.proofs.map(proof => Buffer.from(proof, "base64url"));
  let match;
  for (const signal of ["pending", "quiet"]) {
    const message = Buffer.from(prefix + signal);
    for (const signature of signatures) {
      if (!verify(null, message, key, signature)) continue;
      if (match) return; // Each enrolled key must sign exactly one slot.
      match = signal;
    }
  }
  return match;
}

function validState(state) {
  const fields = ["at", "retryAt", "until", "misses"];
  return onlyFields(state, fields) && (Object.keys(state).length === 0
    || fields.every(field => Number.isSafeInteger(state[field]) && state[field] >= 0));
}

function parseExpiry(value) {
  if (typeof value !== "string" || !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?Z$/.test(value)) return NaN;
  const ms = Date.parse(value);
  // Date.parse normalizes impossible dates such as February 30.
  if (!Number.isFinite(ms) || !value.startsWith(new Date(ms).toISOString().slice(0, 19))) return NaN;
  return ms;
}

// The hook supplies the lease and saved state independently of the public board.
// Only timestamps and a miss counter ever leave the detector as state.
export function detectWake(input, now = Date.now()) {
  if (!onlyFields(input, ["publicKey", "expiresAt", "board", "state"]) || !validState(input.state ?? {})) {
    return { decision: "stop", state: {} };
  }
  const { board, publicKey, expiresAt } = input;
  const state = input.state ?? {};
  const { at = 0, retryAt = 0, misses = 0 } = state;
  const until = Math.min(parseExpiry(expiresAt), state.until ?? now + 86_400_000);
  if (!encoded(publicKey, 32) || !(now < until) || misses >= 2) return { decision: "stop", state };
  if (process.env.HATCH_HOOK_DRY_RUN === "1") return { decision: "silent", state };

  const signal = verifyBoard(board, publicKey, at, now);
  if (!signal) {
    return {
      decision: misses === 1 ? "stop" : "silent",
      state: { at, retryAt, until, misses: misses + 1 },
    };
  }
  // Only authenticated boards can advance the watermark or rearm delivery.
  const next = { at: board.at, retryAt, until, misses: 0 };
  if (signal === "quiet") next.retryAt = 0;
  else if (now >= retryAt) {
    next.retryAt = now + 300_000;
    return { decision: "wake", state: next };
  }
  return { decision: "silent", state: next };
}

async function readInput() {
  const chunks = [];
  let bytes = 0;
  for await (const chunk of process.stdin) {
    bytes += chunk.length;
    if (bytes > 4096) return null;
    chunks.push(chunk);
  }
  return JSON.parse(Buffer.concat(chunks));
}

if (process.argv[1] === import.meta.filename) {
  const input = await readInput().catch(() => null);
  process.stdout.write(JSON.stringify(detectWake(input)) + "\n");
}
