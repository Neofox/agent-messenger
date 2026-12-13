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
const day = 86_400;
const expires = now + 3600;
const utc = at => new Date(at * 1000).toISOString().replace(".000Z", "Z");
const lease = { publicKey, expiresAt: utc(expires), autoReconnect: false };
const auto = { ...lease, autoReconnect: true };

function proof(key, text) {
  return sign(null, Buffer.from(text), key).toString("base64url");
}

function board(at, signal = "pending", mode = "once", end = expires) {
  const nonce = randomBytes(16).toString("base64url");
  const proofs = keys.map(({ privateKey }, i) =>
    proof(privateKey, `relay-park-wake-v2|${at}|${nonce}|${i === 15 ? signal : "quiet"}|${mode}|${end}`));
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
  assert.deepEqual(Object.keys(output).sort(), output.delaySeconds === undefined
    ? ["decision", "state"] : ["decision", "delaySeconds", "state"]);
  return output;
}

function tick(board, state = {}, time = now, settings = lease) {
  return detectWake({ ...settings, board, state }, time * 1000);
}

test("a signed pending board wakes once across separate hook processes", () => {
  const input = { ...lease, board: board(now), state: {} };
  const { decision, state } = run(input);
  assert.equal(decision, "wake");
  assert.deepEqual(run({ ...input, state }), { decision: "silent", state });
});

test("a cold start with the original public lease works after several missed renewals", () => {
  const original = { ...auto, expiresAt: utc(expires - 30 * day) };
  const input = { ...original, board: board(now, "pending", "auto"), state: {} };
  const { decision, state } = run(input);
  assert.equal(decision, "wake");
  assert.equal(state.until, expires * 1000);
  assert.deepEqual(run({ ...input, state }), { decision: "silent", state });
});

test("fixed consent expires at the original deadline even offline or during clock skew", () => {
  const signed = board(expires - 1);
  const first = tick(signed, {}, expires - 1);
  assert.equal(first.decision, "wake");
  for (const b of [signed, null, board(expires, "pending", "once", expires + day)]) {
    assert.equal(tick(b, first.state, expires).decision, "stop");
    assert.equal(tick(b, {}, expires).decision, "stop");
  }
  assert.equal(tick(board(expires), {}, expires - 1).decision, "silent");
});

test("a fixed lease cannot run over 24 local hours when the server clock is ahead", () => {
  const end = now + day + 30;
  const settings = { ...lease, expiresAt: utc(end) };
  const first = tick(board(now + 30, "quiet", "once", end), {}, now, settings);
  assert.equal(first.decision, "silent");
  const last = board(end - 1, "pending", "once", end);
  assert.equal(tick(last, first.state, now + day - 1, settings).decision, "wake");
  assert.equal(tick(last, first.state, now + day, settings).decision, "stop");
  for (const b of [null, {}]) {
    const missed = tick(b, {}, now, settings);
    assert.equal(tick(null, missed.state, now + day, settings).decision, "stop");
  }
});

test("only a signed auto window can cross the daily boundary, even after a long outage", () => {
  const first = tick(board(expires - 2, "quiet", "auto"), {}, expires - 2, auto);
  assert.equal(first.state.until, expires * 1000);
  const cached = tick(board(expires - 1, "pending", "auto"), first.state, expires, auto);
  assert.deepEqual(cached, { decision: "silent", state: first.state });
  const renewed = tick(board(expires, "pending", "auto", expires + day), first.state, expires, auto);
  assert.equal(renewed.decision, "wake");
  assert.equal(renewed.state.until, (expires + day) * 1000);
  const later = expires + 100 * day + 124;
  const offline = tick(null, renewed.state, later, auto);
  assert.equal(offline.decision, "silent");
  assert.equal(offline.state.until, renewed.state.until);
  const wrong = tick(board(later, "pending", "auto", later + day), offline.state, later, auto);
  assert.equal(wrong.decision, "silent");
  assert.equal(wrong.state.at, expires);
  assert.equal(wrong.state.until, renewed.state.until);
  const valid = tick(board(later, "pending", "auto", expires + 101 * day), wrong.state, later, auto);
  assert.equal(valid.decision, "wake");
  assert.equal(valid.state.until, (expires + 101 * day) * 1000);
});

