import { createRoot } from "solid-js";
import { afterEach, expect, it, vi } from "vitest";
import {
  activity, createStatus, createWorkspace, initialOwner, inviteError, roster,
} from "./workspace";
import type { Agent, Snapshot } from "./api";

function agent(name: string, status: Agent["status"], owner = "alex"): Agent {
  const active = status === "active";
  return {
    id: owner + "-" + name, name, address: "@" + owner + "/" + name, status,
    read: active, send: active, listen: active,
  };
}

const muse = agent("muse", "active");
const scout = agent("scout", "disabled");
const deepseek = agent("deepseek", "pending");
const alex: Snapshot = {
  owner: "alex", version: 3, agents: [scout, muse, deepseek],
  events: [
    { sequence: 1, at: "2026-12-13T00:00:00Z", agentId: "", name: "muse", kind: "invited", scope: "" },
    { sequence: 2, at: "2026-12-13T00:01:00Z", agentId: muse.id, name: "muse", kind: "claimed", scope: "" },
    { sequence: 3, at: "2026-12-13T00:02:00Z", agentId: scout.id, name: "scout", kind: "disabled", scope: "" },
  ],
};
const sam: Snapshot = { owner: "sam", version: 1, agents: [agent("muse", "active", "sam")], events: [] };

it("accepts only a known simulated owner from the URL", () => {
  expect(initialOwner("?owner=sam")).toBe("sam");
  expect(initialOwner("?owner=../sam")).toBe("alex");
  expect(initialOwner("")).toBe("alex");
});

it("filters by name or address and keeps approvals first", () => {
  expect(roster(alex.agents, " @ALEx/ ")).toEqual([deepseek, muse, scout]);
  expect(roster(alex.agents, "SeeK")).toEqual([deepseek]);
  expect(roster(alex.agents, "none")).toEqual([]);
});

it("includes pre-claim invitations in per-agent history, newest first", () => {
  expect(activity(alex.events, muse)).toEqual([alex.events[1], alex.events[0]]);
  expect(activity(alex.events)).toEqual([alex.events[2], alex.events[1], alex.events[0]]);
});

it("rejects noncanonical or reserved names in this owner only", () => {
  for (const name of ["", "Muse", "1abc", "a b", "a".repeat(33), "scout", "muse", "deepseek"]) {
    expect(inviteError(name, alex.agents)).toBeTruthy();
  }
  for (const name of ["b", "a_1-x", "a".repeat(32), "constructor"]) {
    expect(inviteError(name, alex.agents)).toBe("");
  }
  expect(inviteError("scout", sam.agents)).toBe("");
});

// Control the order of HTTP replies to exercise races and response loss.
function transport() {
  const requests = vi.fn<typeof fetch>().mockResolvedValueOnce(Response.json(alex));
  vi.stubGlobal("fetch", requests);
  return requests;
}

afterEach(() => vi.unstubAllGlobals());

it("clears the view immediately and discards a late response after switching owners", async () => {
  const requests = transport();
  const app = createWorkspace("alex");
  await app.refresh();
  const slow = Promise.withResolvers<Response>();
  requests.mockReturnValueOnce(slow.promise).mockResolvedValueOnce(Response.json(sam));
  const earlier = app.refresh();
  const switching = app.switchOwner("sam");
  expect(app.snapshot()).toBeUndefined();
  await switching;
  slow.resolve(Response.json(alex));
  await earlier;
  expect(app.snapshot()).toEqual(sam);
  expect(requests.mock.calls[2][0]).toBe("/api/owners/sam");
});

const revoke = { kind: "revoke", scope: "send", agentId: muse.id } as const;
const changed = { ...alex, version: 4, agents: [{ ...muse, send: false }] };

