import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { generateKeyPairSync, randomBytes, sign } from "node:crypto";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { detectWake } from "./guest-wake.mjs";

const detector = fileURLToPath(new URL("./guest-wake.mjs", import.meta.url));
const keys = Array.from({ length: 16 }, () => generateKeyPairSync("ed25519"));
const publicKey = keys[15].publicKey.export({ format: "jwk" }).x;
const now = Math.floor(Date.now() / 1000);
const lease = { publicKey, expiresAt: new Date((now + 3600) * 1000).toISOString() };

function board(at, signal = "pending") {
  const nonce = randomBytes(16).toString("base64url");
  const proofs = keys.map(({ privateKey }, i) => {
    const text = `relay-park-wake-v1|${at}|${nonce}|${i === 15 ? signal : "quiet"}`;
    return sign(null, Buffer.from(text), privateKey).toString("base64url");
  });
  return { at, nonce, proofs };
}

function run(input, dryRun = false) {
  const result = spawnSync(process.execPath, [detector], {
    input: typeof input === "string" ? input : JSON.stringify(input),
    encoding: "utf8",
    env: { HATCH_HOOK_DRY_RUN: dryRun ? "1" : "0" },
  });
  assert.equal(result.status, 0);
  assert.equal(result.stderr, "");
  const output = JSON.parse(result.stdout);
  assert.deepEqual(Object.keys(output).sort(), ["decision", "state"]);
  return output;
}

test("a signed pending board wakes once across separate hook processes", () => {
  const input = { ...lease, board: board(now), state: {} };
  const { decision, state } = run(input);
  assert.equal(decision, "wake");
  assert.equal(run({ ...input, state }).decision, "silent");
});

function tick(board, state = {}, time = now) {
  return detectWake({ ...lease, board, state }, time * 1000);
}

test("only fresh, strictly newer boards count, including after quiet rearms the hook", () => {
  for (const offset of [-31, 31]) assert.equal(tick(board(now + offset)).decision, "silent");
  for (const offset of [-30, 30]) assert.equal(tick(board(now + offset)).decision, "wake");
  const quiet = tick(board(now, "quiet"));
  assert.equal(quiet.decision, "silent");
  assert.equal(tick(board(now), quiet.state).decision, "silent");
  assert.equal(tick(board(now - 1), quiet.state).decision, "silent");
});

test("reject malformed fields, wrong keys, and tampered proofs before trusting a board", () => {
  const b = board(now);
  const unrelated = generateKeyPairSync("ed25519").publicKey.export({ format: "jwk" }).x;
  const invalid = [
    { board: { ...b, at: now + 1 } },
    { board: { ...b, at: String(now) } },
    { board: { ...b, nonce: board(now).nonce } },
    { board: { ...b, nonce: b.nonce + "==" } },
    { board: { ...b, proofs: b.proofs.slice(1) } },
    { board: { ...b, proofs: [b.proofs[0] + "==", ...b.proofs.slice(1)] } },
    { board: { ...b, proofs: [b.proofs[15], ...b.proofs.slice(1)] } },
    { board: { ...b, proofs: [...b.proofs.slice(0, 15), board(now).proofs[15]] } },
    { board: b, publicKey: unrelated },
    { board: b, publicKey: publicKey + "=" },
  ];
  for (const input of invalid) {
    assert.notEqual(detectWake({ ...lease, ...input }, now * 1000).decision, "wake");
  }
});

test("a board with conflicting authenticated signals cannot wake the hook", () => {
  const b = board(now);
  const message = Buffer.from(`relay-park-wake-v1|${b.at}|${b.nonce}|quiet`);
  b.proofs[0] = sign(null, message, keys[15].privateKey).toString("base64url");
  assert.equal(tick(b).decision, "silent");
});

test("two consecutive misses stop the detector and a verified quiet clears a single miss", () => {
  const missed = tick(null);
  assert.equal(missed.decision, "silent");
  const quiet = tick(board(now, "quiet"), missed.state);
  assert.equal(quiet.decision, "silent");
  const replay = tick(board(now), quiet.state);
  assert.equal(replay.decision, "silent");
  const foreign = tick(board(now + 1, "unknown"), replay.state);
  assert.equal(foreign.decision, "stop");
  assert.equal(tick(board(now + 2), foreign.state).decision, "stop");
});

test("pending retries wait five real minutes even with clock skew, unless verified quiet intervenes", () => {
  const first = tick(board(now - 25));
  const next = tick(board(now + 300), first.state, now + 299);
  assert.equal(next.decision, "silent");
  assert.equal(tick(board(now + 301), next.state, now + 300).decision, "wake");
  const unverified = tick(board(now + 1, "unknown"), first.state);
  assert.equal(tick(board(now + 2), unverified.state).decision, "silent");
  const quiet = tick(board(now + 1, "quiet"), first.state);
  assert.equal(tick(board(now + 2), quiet.state).decision, "wake");
});

test("invalid or expired leases stop immediately, including during dry runs", () => {
  const b = board(now);
  for (const expiresAt of ["tomorrow", "2099-02-30T00:00:00Z", new Date(now * 1000).toISOString()]) {
    assert.equal(run({ publicKey, expiresAt, board: b }).decision, "stop");
    assert.equal(run({ publicKey, expiresAt, board: b }, true).decision, "stop");
  }
  assert.equal(run({ ...lease, publicKey: "", board: b }).decision, "stop");
});

test("a valid Go timestamp cannot extend the hook beyond one day of polling", () => {
  const expiresAt = new Date((now + 86_405) * 1000).toISOString().replace(".000Z", ".123456789Z");
  const input = { publicKey, expiresAt, board: board(now, "quiet") };
  const first = detectWake(input, now * 1000);
  assert.equal(first.decision, "silent");
  const later = { ...input, state: first.state, board: board(now + 86_400) };
  assert.equal(detectWake(later, (now + 86_400) * 1000).decision, "stop");
});

test("dry runs suppress wakes and never consume either a proof or a miss", () => {
  const state = tick(board(now - 1, "quiet")).state;
  for (const b of [board(now), null]) {
    assert.deepEqual(run({ ...lease, board: b, state }, true), { decision: "silent", state });
  }
});

test("malformed, oversized, or contaminated input stops without echoing its contents", () => {
  const input = { ...lease, board: board(now), state: { secret: "do not echo" } };
  for (const bad of [input, "do not echo", " ".repeat(4096) + JSON.stringify({ ...input, state: {} })]) {
    assert.deepEqual(run(bad), { decision: "stop", state: {} });
  }
});