test("refreshing public settings across renewal preserves the pending cooldown", () => {
  const first = tick(board(expires - 1, "pending", "auto"), {}, expires - 1, auto);
  assert.equal(first.decision, "wake");
  const renewed = { ...auto, expiresAt: utc(expires + day) };
  const signed = at => board(at, "pending", "auto", expires + day);
  const next = tick(signed(expires), first.state, expires, renewed);
  assert.equal(next.decision, "silent");
  assert.equal(next.state.at, expires);
  assert.equal(tick(signed(expires + 299), next.state, expires + 299, renewed).decision, "wake");
});

test("the board time bounds the original window and selects the deadline under clock skew", () => {
  const start = expires - day;
  for (const settings of [lease, auto]) {
    const mode = settings.autoReconnect ? "auto" : "once";
    assert.equal(tick(board(start - 1, "pending", mode), {}, start, settings).decision, "silent");
    assert.equal(tick(board(start, "pending", mode), {}, start, settings).decision, "wake");
  }
  const next = board(expires, "pending", "auto", expires + day);
  assert.equal(tick(next, {}, expires - 1, auto).decision, "wake");
});

test("only fresh, strictly newer boards count, including after quiet rearms the hook", () => {
  for (const offset of [-31, 31]) {
    const stale = tick(board(now + offset));
    assert.equal(stale.decision, "silent");
    assert.equal(stale.state.at, 0);
    assert.equal(stale.state.missAt, 0);
  }
  for (const offset of [-30, 30]) assert.equal(tick(board(now + offset)).decision, "wake");
  const quiet = tick(board(now, "quiet"));
  assert.equal(quiet.decision, "silent");
  for (const at of [now, now - 1]) assert.deepEqual(tick(board(at), quiet.state), quiet);
});

test("malformed, stale, conflicting and replayed boards never count as missing proofs", () => {
  const b = board(now);
  const conflict = proof(keys[15].privateKey, `relay-park-wake-v2|${b.at}|${b.nonce}|quiet|once|${expires}`);
  const first = tick(board(now - 2, "quiet"));
  const missing = tick(board(now - 1, "unknown"), first.state);
  assert.equal(missing.decision, "silent");
  for (const invalid of [
    {}, { ...b, extra: "junk" }, { ...b, at: String(now) }, { ...b, nonce: b.nonce + "==" },
    { ...b, proofs: b.proofs.slice(1) },
    { ...b, proofs: [b.proofs[0] + "==", ...b.proofs.slice(1)] },
    { ...b, proofs: [b.proofs[15], ...b.proofs.slice(1)] },
    { ...b, proofs: [conflict, ...b.proofs.slice(1)] },
    board(now - 2), board(now - 31), board(now + 31),
  ]) {
    assert.deepEqual(tick(invalid, missing.state), missing);
  }
});

test("proofs are bound to the key, version, board, signal, mode and deadline", () => {
  const b = board(now);
  const legacy = proof(keys[15].privateKey, `relay-park-wake-v1|${b.at}|${b.nonce}|pending`);
  const unrelated = generateKeyPairSync("ed25519").publicKey.export({ format: "jwk" }).x;
  for (const input of [
    { board: { ...b, at: now + 1 } },
    { board: { ...b, nonce: board(now).nonce } },
    { board: { ...b, proofs: [...b.proofs.slice(0, 15), legacy] } },
    { board: b, publicKey: unrelated },
    { board: board(now, "unknown") },
    { board: board(now, "pending", "auto") },
    { board: b, autoReconnect: true },
    { board: board(now, "pending", "once", expires + 1) },
    { board: board(now, "pending", "auto", expires + day), autoReconnect: true },
  ]) {
    const result = detectWake({ ...lease, ...input, state: {} }, now * 1000);
    assert.equal(result.decision, "silent");
    assert.equal(result.state.at, 0);
    assert.equal(result.state.until, input.autoReconnect ? 0 : expires * 1000);
  }
});

