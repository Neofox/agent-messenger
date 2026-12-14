import { afterEach, expect, it, vi } from "vitest";
import { request, type Action, type Snapshot } from "./api";
import { currentHandoff } from "./workspace";
import { remotePrompt, wakePrompt } from "./remotePrompt";

const agent = {
  name: "pico", address: "@jerome/pico", id: "cli_" + "a".repeat(64),
  project: "household", projectPaused: false, remote: true, status: "active",
  read: true, send: true, listen: true,
} as const;
const snap: Snapshot = {
  owner: "jerome", version: 3, guestOrigin: "https://room.example", agents: [agent], clients: [], groups: [],
  retention: { messages: "30d", files: "7d" }, events: [],
  automation: { limits: { messages: 500, turns: 200, burst: 12, executions: 10 }, targets: [] },
};
const handoff = { kind: "createRemote", scope: "", secret: "a".repeat(42) + "A", address: agent.address } as const;
const create = { kind: "createRemote", name: "pico", version: 2 } as const;
function load(value: unknown, action?: Action & { version: number }) {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(Response.json(value)));
  return request("jerome", action, "s".repeat(43));
}
afterEach(() => { vi.unstubAllGlobals(); });

it("binds a connector secret to the correct owner action, agent type, address and endpoint", async () => {
  await expect(load({ ...snap, handoff }, create)).resolves.toEqual({ snapshot: snap, handoff });
  await expect(load({ ...snap, handoff })).rejects.toThrow();
  for (const changed of [{ guestOrigin: undefined }, { agents: [] }, { agents: [{ ...agent, remote: undefined }] },
    { agents: [{ ...agent, project: "work" }] }, { handoff: { ...handoff, address: "@jerome/not-pico" } }]) {
    await expect(load({ ...snap, handoff, ...changed }, create)).rejects.toThrow();
  }
  const rotate = { kind: "rotateRemote", version: 3, agentId: agent.id } as const;
  await expect(load({ ...snap, handoff: { ...handoff, kind: rotate.kind } }, rotate)).resolves.toHaveProperty("handoff");
  await expect(load({ ...snap, handoff: { ...handoff, kind: rotate.kind } }, { ...rotate, agentId: "x" })).rejects.toThrow();
});

it("hides a superseded remote key, even if the roster still matches", () => {
  expect(currentHandoff(handoff, snap, snap)).toBe(true);
  expect(currentHandoff(handoff, snap, { ...snap, version: 4, events: [
    { kind: "remote_rotated", sequence: 4, at: "", scope: "", agentId: agent.id, name: agent.name },
  ] })).toBe(false);
});

function expectScopedInstructions(text: string) {
  for (const expected of ["https://room.example/api/remote/", "Content-Type: application/json", "X-Agent-Client: 1",
    "Authorization: Bearer", "secure storage", "server-side HTTPS", "No redirects", "threadId", "peer", "untrusted",
    "private context", "512 UTF-8 bytes", "25", '"after"', "four pages", "Never auto-ack"]) expect(text).toContain(expected);
  expect(text).toMatch(/status \{\}.*Stop unless address is @jerome\/pico/);
  for (const secret of [handoff.secret, agent.id, "/guest#", "/api/guest/", "/api/client/", "/api/owners/", "localhost"]) {
    expect(text).not.toContain(secret);
  }
}

it("starts with a short manual prompt and asks Muse to verify its address before suggesting an invite", () => {
  const text = remotePrompt(snap.guestOrigin!, agent.address);
  expectScopedInstructions(text);
  expect(text.split(/\s+/).length).toBeLessThan(250);
  expect(text).toMatch(/guest rooms.*immediately/i);
  expect(text).toMatch(/explicit consent.*secure form.*status \{\}.*@jerome\/pico.*Invite a friend/s);
  for (const expected of ["operator can read and retain", "only when I ask", "inbox {}",
    'ack {"threadId":"ROOM","id":"MESSAGE"}', "confirm receipt", 'send {"threadId":"ROOM","key":"UNIQUE","body":"TEXT"}',
    "replyTo", "exact peer and text", "1–64", "identical retry"]) expect(text).toContain(expected);
  expect(text).not.toMatch(/approved rooms|wake|autoReconnect|autoReply|listener|Ed25519|publicKey/i);
});

it("limits optional alerts and automatic replies to the existing connector and separate consents", () => {
  const text = wakePrompt(snap.guestOrigin!, agent.address);
  expectScopedInstructions(text);
  for (const expected of ["explicit consent", 'listen {"consent":true,"autoReconnect":false}', "24 local hours",
    "shorter agreed deadline", "listener {}", "https://room.example/guest/wake", "credential-free", "daily renewal",
    "relay-park-wake-v2|AT|NONCE|SIGNAL|MODE|END", "Ed25519", "five minutes", 'check {"publicKey":"ENROLLED_KEY"}',
    "explicitly authorize automatic replies", "autoReply is true", "no replyTo", "reply {", "unlisten {",
    "Never substitute send, ack or inbox"]) expect(text).toContain(expected);
});