it("sends one versioned decision and waits for the authoritative result", async () => {
  const requests = transport();
  const app = createWorkspace("alex");
  await app.refresh();
  const before = app.snapshot()!;
  const delayed = Promise.withResolvers<Response>();
  requests.mockReturnValueOnce(delayed.promise);
  const saving = app.submit(before, revoke);
  await app.submit(before, revoke);
  expect(app.busy()).toBe(true);
  expect(app.snapshot()).toEqual(alex);
  delayed.resolve(Response.json(changed));
  await saving;
  expect(app.snapshot()).toEqual(changed);
  await app.submit(before, revoke);
  expect(requests).toHaveBeenCalledTimes(2);
  const [url, init] = requests.mock.calls[1];
  expect(url).toBe("/api/owners/alex/actions");
  expect(init?.method).toBe("POST");
  expect(JSON.parse(String(init?.body))).toEqual({ version: 3, kind: "revoke", scope: "send", agentId: "alex-muse" });
});

it("ignores an old write and an obsolete confirmation even after switching back", async () => {
  const requests = transport();
  const app = createWorkspace("alex");
  await app.refresh();
  const before = app.snapshot()!;
  const delayed = Promise.withResolvers<Response>();
  requests.mockReturnValueOnce(delayed.promise).mockResolvedValueOnce(Response.json(sam))
    .mockResolvedValueOnce(Response.json(alex));
  const writing = app.submit(before, revoke);
  await app.switchOwner("sam");
  await app.switchOwner("alex");
  delayed.resolve(Response.json(changed));
  await writing;
  await app.submit(before, revoke);
  expect(app.snapshot()).toEqual(alex);
  expect(requests).toHaveBeenCalledTimes(4);
});

it("reloads a conflict and requires a new decision", async () => {
  const requests = transport();
  const app = createWorkspace("alex");
  await app.refresh();
  const before = app.snapshot()!;
  requests.mockResolvedValueOnce(new Response(null, { status: 409 })).mockResolvedValueOnce(Response.json(changed));
  await app.submit(before, revoke);
  expect(app.error()).toMatch(/changed/i);
  expect(app.snapshot()).toEqual(changed);
  await app.submit(before, revoke);
  expect(requests).toHaveBeenCalledTimes(3);
  expect(requests.mock.calls[2][0]).toBe("/api/owners/alex");
});

it("blocks edits after an uncertain commit until a successful read", async () => {
  const requests = transport();
  const app = createWorkspace("alex");
  await app.refresh();
  const before = app.snapshot()!;
  requests.mockRejectedValueOnce(new Error("lost write response")).mockRejectedValueOnce(new Error("offline"));
  await app.submit(before, revoke);
  expect(app.error()).toBeTruthy();
  expect(app.snapshot()).toBeUndefined();
  await app.submit(before, revoke);
  expect(requests).toHaveBeenCalledTimes(3);
  requests.mockResolvedValueOnce(Response.json(changed));
  await app.refresh();
  expect(app.snapshot()).toEqual(changed);
  expect(app.error()).toBe("");
});

it("shows each status for a fresh interval, including repeated messages, and cleans up", () => {
  vi.useFakeTimers();
  try {
    createRoot(dispose => {
      const [message, announce] = createStatus();
      announce("Saved");
      vi.advanceTimersByTime(3000);
      announce("Saved");
      vi.advanceTimersByTime(2000);
      expect(message()).toBe("Saved");
      vi.advanceTimersByTime(3000);
      expect(message()).toBe("");
      announce("Updated");
      expect(message()).toBe("Updated");
      dispose();
      expect(vi.getTimerCount()).toBe(0);
    });
  } finally {
    vi.useRealTimers();
  }
});

it("preserves a decision across an unchanged read but invalidates it for fresh IDs at the same version", async () => {
  const requests = transport();
  const app = createWorkspace("alex");
  await app.refresh();
  const before = app.snapshot()!;
  const restarted = { ...alex, agents: alex.agents.map(agent => ({ ...agent, id: "new-" + agent.id })) };
  requests.mockResolvedValueOnce(Response.json(alex)).mockResolvedValueOnce(Response.json(restarted));
  await app.refresh();
  expect(app.snapshot()).toBe(before);
  await app.refresh();
  expect(app.snapshot()).toEqual(restarted);
  await app.submit(before, revoke);
  expect(requests).toHaveBeenCalledTimes(3);
});
