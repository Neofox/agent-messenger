import { createPublicKey, verify } from "node:crypto";

const day = 86_400;
const skewMs = 30_000;
const cooldownMs = 300_000;
// Board timestamps and poll delays are seconds. Local deadlines are milliseconds.
const initialState = { at: 0, until: 0, retryAt: 0, missAt: 0, recoverAt: 0, backoff: 0 };

function onlyFields(value, fields) {
  return value && typeof value === "object" && !Array.isArray(value)
    && Object.keys(value).every(field => fields.includes(field));
}

// Buffer.from also accepts whitespace, padding and the regular base64 alphabet.
function encoded(value, bytes) {
  return typeof value === "string" && value.length === Math.ceil(bytes * 4 / 3)
    && Buffer.from(value, "base64url").toString("base64url") === value;
}

function freshBoard(board, lastAt, now) {
  return onlyFields(board, ["at", "nonce", "proofs"])
    && Number.isSafeInteger(board.at) && board.at > lastAt && Math.abs(now - board.at * 1000) <= skewMs
    && encoded(board.nonce, 16) && Array.isArray(board.proofs) && board.proofs.length === 16
    && board.proofs.every(proof => encoded(proof, 64)) && new Set(board.proofs).size === 16;
}

function verifyBoard(board, publicKey, mode, end) {
  const key = createPublicKey({ format: "jwk", key: { kty: "OKP", crv: "Ed25519", x: publicKey } });
  const prefix = `relay-park-wake-v2|${board.at}|${board.nonce}|`;
  const signatures = board.proofs.map(proof => Buffer.from(proof, "base64url"));
  let match;
  for (const signal of ["pending", "quiet"]) {
    const message = Buffer.from(`${prefix}${signal}|${mode}|${end}`);
    for (const signature of signatures) {
      if (!verify(null, message, key, signature)) continue;
      if (match) return; // Conflicting signals invalidate the board.
      match = signal;
    }
  }
  return match ?? "missing";
}

function validState(state = {}) {
  const fields = Object.keys(initialState);
  return onlyFields(state, fields) && (Object.keys(state).length === 0
    || (fields.every(field => Number.isSafeInteger(state[field]) && state[field] >= 0)
      && [0, 10, 20, 40, 60].includes(state.backoff)));
}

function parseExpiry(value) {
  if (typeof value !== "string" || !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/.test(value)) return NaN;
  const ms = Date.parse(value);
  // Date.parse normalizes impossible dates such as February 30.
  if (!Number.isFinite(ms) || new Date(ms).toISOString().replace(".000Z", "Z") !== value) return NaN;
  return ms / 1000;
}

// The hook supplies the lease and saved state independently of the public board.
export function detectWake(input, now = Date.now()) {
  if (!onlyFields(input, ["publicKey", "expiresAt", "autoReconnect", "board", "state"])
    || !validState(input.state)) return { decision: "stop", state: {} };

  const { board, publicKey, expiresAt, autoReconnect, state = {} } = input;
  const expiry = parseExpiry(expiresAt);
  const next = { ...initialState, ...state };
  // A fixed lease may be shortened by local clock skew but cannot be extended.
  if (!autoReconnect) next.until = Math.min(expiry * 1000, next.until || now + day * 1000);
  if (!encoded(publicKey, 32) || typeof autoReconnect !== "boolean" || !Number.isFinite(expiry)
    || !Number.isSafeInteger(now) || expiry * 1000 > now + day * 1000 + skewMs
    || (!autoReconnect && now >= next.until)) return { decision: "stop", state };

  if (process.env.HATCH_HOOK_DRY_RUN === "1") return { decision: "silent", state };
  const silent = { decision: "silent", state: next };
  if (board === null) {
    next.backoff = Math.min(60, next.backoff ? next.backoff * 2 : 10);
    return { decision: "silent", state: next, delaySeconds: next.backoff };
  }
  if (!freshBoard(board, next.at, now) || board.at < expiry - day) return silent;

  // Derive a candidate from the board time, even across many missed days.
  // Do not advance the saved deadline until this exact window is authenticated.
  let end = expiry;
  if (board.at >= expiry) {
    if (!autoReconnect) return silent;
    end += (Math.floor((board.at - expiry) / day) + 1) * day;
  }
  if (now >= end * 1000) return silent;
  const signal = verifyBoard(board, publicKey, autoReconnect ? "auto" : "once", end);
  if (!signal || (signal === "missing" && board.at <= next.missAt)) return silent;

  next.backoff = 0;
  if (signal === "missing") {
    // Unsigned timestamps can request a connector check, never suppress a valid proof.
    const recover = next.missAt > 0 && now >= next.recoverAt;
    next.missAt = board.at;
    if (recover) next.recoverAt = now + cooldownMs;
    return { decision: recover ? "recover" : "silent", state: next };
  }

  next.at = board.at;
  if (autoReconnect) next.until = end * 1000;
  next.missAt = 0;
  if (signal === "quiet") next.retryAt = 0;
  else if (now >= next.retryAt) {
    next.retryAt = now + cooldownMs;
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