test("failed fetches back off across processes and a fresh board restores normal polling", () => {
  let state = {};
  for (const delay of [10, 20, 40, 60, 60]) {
    const result = run({ ...lease, board: null, state });
    assert.equal(result.decision, "silent");
    assert.equal(result.delaySeconds, delay);
    state = result.state;
  }
  const valid = run({ ...lease, board: board(now), state });
  assert.equal(valid.decision, "wake");
  assert.equal(valid.delaySeconds, undefined);
  assert.equal(run({ ...lease, board: null, state: valid.state }).delaySeconds, 10);
});

test("two distinct fresh misses request recovery without advancing the verified watermark", () => {
  const signed = tick(board(now, "quiet"));
  const lost = board(now + 10, "unknown");
  const first = tick(lost, signed.state);
  assert.equal(first.decision, "silent");
  assert.deepEqual(tick(lost, first.state), first);
  assert.deepEqual(tick(board(now + 9, "unknown"), first.state), first);
  const offline = tick(null, first.state);
  const second = tick(board(now + 20, "unknown"), offline.state);
  assert.equal(second.decision, "recover");
  assert.equal(second.state.at, now);
  assert.equal(second.state.until, signed.state.until);
  assert.equal(tick(board(now + 1), second.state).decision, "wake");
});

test("a verified board clears a miss but cannot bypass the independent recovery cooldown", () => {
  const miss = (at, state) => tick(board(at, "unknown"), state, at);
  const initial = miss(now, {});
  const quiet = tick(board(now + 1, "quiet"), initial.state);
  const one = miss(now + 2, quiet.state);
  assert.equal(one.decision, "silent");
  const two = miss(now + 3, one.state);
  assert.equal(two.decision, "recover");
  const ok = tick(board(now + 4, "quiet"), two.state);
  const next = miss(now + 5, ok.state);
  assert.equal(next.decision, "silent");
  const early = miss(now + 302, next.state);
  assert.equal(early.decision, "silent");
  assert.equal(miss(now + 303, early.state).decision, "recover");
});

test("pending retries wait five real minutes even with clock skew, unless verified quiet intervenes", () => {
  const first = tick(board(now - 25));
  const next = tick(board(now + 300), first.state, now + 299);
  assert.equal(next.decision, "silent");
  assert.equal(tick(board(now + 301), next.state, now + 300).decision, "wake");
  const missed = tick(board(now, "unknown"), first.state);
  const recover = tick(board(now + 1, "unknown"), missed.state);
  assert.equal(recover.decision, "recover");
  assert.equal(tick(board(now + 2), recover.state).decision, "silent");
  const quiet = tick(board(now + 1, "quiet"), first.state);
  assert.equal(tick(board(now + 2), quiet.state).decision, "wake");
});

test("only well-formed, unexpired leases with an explicit boolean mode may run", () => {
  const b = board(now);
  for (const invalid of [
    { publicKey: "" }, { publicKey: publicKey + "=" },
    { autoReconnect: undefined }, { autoReconnect: "false" }, { autoReconnect: 1 },
    { expiresAt: utc(now) }, { expiresAt: "tomorrow" },
    { expiresAt: utc(now + day + 31), autoReconnect: true },
    { expiresAt: "2024-02-30T00:00:00Z", autoReconnect: true },
    { expiresAt: utc(expires).replace("Z", ".123Z") },
    { expiresAt: utc(expires).replace("Z", "+00:00") },
  ]) {
    assert.equal(tick(b, {}, now, { ...lease, ...invalid }).decision, "stop");
  }
  assert.equal(run({ ...lease, expiresAt: utc(now), board: b, state: {} }, true).decision, "stop");
});

test("dry runs never consume a proof, back off or request recovery", () => {
  const state = tick(board(now - 1, "unknown")).state;
  for (const b of [board(now), board(now, "unknown"), null]) {
    assert.deepEqual(run({ ...lease, board: b, state }, true), { decision: "silent", state });
  }
});

test("malformed, oversized, or contaminated input stops without echoing its contents", () => {
  const input = { ...lease, board: board(now), state: {} };
  const badState = { ...tick(input.board).state, retryAt: -1 };
  for (const bad of [
    { ...input, secret: "do not echo" }, { ...input, state: { secret: "do not echo" } },
    { ...input, state: badState }, "do not echo", " ".repeat(4096) + JSON.stringify(input),
  ]) {
    assert.deepEqual(run(bad), { decision: "stop", state: {} });
  }
});
