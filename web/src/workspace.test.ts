import { createRoot } from "solid-js";
import { afterEach, expect, it, onTestFinished, vi } from "vitest";
import { guestInstructions, roomPrompt } from "./guestInstructions";
import {
  activity, attention, canHostGuest, compose, currentHandoff, createSession, createStatus, createWorkspace, groupAttention, guestAttention, guestProgress, initialOwner, inviteError, measureMessage, projectError, contactProject, roster,
} from "./workspace";
import { comparisonCode, parseSession, request as requestOwner, type Agent, type OwnerGroup, type Snapshot, type Thread } from "./api";

function agent(name: string, status: Agent["status"], owner = "jerome"): Agent {
  const active = status === "active";
  return {
    id: owner + "-" + name, name, address: "@" + owner + "/" + name, status,
    read: active, send: active, listen: active,
  };
}

const muse = agent("muse", "active");
const scout = agent("scout", "disabled");
const deepseek = agent("deepseek", "pending");
const idle: Thread = { id: "", state: "idle", note: "", messages: [], ownerUnread: 0, agentUnread: 0 };
const jerome: Snapshot = {
  thread: idle,
  owner: "jerome", version: 3, agents: [scout, muse, deepseek],
  events: [
    { sequence: 1, at: "2026-12-13T00:00:00Z", agentId: "", name: "muse", kind: "invited", scope: "" },
    { sequence: 2, at: "2026-12-13T00:01:00Z", agentId: muse.id, name: "muse", kind: "claimed", scope: "" },
    { sequence: 3, at: "2026-12-13T00:02:00Z", agentId: scout.id, name: "scout", kind: "disabled", scope: "" },
  ],
};
const sean: Snapshot = { thread: idle, owner: "sean", version: 1, agents: [agent("muse", "active", "sean")], events: [] };

it("accepts only a known simulated owner from the URL", () => {
  expect(initialOwner("?owner=sean")).toBe("sean");
  expect(initialOwner("?owner=../sean")).toBe("jerome");
  expect(initialOwner("")).toBe("jerome");
});

it("filters by name or address and keeps approvals first", () => {
  expect(roster(jerome.agents, " @jerome/ ")).toEqual([deepseek, muse, scout]);
  expect(roster(jerome.agents, "SeeK")).toEqual([deepseek]);
  expect(roster(jerome.agents, "none")).toEqual([]);
});

it("finds terminals by exact project without matching similarly named projects", () => {
  const reviewer = { ...agent("reviewer", "active"), project: "kite" };
  const author = { ...agent("author", "active"), project: "kite" };
  const other = { ...agent("helper", "active"), project: "kite-run" };
  expect(roster([reviewer, author, other], " kite ")).toEqual([reviewer, author]);
  expect(roster([{ ...other, project: "household" }], "Household")).toHaveLength(1);
});

it("limits # searches to exact projects even when owner and agent names collide", () => {
  const reviewer = { ...agent("reviewer", "active"), project: "jerome" };
  const author = { ...agent("author", "active"), project: "jerome" };
  const helper = { ...agent("helper", "active"), project: "author" };
  const other = { ...agent("other", "active"), project: "jerome-team" };
  const agents = [reviewer, author, helper, other];
  expect(roster(agents, " #Jerome ")).toEqual([reviewer, author]);
  expect(roster(agents, "#author")).toEqual([helper]);
  expect(roster(agents, "jerome")).toEqual(agents);
  expect(roster(agents, "author")).toEqual([author, helper]);
  expect(roster(agents, "@jerome/author")).toEqual([author]);
});

it("does not treat pending terminals as members of an empty project", () => {
  expect(roster([{ ...deepseek, project: "" }], "#")).toEqual([]);
});

it("includes pre-claim invitations in per-agent history, newest first", () => {
  expect(activity(jerome.events, muse)).toEqual([jerome.events[1], jerome.events[0]]);
  expect(activity(jerome.events)).toEqual([jerome.events[2], jerome.events[1], jerome.events[0]]);
});

it("rejects noncanonical or reserved names in this owner only", () => {
  for (const name of ["", "Muse", "1abc", "a b", "a".repeat(33), "scout", "muse", "deepseek"]) {
    expect(inviteError(name, jerome.agents)).toBeTruthy();
  }
  for (const name of ["b", "a_1-x", "a".repeat(32), "constructor"]) {
    expect(inviteError(name, jerome.agents)).toBe("");
  }
  expect(inviteError("scout", sean.agents)).toBe("");
});

it("requires a new private name and never turns private text into shared access", () => {
  const projects = new Map([["kite", true]]);
  for (const name of ["", "Kite", "1abc", "a b", "a".repeat(33), "kite", "household", " household ", "Household"]) {
    expect(projectError(name, projects)).toBeTruthy();
  }
  for (const name of ["a", "new", "a_1-x", "w".repeat(32), "constructor"]) {
    expect(projectError(name, projects)).toBe("");
  }
});

it("uses the registered project for every local name, including muse", () => {
  const agents = [{ ...muse, project: "kite_2-x" }, { ...agent("nova", "active"), project: "household" }];
  expect(contactProject(agents, "@jerome/muse")).toBe("kite_2-x");
  expect(contactProject(agents, "@jerome/nova")).toBe("household");
  expect(contactProject(agents, "@jerome/unknown")).toBeUndefined();
  expect(contactProject([muse], "@jerome/muse")).toBeUndefined();
});

it.each(["muse", "codex", "gemini", "deepseek", "scout"])("allows %s on an empty account", name => {
  expect(inviteError(name, [])).toBe("");
});

// Control the order of HTTP replies to exercise races and response loss.
function transport() {
  const requests = vi.fn<typeof fetch>().mockResolvedValueOnce(Response.json(jerome));
  vi.stubGlobal("fetch", requests);
  return requests;
}

afterEach(() => vi.unstubAllGlobals());

it("clears the view immediately and discards a late response after switching owners", async () => {
  const requests = transport();
  const app = createWorkspace("jerome");
  await app.refresh();
  const slow = Promise.withResolvers<Response>();
  requests.mockReturnValueOnce(slow.promise).mockResolvedValueOnce(Response.json(sean));
  const earlier = app.refresh();
  const switching = app.switchOwner("sean");
  expect(app.snapshot()).toBeUndefined();
  await switching;
  slow.resolve(Response.json(jerome));
  await earlier;
  expect(app.snapshot()).toEqual(sean);
  expect(requests.mock.calls[2][0]).toBe("/api/owners/sean");
});

const revoke = { kind: "revoke", scope: "send", agentId: muse.id } as const;
const changed = { ...jerome, version: 4, agents: [{ ...muse, send: false }] };

it("sends one versioned decision and waits for the authoritative result", async () => {
  const requests = transport();
  const app = createWorkspace("jerome");
  await app.refresh();
  const before = app.snapshot()!;
  const delayed = Promise.withResolvers<Response>();
  requests.mockReturnValueOnce(delayed.promise);
  const saving = app.submit(before, revoke);
  await app.submit(before, revoke);
  expect(app.busy()).toBe(true);
  expect(app.snapshot()).toEqual(jerome);
  delayed.resolve(Response.json(changed));
  await saving;
  expect(app.snapshot()).toEqual(changed);
  await app.submit(before, revoke);
  expect(requests).toHaveBeenCalledTimes(2);
  const [url, init] = requests.mock.calls[1];
  expect(url).toBe("/api/owners/jerome/actions");
  expect(init?.method).toBe("POST");
  expect(JSON.parse(String(init?.body))).toEqual({ version: 3, kind: "revoke", scope: "send", agentId: "jerome-muse" });
});

it("ignores an old write and an obsolete confirmation even after switching back", async () => {
  const requests = transport();
  const app = createWorkspace("jerome");
  await app.refresh();
  const before = app.snapshot()!;
  const delayed = Promise.withResolvers<Response>();
  requests.mockReturnValueOnce(delayed.promise).mockResolvedValueOnce(Response.json(sean))
    .mockResolvedValueOnce(Response.json(jerome));
  const writing = app.submit(before, revoke);
  await app.switchOwner("sean");
  await app.switchOwner("jerome");
  delayed.resolve(Response.json(changed));
  await writing;
  await app.submit(before, revoke);
  expect(app.snapshot()).toEqual(jerome);
  expect(requests).toHaveBeenCalledTimes(4);
});

it("reloads a conflict and requires a new decision", async () => {
  const requests = transport();
  const app = createWorkspace("jerome");
  await app.refresh();
  const before = app.snapshot()!;
  requests.mockResolvedValueOnce(new Response(null, { status: 409 })).mockResolvedValueOnce(Response.json(changed));
  await app.submit(before, revoke);
  expect(app.error()).toMatch(/changed/i);
  expect(app.snapshot()).toEqual(changed);
  await app.submit(before, revoke);
  expect(requests).toHaveBeenCalledTimes(3);
  expect(requests.mock.calls[2][0]).toBe("/api/owners/jerome");
});

it("blocks edits after an uncertain commit until a successful read", async () => {
  const requests = transport();
  const app = createWorkspace("jerome");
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
  const app = createWorkspace("jerome");
  await app.refresh();
  const before = app.snapshot()!;
  const restarted = { ...jerome, agents: jerome.agents.map(agent => ({ ...agent, id: "new-" + agent.id })) };
  requests.mockResolvedValueOnce(Response.json(jerome)).mockResolvedValueOnce(Response.json(restarted));
  await app.refresh();
  expect(app.snapshot()).toBe(before);
  await app.refresh();
  expect(app.snapshot()).toEqual(restarted);
  await app.submit(before, revoke);
  expect(requests).toHaveBeenCalledTimes(3);
});

it("counts UTF-8 bytes including whitespace and rejects overlong or malformed text", () => {
  const exact = "봄".repeat(169) + "\n🌱";
  expect(measureMessage(exact)).toEqual({ bytes: 512, error: "" });
  expect(measureMessage(exact + " ").error).toBeTruthy();
  expect(measureMessage("\ud800").error).toBeTruthy();
  for (const blank of ["", "\n \t", "\u3000", "\u0085"]) {
    expect(measureMessage(blank).error).toBeTruthy();
  }
});

it("observes a disabled peer even when the local owner's event count is unchanged", async () => {
  const requests = transport();
  const app = createWorkspace("jerome");
  await app.refresh();
  const before = app.snapshot()!;
  requests.mockResolvedValueOnce(Response.json({ ...jerome, thread: { ...idle, state: "unavailable" } }));
  await app.refresh();
  expect(app.snapshot()?.thread?.state).toBe("unavailable");
  await app.submit(before, { kind: "request", agentId: muse.id, body: "Hello", key: crypto.randomUUID() });
  expect(requests).toHaveBeenCalledTimes(2);
});

const request = { kind: "request", agentId: muse.id, body: "  안녕\n<봄> 🌱", key: crypto.randomUUID() } as const;
const outgoing = {
  ...jerome, version: 4, thread: { ...idle, state: "outgoing", id: "first", note: request.body },
};

it("reconciles a lost request with one read and never echoes the note in feedback", async () => {
  const requests = transport();
  const app = createWorkspace("jerome");
  await app.refresh();
  requests.mockRejectedValueOnce(new Error(request.body)).mockResolvedValueOnce(Response.json(outgoing));
  await app.submit(app.snapshot()!, request);
  expect(app.snapshot()).toEqual(outgoing);
  expect(app.error()).toMatch(/check Messages before trying again/i);
  expect(app.error()).not.toContain(request.body);
  expect(requests.mock.calls.map(([url, init]) => [url, init?.method ?? "GET"])).toEqual([
    ["/api/owners/jerome", "GET"], ["/api/owners/jerome/actions", "POST"], ["/api/owners/jerome", "GET"],
  ]);
  expect(JSON.parse(String(requests.mock.calls[1][1]?.body))).toEqual({ ...request, version: 3 });
});

it("discards a late note when the owner has switched during reconciliation", async () => {
  const requests = transport();
  const app = createWorkspace("jerome");
  await app.refresh();
  const started = Promise.withResolvers<void>();
  const delayed = Promise.withResolvers<Response>();
  requests.mockRejectedValueOnce(new Error("offline")).mockImplementationOnce(() => {
    started.resolve();
    return delayed.promise;
  }).mockResolvedValueOnce(Response.json(sean));
  const saving = app.submit(app.snapshot()!, request);
  await started.promise;
  await app.switchOwner("sean");
  delayed.resolve(Response.json(outgoing));
  await saving;
  expect(app.snapshot()).toEqual(sean);
  expect(app.error()).toBe("");
});

it("blocks decisions on snapshots with a missing thread", async () => {
  const requests = transport();
  const app = createWorkspace("jerome");
  await app.refresh();
  requests.mockResolvedValueOnce(Response.json({ ...jerome, thread: undefined }));
  await app.refresh();
  expect(app.snapshot()).toBeUndefined();
  expect(app.error()).toBeTruthy();
});

it("omits an empty reply target on the wire and binds replies to the chosen message", () => {
  const before: Snapshot = { ...jerome, thread: { ...idle, state: "active", id: "current" } };
  const body = "  Coffee?\n";
  const plain = compose(before, body, "");
  const reply = compose(before, body, "original");
  expect(plain).toEqual({ kind: "send", body, threadId: "current", key: expect.any(String) });
  expect(plain).not.toHaveProperty("replyTo");
  expect(reply).toEqual({ kind: "send", body, threadId: "current", key: expect.any(String), replyTo: "original" });
  expect(plain!.key).not.toBe(reply!.key);
});

const signedIn = { mode: "accounts", owner: "jerome", sessionId: "first" } as const;
const signedOut = { mode: "accounts", owner: "", sessionId: "" };

it("never assumes demo on failed discovery, malformed accounts or a changed server mode", async () => {
  const requests = vi.fn<typeof fetch>()
    .mockRejectedValueOnce(new Error("offline"))
    .mockResolvedValueOnce(Response.json({ mode: "accounts", owner: "jerome" }))
    .mockResolvedValueOnce(Response.json(signedOut))
    .mockResolvedValueOnce(Response.json({ mode: "demo" }));
  vi.stubGlobal("fetch", requests);
  const auth = createSession();
  await auth.check();
  expect(auth.session()).toBeUndefined();
  expect(auth.error()).toBeTruthy();
  await auth.check();
  expect(auth.session()).toBeUndefined();
  await auth.check();
  expect(auth.session()).toEqual(signedOut);
  await auth.check();
  expect(auth.session()).toBeUndefined();
  expect(auth.error()).toBeTruthy();
});

it("retains only the identical session and blocks automatic entry into a replacement", async () => {
  const requests = vi.fn<typeof fetch>()
    .mockResolvedValueOnce(Response.json(signedIn))
    .mockResolvedValueOnce(Response.json(signedIn))
    .mockResolvedValueOnce(Response.json({ ...signedIn, sessionId: "second" }))
    .mockResolvedValueOnce(Response.json(signedIn))
    .mockRejectedValueOnce(new Error("offline"));
  vi.stubGlobal("fetch", requests);
  const auth = createSession();
  await auth.check();
  const first = auth.session();
  expect(first).toEqual(signedIn);
  await auth.check();
  expect(auth.session()).toBe(first);
  await auth.check();
  expect(auth.session()).toBeUndefined();
  expect(auth.error()).toMatch(/changed/i);
  await auth.check();
  await auth.check();
  expect(auth.session()).toBeUndefined();
  expect(auth.error()).toBeTruthy();
});

it("clears on logout before the server responds and ignores a late session check", async () => {
  const delayed = Promise.withResolvers<Response>();
  const requests = vi.fn<typeof fetch>().mockResolvedValueOnce(Response.json(signedIn))
    .mockReturnValueOnce(delayed.promise).mockResolvedValueOnce(Response.json(signedOut));
  vi.stubGlobal("fetch", requests);
  const auth = createSession();
  await auth.check();
  const previous = auth.check();
  const ending = auth.logout();
  expect(auth.session()).toBeUndefined();
  await ending;
  const [path, init] = requests.mock.calls[2];
  expect(path).toBe("/api/auth/logout");
  expect(new Headers(init?.headers).get("X-Owner-Session")).toBe("first");
  expect(init?.body).toBe("{}");
  delayed.resolve(Response.json(signedIn));
  await previous;
  expect(auth.session()).toEqual(signedOut);
});

const emptyAccount: Snapshot = {
  owner: "jerome", version: 1, agents: [], clients: [], groups: [], retention: { messages: "30d", files: "7d" },
  automation: { limits: { messages: 500, turns: 200, burst: 12, executions: 10 }, targets: [] },
  events: [{ sequence: 1, at: "2026-12-13T00:00:00Z", agentId: "", name: "", kind: "owner_created", scope: "" }],
};
function terminal(name: string, hex: string, project = "household") {
  return { ...agent(name, "active"), id: "cli_" + hex.repeat(64), project, projectPaused: false };
}

const registeredMuse = terminal("muse", "1");
const account = { ...emptyAccount, agents: [registeredMuse], version: 3 };
const revokeKey = { ...revoke, agentId: registeredMuse.id };
const revoked = { ...account, version: 4, agents: [{ ...registeredMuse, send: false }] };

function ownerTransport(initial: unknown = account) {
  const requests = vi.fn<typeof fetch>().mockResolvedValueOnce(Response.json(initial))
    .mockResolvedValueOnce(Response.json(signedIn));
  vi.stubGlobal("fetch", requests);
  return requests;
}

it("binds account sessions and household links to canonical custom handles", async () => {
  const owner = "rhea-2";
  expect(parseSession({ ...signedIn, owner }).mode).toBe("accounts");
  for (const invalid of ["a.b", "../jerome", "A", "a/agent", "x".repeat(33), "x\n"]) {
    expect(() => parseSession({ ...signedIn, owner: invalid })).toThrow();
  }
  const local = "@" + owner + "/muse";
  const link = { local, peer: "@sue_1/notes", thread: { ...idle, id: "one", state: "incoming", note: "Check it" } };
  const snapshot = { ...emptyAccount, owner, agents: [{ ...registeredMuse, address: local }], clients: [link] };
  ownerTransport(snapshot);
  expect((await requestOwner(owner, undefined, "session")).snapshot).toEqual(snapshot);
  ownerTransport({ ...snapshot, clients: [{ ...link, peer: "@sue.1/notes" }] });
  await expect(requestOwner(owner, undefined, "session")).rejects.toThrow();
});

it("opens a fresh account with no agents, demo thread, or authoring", async () => {
  ownerTransport(emptyAccount);
  const { app } = bound();
  await app.refresh();
  expect(app.snapshot()).toEqual(emptyAccount);
  expect(attention(app.snapshot()!)).toEqual({ requests: 0, messages: 0, agents: 0, needsYou: 0 });
  expect(compose(app.snapshot()!, "hello", "")).toBeUndefined();
});

it("rejects missing client lists, simulated identities and mixed snapshots in accounts", async () => {
  for (const invalid of [jerome, { ...account, clients: undefined }, { ...account, thread: idle },
    { ...account, agents: [muse] }, { ...account, agents: [{ ...registeredMuse, project: "" }] }]) {
    vi.stubGlobal("fetch", vi.fn<typeof fetch>().mockResolvedValueOnce(Response.json(invalid))
      .mockResolvedValueOnce(Response.json(signedIn)));
    const { app, auth } = bound();
    await app.refresh();
    expect(app.snapshot()).toBeUndefined();
    expect(auth.session()).toBeUndefined();
  }
});

it.each([
  { projectPaused: undefined }, { projectPaused: null }, { project: ["household"] },
  { status: "pending", project: undefined }, { status: "disabled", project: null },
])("requires explicit terminal project state in account snapshots (#%#)", async fields => {
  const invalid = { ...account, agents: [{ ...registeredMuse, ...fields }] };
  vi.stubGlobal("fetch", vi.fn<typeof fetch>().mockResolvedValueOnce(Response.json(invalid))
    .mockResolvedValueOnce(Response.json(signedIn)));
  const { app, auth } = bound();
  await app.refresh();
  expect(app.snapshot()).toBeUndefined();
  expect(auth.session()).toBeUndefined();
});

it("rejects client lists in the demo", async () => {
  vi.stubGlobal("fetch", vi.fn<typeof fetch>().mockResolvedValueOnce(Response.json({ ...jerome, clients: [] })));
  const app = createWorkspace("jerome");
  await app.refresh();
  expect(app.snapshot()).toBeUndefined();
  expect(app.error()).toBeTruthy();
});

it("binds reads and actions to the public session and closes on 401 without reconciliation", async () => {
  const requests = ownerTransport();
  requests.mockResolvedValueOnce(new Response(null, { status: 401 }));
  let denied = false;
  const app = createRoot(dispose => {
    onTestFinished(() => dispose());
    return createWorkspace("jerome", { sessionId: "first", deny: () => { denied = true; } });
  });
  await app.refresh();
  const before = app.snapshot()!;
  await app.switchOwner("sean");
  expect(app.owner()).toBe("jerome");
  await app.submit(before, revokeKey);
  expect(denied).toBe(true);
  expect(app.snapshot()).toBeUndefined();
  await app.submit(before, revokeKey);
  expect(requests.mock.calls.map(([path]) => path)).toEqual([
    "/api/owners/jerome", "/api/session", "/api/owners/jerome/actions",
  ]);
  for (const [path, init] of requests.mock.calls) {
    if (path === "/api/session") continue;
    expect(new Headers(init?.headers).get("X-Owner-Session")).toBe("first");
  }
});

it("discards late actions and rejects stale callbacks after the workspace unmounts", async () => {
  const requests = ownerTransport();
  const delayed = Promise.withResolvers<Response>();
  requests.mockReturnValueOnce(delayed.promise);
  const { app, dispose } = createRoot(dispose => ({
    app: createWorkspace("jerome", { sessionId: "first", deny: () => {} }), dispose,
  }));
  await app.refresh();
  const before = app.snapshot()!;
  const earlier = app.submit(before, revokeKey);
  dispose();
  delayed.resolve(Response.json(revoked));
  expect(await earlier).toBeUndefined();
  expect(app.snapshot()).toBeUndefined();
  await app.submit(before, revokeKey);
  await app.refresh();
  expect(requests.mock.calls.map(([path]) => path)).toEqual([
    "/api/owners/jerome", "/api/session", "/api/owners/jerome/actions",
  ]);
});

it("clears a verified workspace on a failed session check without claiming sign out", async () => {
  vi.stubGlobal("fetch", vi.fn<typeof fetch>().mockResolvedValueOnce(Response.json(signedIn))
    .mockResolvedValueOnce(new Response(null, { status: 500 })));
  const auth = createSession();
  await auth.check();
  expect(auth.session()).toEqual(signedIn);
  await auth.check();
  expect(auth.session()).toBeUndefined();
  expect(auth.error()).toMatch(/verify/i);
  expect(auth.notice()).toBe("");
});

const allow = { kind: "allow", threadId: "proposal" } as const;
const mark = { kind: "markRead", threadId: "pair", messageId: "first" } as const;
it.each([[allow, "Messages"], [mark, "Messages"], [revokeKey, "Activity"]] as const)(
  "warns where to check a lost command result without repeating the write (#%#)",
  async (command, destination) => {
    const requests = ownerTransport().mockRejectedValueOnce(new Error("lost response"));
    const { auth, app } = bound();
    await app.refresh();
    const before = app.snapshot()!;
    await app.submit(before, command);
    await app.submit(before, command);
    expect(app.snapshot()).toBeUndefined();
    expect(auth.session()).toBeUndefined();
    expect(auth.error()).toContain(destination);
    expect(auth.error()).toMatch(/before/i);
    expect(requests.mock.calls.filter(([, init]) => init?.method === "POST")).toHaveLength(1);
  },
);

const nova = { ...agent("nova", "pending"), id: "cli_a0b1c2d3e4f56789" + "f".repeat(48) };
const invite = { kind: "invite", name: "nova" } as const;
const issued = {
  ...account, version: 4,
  handoff: { kind: "invite", address: "@jerome/nova", scope: "", secret: "x".repeat(43) },
};

function bound() {
  const auth = createSession();
  auth.login(signedIn);
  const { app, dispose } = createRoot(dispose => ({
    app: createWorkspace("jerome", { sessionId: signedIn.sessionId, deny: auth.deny }), dispose,
  }));
  onTestFinished(dispose);
  return { app, auth, dispose };
}

const received = { id: "first", from: "@sean/muse", at: "2026-12-13T00:00:00Z", replyTo: "", body: "Hello" };
const pair = { ...idle, id: "pair", state: "active" as const, messages: [received], ownerUnread: 1 };
const client = { local: "@jerome/nova", peer: "@sean/muse", thread: { ...pair, id: "client", agentUnread: 1 } };

const file = { ...received, id: "second", from: registeredMuse.address, attachment: "file", body: "Shared a file." } as const;
const unshare = { kind: "unshare", threadId: pair.id, messageId: file.id } as const;
function withFile(message: unknown = file) {
  return { ...account, clients: [{ local: registeredMuse.address, peer: received.from,
    thread: { ...pair, messages: [received, message] } }] };
}

it("rejects attachment details, mismatched bodies, replies and attachments on first notes or demo messages", async () => {
  for (const change of [
    { attachment: "bundle" }, { attachment: "folder" }, { attachment: "" }, { attachment: null },
    { body: "private.txt" }, { attachment: "removed", body: "private.txt" }, { replyTo: received.id },
    { name: "private.txt" }, { data: "data" }, { id: received.id }, { id: "" },
  ]) {
    ownerTransport(withFile({ ...file, ...change }));
    const { app } = bound();
    await app.refresh();
    expect(app.snapshot()).toBeUndefined();
  }
  ownerTransport({ ...account, clients: [{ local: registeredMuse.address, peer: received.from,
    thread: { ...pair, messages: [file] } }] });
  const { app } = bound();
  await app.refresh();
  expect(app.snapshot()).toBeUndefined();

  vi.stubGlobal("fetch", vi.fn<typeof fetch>().mockResolvedValueOnce(
    Response.json({ ...jerome, thread: { ...pair, messages: [received, file] } })));
  const demo = createWorkspace("jerome");
  await demo.refresh();
  expect(demo.snapshot()).toBeUndefined();
});

it("never submits removal for another owner's share, a regular note or an outdated view", async () => {
  const removed = withFile({ ...file, attachment: "removed" });
  const requests = ownerTransport(withFile({ ...file, from: received.from }))
    .mockResolvedValueOnce(Response.json(withFile())).mockResolvedValueOnce(Response.json(signedIn))
    .mockResolvedValueOnce(Response.json(removed)).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  await app.submit(app.snapshot()!, unshare);
  await app.refresh();
  const before = app.snapshot()!;
  expect(before).toEqual(withFile());
  await app.submit(before, { ...unshare, messageId: received.id });
  await app.refresh();
  expect(app.snapshot()).toEqual(removed);
  await app.submit(before, unshare);
  await app.submit(app.snapshot()!, unshare);
  expect(requests.mock.calls.some(([, init]) => init?.method === "POST")).toBe(false);
});

it("directs the sender to Messages after a lost removal result without repeating the write", async () => {
  const requests = ownerTransport(withFile()).mockRejectedValueOnce(new Error("lost response"));
  const { app, auth } = bound();
  await app.refresh();
  const before = app.snapshot()!;
  await app.submit(before, unshare);
  await app.submit(before, unshare);
  expect(auth.error()).toMatch(/check Messages .*before/i);
  const writes = requests.mock.calls.filter(([, init]) => init?.method === "POST");
  expect(writes).toHaveLength(1);
  expect(JSON.parse(String(writes[0][1]?.body))).toEqual({ ...unshare, version: before.version });
});

it("counts each incoming decision once and separates terminal backlog from owner attention", () => {
  expect(attention(jerome)).toEqual({ requests: 0, messages: 0, needsYou: 0, agents: 0 });
  expect(attention({
    ...account, agents: [...terminals, terminal("star", "4")], clients: [
      { local: "@jerome/muse", peer: "@sean/muse", thread: pair },
      client,
      { ...client, local: "@jerome/orbit", thread: { ...pair, id: "orbit", ownerUnread: 0, agentUnread: 1 } },
      { ...client, local: "@jerome/star", thread: { ...idle, state: "incoming" as const, id: "in", note: "Hello" } },
      { local: "@jerome/muse", peer: "@sean/star", thread: { ...idle, state: "outgoing" as const, id: "out", note: "Hello" } },
    ],
  })).toEqual({ requests: 1, messages: 2, needsYou: 3, agents: 2 });
});

it("refreshes terminal and owner counts independently without an audit event", async () => {
  const requests = vi.fn<typeof fetch>();
  vi.stubGlobal("fetch", requests);
  const { app } = bound();
  for (const [direct, owner, agent] of [[1, 1, 1], [1, 1, 0], [1, 0, 0], [0, 0, 0]]) {
    const snapshot = {
      ...account, agents: terminals,
      clients: [
        { local: "@jerome/muse", peer: "@sean/muse", thread: { ...pair, ownerUnread: direct } },
        { ...client, thread: { ...client.thread, ownerUnread: owner, agentUnread: agent } },
      ],
    };
    requests.mockResolvedValueOnce(Response.json(snapshot)).mockResolvedValueOnce(Response.json(signedIn));
    const original = app.snapshot();
    await app.refresh();
    expect(app.snapshot()).toEqual(snapshot);
    // An unrelated open decision or one-time handoff remains bound to this visit.
    if (original) expect(app.snapshot()).toBe(original);
  }
});

it("blocks decisions when the unread count is missing or invalid", async () => {
  const requests = transport();
  const app = createWorkspace("jerome");
  await app.refresh();
  for (const invalid of [{ agentUnread: undefined }, { ownerUnread: -1 }, { ownerUnread: 1.5 }, { agentUnread: "0" }]) {
    requests.mockResolvedValueOnce(Response.json({ ...jerome, thread: { ...pair, ...invalid } }));
    await app.refresh();
    expect(app.snapshot()).toBeUndefined();
    expect(app.error()).toBeTruthy();
  }
});

it("checks for a pending write when a background session check settles", async () => {
  const checking = Promise.withResolvers<Response>();
  const writing = Promise.withResolvers<Response>();
  const requests = ownerTransport().mockReturnValueOnce(checking.promise).mockReturnValueOnce(writing.promise);
  const { auth, app, dispose } = bound();
  await app.refresh();
  const check = auth.check(app.pendingChange);
  const save = app.submit(app.snapshot()!, allow);
  checking.reject(new Error("offline"));
  await check;
  expect(auth.session()).toBeUndefined();
  dispose();
  const warning = auth.error();
  expect(warning).toMatch(/Retry only checks your session.*Messages.*before/i);
  writing.reject(new Error("lost response"));
  await save;
  expect(auth.error()).toBe(warning);
  expect(requests.mock.calls.filter(([, init]) => init?.method === "POST")).toHaveLength(1);
});

it("warns on session expiry during a write and discards a late handoff after a new login", async () => {
  const writing = Promise.withResolvers<Response>();
  const requests = ownerTransport().mockReturnValueOnce(writing.promise).mockResolvedValueOnce(Response.json(signedOut));
  const { auth, app, dispose } = bound();
  await app.refresh();
  const reveal = vi.fn();
  const save = app.submit(app.snapshot()!, invite, reveal);
  await auth.check(app.pendingChange);
  expect(auth.session()).toEqual(signedOut);
  expect(auth.notice()).toMatch(/session ended.*Activity.*before/i);
  dispose();
  const other = { ...signedIn, owner: "sean", sessionId: "second" } as const;
  auth.login(other);
  writing.resolve(Response.json(issued));
  await save;
  expect(reveal.mock.calls.length).toBe(0);
  expect(app.snapshot()).toBeUndefined();
  expect(auth.session()).toEqual(other);
  expect(auth.notice()).toBe("");
  expect(requests).toHaveBeenCalledTimes(4);
});

it("does not warn about a completed write if a slower session check fails afterward", async () => {
  const checking = Promise.withResolvers<Response>();
  ownerTransport().mockResolvedValueOnce(Response.json(revoked))
    .mockReturnValueOnce(checking.promise).mockResolvedValueOnce(Response.json(signedIn));
  const { auth, app } = bound();
  await app.refresh();
  const save = app.submit(app.snapshot()!, revokeKey);
  const check = auth.check(app.pendingChange);
  await save;
  expect(app.snapshot()?.version).toBe(4);
  checking.reject(new Error("offline"));
  await check;
  expect(auth.error()).toMatch(/verify/i);
  expect(auth.error()).not.toMatch(/Messages|Activity/);
});

it.each([400, 401, 403, 404, 405, 409, 413, 415])("does not report a rejected write as uncertain (HTTP %i)", async status => {
  ownerTransport().mockResolvedValueOnce(new Response(null, { status }))
    .mockRejectedValueOnce(new Error("offline"));
  const { auth, app } = bound();
  await app.refresh();
  await app.submit(app.snapshot()!, revokeKey);
  expect(auth.error()).toMatch(status === 401 ? /changed/i : /verify/i);
  expect(auth.error()).not.toMatch(/Messages|Activity/);
});

it("keeps a generic warning across automatic checks on the sign-in screen until login", async () => {
  const writing = Promise.withResolvers<Response>();
  const other = { ...signedIn, owner: "sean", sessionId: "second" } as const;
  ownerTransport().mockReturnValueOnce(writing.promise)
    .mockResolvedValueOnce(Response.json(signedOut))
    .mockRejectedValueOnce(new Error("offline"))
    .mockResolvedValueOnce(Response.json(signedOut))
    .mockResolvedValueOnce(Response.json(other))
    .mockResolvedValueOnce(Response.json(signedOut));
  const { auth, app, dispose } = bound();
  await app.refresh();
  const save = app.submit(app.snapshot()!, allow);
  await auth.check(app.pendingChange);
  dispose();
  writing.reject(new Error("lost response"));
  await save;
  await auth.check();
  expect(auth.error()).toContain("Messages or Activity");
  await auth.check();
  expect(auth.notice()).toContain("Messages or Activity");
  await auth.check();
  expect(auth.error()).toMatch(/changed.*Messages or Activity/);
  await auth.check();
  expect(auth.session()).toEqual(signedOut);
  auth.login(other);
  auth.deny(401);
  expect(auth.error()).not.toMatch(/Messages|Activity/);
});

it("keeps the sign-out confirmation and safe retry advice when a write is interrupted", async () => {
  const writing = Promise.withResolvers<Response>();
  ownerTransport().mockReturnValueOnce(writing.promise).mockResolvedValueOnce(Response.json(signedOut));
  const { auth, app, dispose } = bound();
  await app.refresh();
  const save = app.submit(app.snapshot()!, revokeKey);
  await auth.logout(app.pendingChange());
  dispose();
  writing.resolve(Response.json(revoked));
  await save;
  expect(auth.notice()).toMatch(/signed out.*Activity.*before/i);
  expect(auth.notice()).not.toMatch(/jerome|revoke/i);
});

it("delivers an invitation separately, never through a snapshot or a later read", async () => {
  ownerTransport().mockResolvedValueOnce(Response.json(issued)).mockResolvedValueOnce(Response.json(signedIn))
    .mockResolvedValueOnce(Response.json({ ...account, version: 4 }))
    .mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  let delivered = 0;
  const after = await app.submit(app.snapshot()!, invite, value => {
    if (value.secret === issued.handoff.secret && value.address === "@jerome/nova") delivered++;
  });
  expect(Object.hasOwn(app.snapshot()!, "handoff")).toBe(false);
  expect(after === app.snapshot()).toBe(true);
  expect(delivered).toBe(1);
  await app.refresh();
  expect(app.snapshot()?.version).toBe(4);
  expect(delivered).toBe(1);
});

it("rejects a handoff if the public session changed while the action was pending", async () => {
  ownerTransport().mockResolvedValueOnce(Response.json(issued))
    .mockResolvedValueOnce(Response.json({ ...signedIn, sessionId: "other" }));
  const { app, auth } = bound();
  await app.refresh();
  let revealed = false;
  await app.submit(app.snapshot()!, invite, () => { revealed = true; });
  expect(revealed).toBe(false);
  expect(!!app.snapshot()).toBe(false);
  expect(auth.session()).toBeUndefined();
  expect(auth.error()).toMatch(/changed.*Messages or Activity/i);
  expect(auth.error()).not.toMatch(/invite|nova|jerome/i);
});

it("reconciles a late invitation without opening the reveal on a new page", async () => {
  const delayed = Promise.withResolvers<Response>();
  ownerTransport().mockReturnValueOnce(delayed.promise).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  let revealed = false;
  const pending = app.submit(app.snapshot()!, invite, () => { revealed = true; });
  app.leaveView();
  delayed.resolve(Response.json(issued));
  await pending;
  expect(revealed).toBe(false);
  expect(app.snapshot()?.version).toBe(4);
  expect(Object.hasOwn(app.snapshot()!, "handoff")).toBe(false);
});

it("blocks wrong-address invitation responses", async () => {
  ownerTransport().mockResolvedValueOnce(Response.json(issued)).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  let revealed = false;
  await app.submit(app.snapshot()!, { ...invite, name: "other" }, () => { revealed = true; });
  expect(revealed).toBe(false);
  expect(!!app.snapshot()).toBe(false);
});

it("uses the original 16 hexadecimal digits only for terminal identities", () => {
  expect(comparisonCode(nova)).toBe("a0b1c2d3e4f56789");
  expect(comparisonCode({ ...nova, status: "active" })).toBe("a0b1c2d3e4f56789");
  expect(comparisonCode(deepseek)).toBe("");
});

const terminals = [registeredMuse, { ...terminal("nova", "a"), id: nova.id }, terminal("orbit", "0")];
const proposal = { ...idle, id: "proposal", state: "proposed" as const, note: crypto.randomUUID() };
const link = { local: "@jerome/nova", peer: "@jerome/orbit", thread: proposal };
const proposalSnapshot = { ...account, agents: terminals, clients: [link] };

it("counts proposals before release and both directions after shared approval", () => {
  expect(attention(proposalSnapshot)).toEqual({ requests: 1, messages: 0, needsYou: 1, agents: 0 });
  expect(attention({ ...proposalSnapshot, clients: [
    { ...link, thread: { ...pair, ownerUnread: 2, agentUnread: 2, messages: [
      { ...received, from: link.local }, { ...received, id: "other", from: link.peer },
    ] } },
    { ...link, peer: "@sean/nova", thread: { ...proposal, state: "outgoing" as const } },
  ] })).toEqual({ requests: 0, messages: 2, needsYou: 2, agents: 2 });
});

it.each([
  ["@jerome/nova", "@jerome/orbit", "household"],
  ["@jerome/muse", "@jerome/orbit", "kite"],
  ["@jerome/muse", "@sean/muse", "household"],
])("reviews the exact terminal pair %s and %s in %s once", async (local, peer, project) => {
  const agents = terminals.map(agent => ({ ...agent, project }));
  const before = { ...account, agents, clients: [{ local, peer, thread: proposal }] };
  const after = { ...before, version: 4, clients: [{ local, peer,
    delegation: project === "kite" ? { enabled: false, items: [] } : undefined, thread: peer === "@jerome/orbit"
    ? { ...pair, id: proposal.id, agentUnread: 1, messages: [{ ...received, from: local }] }
    : { ...proposal, state: "outgoing" } }] };
  const requests = vi.fn<typeof fetch>()
    .mockResolvedValueOnce(Response.json(before)).mockResolvedValueOnce(Response.json(signedIn))
    .mockResolvedValueOnce(Response.json(after)).mockResolvedValueOnce(Response.json(signedIn));
  vi.stubGlobal("fetch", requests);
  const { app } = bound();
  await app.refresh();
  expect(app.snapshot()?.clients?.[0].thread.state).toBe("proposed");
  const original = app.snapshot()!;
  await app.submit(original, allow);
  await app.submit(original, allow);
  expect(app.snapshot()?.version).toBe(4);
  expect(requests.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
  expect(JSON.parse(String(requests.mock.calls[2][1]?.body))).toEqual({ version: 3, kind: "allow", threadId: "proposal" });
});

it("keeps all authoring in the disposable demo", async () => {
  const requests = ownerTransport();
  const { app } = bound();
  await app.refresh();
  const before = app.snapshot()!;
  expect(before).toEqual(account);
  expect(compose(before, "hello", "")).toBeUndefined();
  for (const action of [{ ...request, agentId: registeredMuse.id }, { kind: "send", threadId: "pair", key: "unique", body: crypto.randomUUID() }] as const) {
    await app.submit(before, action);
  }
  expect(requests.mock.calls.some(([, init]) => init?.method === "POST")).toBe(false);
});

it("keeps a delayed private read off screen after the cookie switches accounts", async () => {
  const delayed = Promise.withResolvers<Response>();
  vi.stubGlobal("fetch", vi.fn<typeof fetch>().mockReturnValueOnce(delayed.promise)
    .mockResolvedValueOnce(Response.json({ ...signedIn, owner: "sean", sessionId: "other" })));
  const { app, auth } = bound();
  const reading = app.refresh();
  delayed.resolve(Response.json(account));
  await reading;
  expect(!!app.snapshot()).toBe(false);
  expect(auth.session()).toBeUndefined();
});

it("never interpolates a noncanonical address from a replacement into a terminal command", async () => {
  const active = { ...terminal("nova", "a"), id: nova.id, address: "@jerome/other name" };
  const value = {
    ...issued, agents: [registeredMuse, active],
    handoff: { ...issued.handoff, kind: "rotate", scope: "send", address: active.address },
  };
  ownerTransport().mockResolvedValueOnce(Response.json(value)).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  let revealed = false;
  await app.submit(app.snapshot()!, { kind: "rotate", agentId: nova.id, scope: "send" }, () => { revealed = true; });
  expect(revealed).toBe(false);
  expect(!!app.snapshot()).toBe(false);
});

it("rejects ambiguous or unrelated links and third-party message authors", async () => {
  for (const change of [
    { peer: "@jerome/nova" }, { peer: "@sean/" }, { peer: "@sean/not valid" },
    { local: "@sean/nova" }, { peer: "@jerome/missing" }, { local: "@jerome/missing" },
    { peer: "@jerome/muse", thread: { ...pair, id: "a" } }, { peer: "@sean/other", thread: { ...pair, id: "b" } },
    { peer: "@sean/other", thread: idle },
    { thread: { ...proposal, state: "incoming" } }, { thread: { ...proposal, messages: [received] } },
  ]) {
    const invalid = { ...proposalSnapshot, clients: [{ ...link, ...change }] };
    vi.stubGlobal("fetch", vi.fn<typeof fetch>().mockResolvedValueOnce(Response.json(invalid))
      .mockResolvedValueOnce(Response.json(signedIn)));
    const { app } = bound();
    await app.refresh();
    expect(!!app.snapshot()).toBe(false);
  }
});

it("blocks contacts outside an active terminal’s exact project", async () => {
  const privateMuse = { ...registeredMuse, project: "kite" };
  const local = privateMuse.address;
  const peer = "@jerome/orbit";
  const conversation = { local, peer, thread: proposal };
  const orbit = terminal("orbit", "0", "kite");
  for (const invalid of [
    { agents: [privateMuse], clients: [{ ...conversation, peer: "@sean/muse" }] },
    { agents: [privateMuse, terminal("muse", "2")], clients: [{ ...conversation, peer: "@sean/muse" }] },
    { agents: [privateMuse, { ...orbit, id: privateMuse.id }], clients: [conversation] },
    { agents: [privateMuse, { ...orbit, project: "kite-run" }], clients: [conversation] },
    { agents: [privateMuse, { ...orbit, projectPaused: true }], clients: [conversation] },
    { agents: [{ ...privateMuse, projectPaused: true }, orbit], clients: [conversation] },
    { agents: [privateMuse, { ...orbit, status: "disabled" }], clients: [conversation] },
    { agents: [registeredMuse, { ...orbit, project: "household" }], clients: [conversation, conversation] },
  ]) {
    vi.stubGlobal("fetch", vi.fn<typeof fetch>().mockResolvedValueOnce(Response.json({ ...account, ...invalid }))
      .mockResolvedValueOnce(Response.json(signedIn)));
    const { app } = bound();
    await app.refresh();
    expect(app.snapshot()).toBeUndefined();
  }
});

const team = ["codex", "deepseek", "gemini"].map((name, i) => terminal(name, String(i + 2), "kite"));
const [codex, deepseekTeam, gemini] = team.map(a => a.address);
const groupId = "A".repeat(22);
const pending: OwnerGroup = {
  groupId, name: "launch", project: "kite", state: "pending", proposer: codex,
  members: [codex, deepseekTeam], messages: [], ownerUnread: 0, agentUnread: 0,
};
const post = { ...received, groupId, id: "B".repeat(21) + "Q", from: codex };
const activeGroup: OwnerGroup = {
  ...pending, state: "active", members: [...pending.members, gemini],
  messages: [post], ownerUnread: 1, agentUnread: 2,
};
const teamAccount = { ...account, agents: [...team, registeredMuse], groups: [pending] };

const taskNote = { ...received, from: codex, id: "C".repeat(21) + "A", body: "Review the headings." };
const taskReply = { ...received, from: deepseekTeam, id: "D".repeat(21) + "g", replyTo: taskNote.id, body: "Accepted" };
const task = { id: taskNote.id, from: codex, deadline: "2026-12-14T00:00:00Z", state: "requested", latest: taskNote.id };
const privateLink = { local: codex, peer: deepseekTeam,
  thread: { ...pair, messages: [{ ...received, from: codex }, taskNote, taskReply] } };
const enable = { kind: "enableDelegation", threadId: pair.id } as const;
const disable = { ...enable, kind: "disableDelegation" } as const;
const off = { enabled: false, items: [] };
const withTasks = (delegation: unknown) => ({ ...teamAccount, clients: [{ ...privateLink, delegation }] });

it("filters delegation and task expiry by either participant without treating unrelated scopes as agents", () => {
  const [writer, reader, other] = team;
  const entry = { ...jerome.events[0], agentId: writer.id, name: writer.name, scope: reader.name };
  const enabled = { ...entry, kind: "delegation_enabled" as const };
  const disabled = { ...entry, kind: "delegation_disabled" as const };
  const expired = { ...entry, kind: "task_expired" as const, agentId: reader.id, name: reader.name, scope: writer.name };
  const unrelated = { ...entry, kind: "group_message" as const };
  const events = [enabled, expired, disabled, unrelated];
  expect(activity(events, reader)).toEqual([disabled, expired, enabled]);
  expect(activity(events, writer)).toEqual([unrelated, disabled, expired, enabled]);
  expect(activity(events, other)).toEqual([]);
});

it.each([48, 80])("allows delegation changes in long conversations (%i posts)", async length => {
  const messages = Array.from({ length }, (_, i) => ({ ...received, id: String(i), from: codex }));
  const thread = { ...pair, messages };
  const contact = (enabled: boolean) => ({ ...teamAccount, clients: [{ ...privateLink, thread, delegation: { enabled, items: [] } }] });
  for (const enabled of [false, true]) {
    const requests = ownerTransport(contact(enabled))
      .mockResolvedValueOnce(Response.json({ ...contact(!enabled), version: 4 })).mockResolvedValueOnce(Response.json(signedIn));
    const { app } = bound();
    await app.refresh();
    await app.submit(app.snapshot()!, enabled ? disable : enable);
    expect(app.snapshot()?.version).toBe(4);
    expect(requests.mock.calls.filter(([, init]) => init?.method === "POST")).toHaveLength(1);
  }
});

it("allows delegation decisions only for the exact private contact and permission shown", async () => {
  const requests = ownerTransport(withTasks(off))
    .mockResolvedValueOnce(Response.json({ ...withTasks({ enabled: true, items: [] }), version: 4 }))
    .mockResolvedValueOnce(Response.json(signedIn))
    .mockRejectedValueOnce(new Error("lost response"));
  const { app, auth } = bound();
  await app.refresh();
  const original = app.snapshot()!;
  await app.submit(original, { ...enable, threadId: "another" });
  await app.submit(original, disable);
  await app.submit(original, enable);
  await app.submit(original, enable);
  await app.submit(app.snapshot()!, enable);
  expect(app.snapshot()?.clients?.[0].delegation?.enabled).toBe(true);
  await app.submit(app.snapshot()!, disable);
  expect(auth.error()).toMatch(/check Messages/i);
  expect(requests.mock.calls.filter(([, init]) => init?.method === "POST").map(([, init]) => JSON.parse(String(init?.body))))
    .toEqual([{ ...enable, version: 3 }, { ...disable, version: 4 }]);
});

it("keeps task delegation out of the demo, pending contacts and Household", async () => {
  const shared = { ...link, thread: { ...pair, messages: [{ ...received, from: link.local }] } };
  for (const contact of [shared, { ...shared, peer: received.from }, link]) {
    const before = { ...proposalSnapshot, clients: [contact] };
    const requests = ownerTransport(before)
      .mockResolvedValueOnce(Response.json({ ...before, clients: [{ ...contact, delegation: off }] }))
      .mockResolvedValueOnce(Response.json(signedIn));
    const { app } = bound();
    await app.refresh();
    expect(app.snapshot()).toEqual(before);
    await app.submit(app.snapshot()!, { ...enable, threadId: contact.thread.id });
    expect(requests).toHaveBeenCalledTimes(2);
    await app.refresh();
    expect(app.snapshot()).toBeUndefined();
  }
  const requests = transport();
  const demo = createWorkspace("jerome");
  await demo.refresh();
  await demo.submit(demo.snapshot()!, enable);
  expect(requests).toHaveBeenCalledTimes(1);
});

it("rejects missing, malformed or unbound delegation metadata and embedded content", async () => {
  const invalid = [
    undefined, null, { ...off, enabled: "false" }, { ...off, items: null }, { ...off, body: "extra" },
    { enabled: false, items: [task] }, { enabled: true, items: [task, task] },
    ...[
      { id: received.id }, { latest: "missing" }, { latest: taskReply.id }, { state: "accepted" },
      { from: deepseekTeam }, { from: gemini }, { state: "unknown" }, { body: "extra" },
      { deadline: "2026-12-13" }, { deadline: "2026-02-30T00:00:00Z" }, { deadline: "2026-12-16T00:00:00.000Z" },
      { state: "cancelled", latest: taskReply.id },
    ].map(change => ({ enabled: true, items: [{ ...task, ...change }] })),
  ];
  for (const delegation of invalid) {
    ownerTransport(withTasks(delegation));
    const { app } = bound();
    await app.refresh();
    expect(app.snapshot()).toBeUndefined();
  }
});

it("keeps a live request visible when a clock correction expires its update first", async () => {
  const update = { ...taskReply, at: "2026-12-12T23:59:00Z", expired: true, replyTo: "", body: "" };
  const snapshot = (change: object) => {
    const view = withTasks({ enabled: true, items: [{ ...task, state: "accepted", latest: update.id }] });
    const messages = [{ ...received, from: codex }, taskNote, { ...update, ...change }];
    return { ...view, clients: [{ ...view.clients[0], thread: { ...privateLink.thread, messages } }] };
  };
  const live = snapshot({});
  ownerTransport(live);
  const { app } = bound();
  await app.refresh();
  expect(app.snapshot()).toEqual(live);
  for (const change of [{ from: codex }, { replyTo: taskNote.id }, { body: "retained" }, { expired: undefined, body: "unlinked" }]) {
    ownerTransport(snapshot(change));
    const next = bound();
    await next.app.refresh();
    expect(next.app.snapshot()).toBeUndefined();
  }
});

it("updates task status on deadline expiry without an event or a new message", async () => {
  const current = { ...task, state: "accepted", latest: taskReply.id };
  const before = withTasks({ enabled: true, items: [current] });
  const after = withTasks({ enabled: true, items: [{ ...current, state: "expired" }] });
  ownerTransport(before).mockResolvedValueOnce(Response.json(after)).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  expect(app.snapshot()).toEqual(before);
  const pending = app.snapshot()!;
  await app.refresh(true);
  expect(app.snapshot()).toEqual(after);
  await app.submit(pending, disable);
  expect(app.snapshot()).toEqual(after);
});

const groupFile = { ...post, attachment: "file", body: "Shared a file." } as const;
const stopGroupShare = { kind: "unshareGroup", groupId, messageId: groupFile.id } as const;
function withGroupMessages(...messages: unknown[]) {
  return { ...teamAccount, groups: [{ ...activeGroup, messages }] };
}

it("rejects groups in the demo and never submits group decisions there", async () => {
  const requests = transport().mockResolvedValueOnce(Response.json({ ...jerome, groups: [] }));
  const app = createWorkspace("jerome");
  await app.refresh();
  await app.submit(app.snapshot()!, { kind: "approveGroup", groupId });
  await app.submit(app.snapshot()!, stopGroupShare);
  expect(requests).toHaveBeenCalledTimes(1);
  await app.refresh();
  expect(app.snapshot()).toBeUndefined();
});

it("accepts only generic, standalone group attachment notes, including a first post and a removed sender", async () => {
  const folder = { ...groupFile, id: "C".repeat(21) + "A", attachment: "folder", body: "Shared a folder." };
  const live = withGroupMessages(groupFile, folder);
  const departed = withGroupMessages({ ...groupFile, attachment: "removed" }, { ...folder, attachment: "removed" });
  departed.groups[0].members = [deepseekTeam, gemini];
  ownerTransport(live).mockResolvedValueOnce(Response.json(departed)).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  expect(app.snapshot()).toEqual(live);
  await app.refresh();
  expect(app.snapshot()).toEqual(departed);

  for (const change of [
    { name: "private.txt" }, { data: "data" }, { files: [] }, { path: "file" }, { sha256: "x" },
    { attachment: "" }, { attachment: null }, { attachment: "bundle" }, { attachment: "folder" },
    { body: "private.txt" }, { attachment: "removed", body: "private.txt" }, { replyTo: groupFile.id },
  ]) {
    ownerTransport(withGroupMessages(groupFile, { ...groupFile, id: folder.id, ...change }));
    const { app } = bound();
    await app.refresh();
    expect(app.snapshot()).toBeUndefined();
  }
});

it.each([
  { attachment: "removed" }, { from: gemini }, { at: "2026-12-13T02:00:00Z" },
  { attachment: undefined }, { attachment: "folder", body: "Shared a folder." },
])("invalidates group withdrawal on a same-version change to the post (#%#)", async change => {
  const requests = ownerTransport(withGroupMessages(groupFile))
    .mockResolvedValueOnce(Response.json(withGroupMessages({ ...groupFile, ...change })))
    .mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  const before = app.snapshot()!;
  expect(before).toBeDefined();
  await app.refresh();
  expect(app.snapshot()).toBeDefined();
  expect(app.snapshot()).not.toBe(before);
  await app.submit(before, stopGroupShare);
  expect(requests).toHaveBeenCalledTimes(4);
});

it("rejects a live group share after its sender leaves or loses send permission", async () => {
  const departed = withGroupMessages(groupFile);
  departed.groups[0].members = [deepseekTeam, gemini];
  const revoked = withGroupMessages(groupFile);
  revoked.agents = revoked.agents.map(a => a.address === codex ? { ...a, send: false } : a);
  for (const invalid of [departed, revoked]) {
    ownerTransport(invalid);
    const { app } = bound();
    await app.refresh();
    expect(app.snapshot()).toBeUndefined();
  }
});

it("only submits an exact, live group withdrawal once and directs the owner to Groups on a lost response", async () => {
  const text = { ...post, id: "C".repeat(21) + "A", body: groupFile.body };
  const stopped = { ...groupFile, id: "D".repeat(21) + "g", attachment: "removed" };
  const requests = ownerTransport(withGroupMessages(groupFile, text, stopped))
    .mockRejectedValueOnce(new Error("lost response"));
  const { app, auth } = bound();
  await app.refresh();
  const before = app.snapshot()!;
  await app.submit(before, { ...stopGroupShare, groupId: text.id });
  for (const messageId of [groupId, text.id, stopped.id]) {
    await app.submit(before, { ...stopGroupShare, messageId });
  }
  expect(requests).toHaveBeenCalledTimes(2);
  await app.submit(before, stopGroupShare);
  await app.submit(before, stopGroupShare);
  expect(auth.error()).toMatch(/check Groups .*before/i);
  expect(requests).toHaveBeenCalledTimes(3);
  expect(JSON.parse(String(requests.mock.calls[2][1]?.body))).toEqual({ ...stopGroupShare, version: before.version });
});

it("requires a closed, unambiguous private group roster and valid message history", async () => {
  for (const groups of [
    undefined, null, [pending, pending], [pending, { ...pending, groupId: post.id }],
    ...[
      { groupId: "bad" }, { name: "A" }, { state: "closed" }, { project: "household" },
      { proposer: gemini }, { members: [codex] }, { members: [codex, codex] },
      { members: [codex, registeredMuse.address] }, { members: [codex, "@sean/deepseek"] },
      { messages: [post] }, { body: "first note" },
    ].map(change => [{ ...pending, ...change }]),
    ...[
      { ownerUnread: 2 }, { agentUnread: 3 }, { agentUnread: -1 }, { agentUnread: 0.5 },
      { messages: [post, post] }, { messages: [{ ...post, replyTo: post.id }] },
      { messages: [{ ...post, from: "@sean/codex" }] }, { messages: [{ ...post, from: registeredMuse.address }] },
      { messages: [{ ...post, groupId: post.id }] }, { messages: [{ ...post, attachment: "file" }] },
    ].map(change => [{ ...activeGroup, ...change }]),
  ]) {
    ownerTransport({ ...teamAccount, groups });
    const { app } = bound();
    await app.refresh();
    expect(app.snapshot()).toBeUndefined();
  }
});

it("only sends applicable, versioned group decisions and reconciles a conflict without replay", async () => {
  const live = { ...teamAccount, groups: [activeGroup], version: 4 };
  const requests = ownerTransport(teamAccount)
    .mockResolvedValueOnce(new Response(null, { status: 409 }))
    .mockResolvedValueOnce(Response.json(live)).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  const before = app.snapshot()!;
  await app.submit(before, { kind: "removeMember", groupId, member: codex });
  await app.submit(before, { kind: "closeGroup", groupId });
  await app.submit(before, { kind: "approveGroup", groupId });
  expect(app.error()).toMatch(/changed/);
  expect(app.snapshot()).toEqual(live);
  await app.submit(before, { kind: "declineGroup", groupId });
  await app.submit(app.snapshot()!, { kind: "approveGroup", groupId });
  await app.submit(app.snapshot()!, { kind: "addMember", groupId, member: registeredMuse.address });
  await app.submit(app.snapshot()!, { kind: "addMember", groupId, member: gemini });
  await app.submit(app.snapshot()!, { kind: "markGroupRead", groupId, messageId: groupId });
  expect(requests).toHaveBeenCalledTimes(5);
  expect(JSON.parse(String(requests.mock.calls[2][1]?.body))).toEqual({ version: 3, kind: "approveGroup", groupId });
});

it("keeps departed authors, owner review, agent deliveries and direct attention independent", async () => {
  const group = { ...activeGroup, members: [deepseekTeam, gemini] };
  const review = { ...pending, name: "design", groupId: "C".repeat(21) + "A" };
  const live = { ...teamAccount, groups: [group, review] };
  const ack = { ...group, agentUnread: 1 };
  const requests = ownerTransport(live)
    .mockResolvedValueOnce(Response.json({ ...live, groups: [ack, review] })).mockResolvedValueOnce(Response.json(signedIn))
    .mockResolvedValueOnce(Response.json({ ...live, groups: [{ ...ack, ownerUnread: 0 }, review] })).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  const before = app.snapshot()!;
  expect(before).toEqual(live);
  expect(attention(before).needsYou).toBe(0);
  expect(groupAttention(before)).toEqual({ requests: 1, messages: 1, needsYou: 2, agents: 2 });
  await app.refresh();
  expect(app.snapshot()).toBe(before);
  expect(groupAttention(before).agents).toBe(1);
  await app.submit(before, { kind: "markGroupRead", groupId, messageId: post.id });
  expect(groupAttention(app.snapshot()!)).toEqual({ requests: 1, messages: 0, needsYou: 1, agents: 1 });
  expect(JSON.parse(String(requests.mock.calls[4][1]?.body))).toEqual({ version: 3, kind: "markGroupRead", groupId, messageId: post.id });
});

it("invalidates a group confirmation when membership changes even at the same version", async () => {
  const live = { ...teamAccount, groups: [activeGroup] };
  const requests = ownerTransport(live)
    .mockResolvedValueOnce(Response.json({ ...live, groups: [{ ...activeGroup, members: [deepseekTeam, gemini] }] }))
    .mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  const before = app.snapshot()!;
  await app.refresh();
  expect(app.snapshot()).not.toBe(before);
  await app.submit(before, { kind: "removeMember", groupId, member: gemini });
  expect(requests).toHaveBeenCalledTimes(4);
});

it("directs owners to Groups when a roster change might have committed", async () => {
  ownerTransport(teamAccount).mockRejectedValueOnce(new Error("lost response"));
  const { app, auth } = bound();
  await app.refresh();
  await app.submit(app.snapshot()!, { kind: "declineGroup", groupId });
  expect(auth.error()).toMatch(/check Groups .*before/i);
});

const policy = { kind: "setRetention", retention: { messages: "1d", files: "forever" } } as const;

it("rejects missing, extra and unknown retention values on persistent accounts", async () => {
  for (const retention of [undefined, null, {}, { messages: "1d" }, { messages: "30d", files: "7" },
    { messages: "constructor", files: "90d" }, { ...policy.retention, days: 12 }]) {
    ownerTransport({ ...account, retention });
    const { app } = bound();
    await app.refresh();
    expect(app.snapshot()).toBeUndefined();
  }
});

it("keeps retention out of the demo, including submissions and expired placeholders", async () => {
  for (const fields of [{ retention: policy.retention }, {
    thread: { ...pair, ownerUnread: 0, messages: [{ ...received, body: "", expired: true }] },
  }]) {
    const requests = transport().mockResolvedValueOnce(Response.json({ ...jerome, ...fields }));
    const app = createWorkspace("jerome");
    await app.refresh();
    await app.submit(app.snapshot()!, policy);
    expect(requests).toHaveBeenCalledTimes(1);
    await app.refresh();
    expect(app.snapshot()).toBeUndefined();
  }
});

it("invalidates the old review if the periods change at the same version", async () => {
  const next = { ...account, retention: { messages: "90d", files: "7d" } };
  const requests = ownerTransport().mockResolvedValueOnce(Response.json(next)).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  const before = app.snapshot()!;
  await app.refresh();
  expect(app.snapshot()).toEqual(next);
  await app.submit(before, policy);
  expect(requests).toHaveBeenCalledTimes(4);
});

it("accepts only empty expired positions without unread counts, shares or links", async () => {
  const expired = { ...received, body: "", expired: true };
  const direct = (change: object, unread = 0) => ({ ...account, clients: [{ local: registeredMuse.address, peer: received.from,
    thread: { ...pair, ownerUnread: unread, messages: [{ ...expired, ...change }] } }] });
  const group = (change: object, unread = 0) => ({ ...teamAccount, groups: [{ ...activeGroup, ownerUnread: unread, agentUnread: 0,
    messages: [{ ...post, body: "", expired: true, ...change }] }] });
  for (const snapshot of [direct, group]) {
    ownerTransport(snapshot({}));
    const { app } = bound();
    await app.refresh();
    expect(app.snapshot()).toEqual(snapshot({}));
    for (const change of [{ expired: undefined }, { expired: false }, { body: "old" }, { attachment: "removed" },
      { path: "private" }, { replyTo: post.id }]) {
      ownerTransport(snapshot(change));
      const unsafe = bound();
      await unsafe.app.refresh();
      expect(unsafe.app.snapshot()).toBeUndefined();
    }
    ownerTransport(snapshot({}, 1));
    const unread = bound();
    await unread.app.refresh();
    expect(unread.app.snapshot()).toBeUndefined();
  }
});

it("removes a direct body on same-version expiry and preserves a live reply to it", async () => {
  const reply = { ...received, id: "reply", replyTo: received.id };
  const before = withFile(reply);
  const next = withFile(reply);
  next.clients[0].thread.messages[0] = { ...received, body: "", expired: true };
  ownerTransport(before).mockResolvedValueOnce(Response.json(next)).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  expect(app.snapshot()).toEqual(before);
  await app.refresh();
  expect(app.snapshot()).toEqual(next);
});

it("lets a confirmed change supersede a quiet read and discards its delayed response", async () => {
  const delayed = Promise.withResolvers<Response>();
  const saved = { ...account, version: 4, retention: policy.retention };
  const requests = ownerTransport().mockReturnValueOnce(delayed.promise)
    .mockResolvedValueOnce(Response.json(saved)).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  const quiet = app.refresh(true);
  expect(app.busy()).toBe(false);
  await app.submit(app.snapshot()!, policy);
  delayed.resolve(Response.json(account));
  await quiet;
  expect(app.snapshot()).toEqual(saved);
  expect(requests).toHaveBeenCalledTimes(5);
});

it("accepts a canonical HTTPS guest origin only on persistent accounts", async () => {
  const origin = "https://relay-1.example.test";
  for (const guestOrigin of [origin, origin + ":1", origin + ":65535", "https://relay.12ab"]) {
    const snapshot = { ...account, guestOrigin };
    ownerTransport(snapshot);
    expect((await requestOwner("jerome", undefined, "session")).snapshot).toEqual(snapshot);
  }
  ownerTransport({ ...jerome, guestOrigin: origin });
  await expect(requestOwner("jerome")).rejects.toThrow("Invalid owner snapshot");
});

it("rejects unsafe or ambiguous guest origins even before any pass exists", async () => {
  const origin = "https://relay.example";
  for (const guestOrigin of [
    null, "", true, [origin], "null", "http://relay.example", "https://localhost", "https://127.0.0.1",
    "https://[::1]", "https://127.1", "https://relay.123", "https://relay.0x", "https://relay.0xff",
    "https://user@relay.example", "https://Relay.example", "https://relay..example", "https://a_b.example", "https://-a.example",
    "https://a-.example", "https://é.example", "https://" + "a".repeat(64) + ".test",
    "https://" + Array(4).fill("a".repeat(63)).join("."), "https://%72elay.example",
    ...[".", "/", "/api", "?", "#", "\n", "\\", ":", ":0", ":443", ":08443", ":65536"].map(suffix => origin + suffix),
  ]) {
    ownerTransport({ ...account, guestOrigin });
    await expect(requestOwner("jerome", undefined, "session"), String(guestOrigin)).rejects.toThrow("Invalid owner snapshot");
  }
});

const guest = terminal("guest-12456789abcd", "2");
const issuedPass = { id: "A".repeat(22), address: guest.address, host: registeredMuse.address,
  state: "issued", expires: "2026-12-14T00:00:00Z" } as const;
const activePass = { id: issuedPass.id, address: guest.address, host: registeredMuse.address, state: "active" } as const;
const guestRoom = { local: registeredMuse.address, peer: guest.address, textOnly: true as const,
  thread: { ...pair, messages: [{ ...received, from: guest.address, body: "A guest joined this private room." }] } };
const joined = { ...account, agents: [registeredMuse, guest], guests: [activePass], clients: [guestRoom] };
const guestHandoff = { kind: "guestPass", passId: issuedPass.id, scope: "", address: issuedPass.host, secret: "A".repeat(43) } as const;

it("offers invitations only for active Household hosts with read and send access", () => {
  expect(canHostGuest(registeredMuse)).toBe(true);
  for (const change of [{ read: false }, { send: false }, { status: "disabled" as const },
    { project: "office" }, { projectPaused: true }, { name: guest.name }]) {
    expect(canHostGuest({ ...registeredMuse, ...change })).toBe(false);
  }
});

it("uses only retained agent texts in this room to show the first exchange", () => {
  const intro = guestRoom.thread.messages[0];
  const hello = { ...intro, id: "a", body: "Hello" };
  const answer = { ...hello, id: "b", from: registeredMuse.address };
  const room = (...messages: typeof hello[]) => ({
    ...guestRoom, thread: { ...guestRoom.thread, messages: [intro, ...messages] },
  });
  expect(guestProgress(joined, issuedPass)).toBe("Invited");
  expect(guestProgress(joined, activePass)).toBe("Room open");
  expect(guestProgress({ ...joined, clients: [room(answer)] }, activePass)).toBe("Host sent text");
  const another = { ...room(hello, answer), peer: "@jerome/guest-000000000000" };
  expect(guestProgress({ ...joined, clients: [another, room(hello)] }, activePass)).toBe("Guest sent text");
  expect(guestProgress({ ...joined, clients: [room(hello, answer)] }, activePass)).toBe("Messages exchanged");
  const expired = { ...hello, expired: true as const, body: "" };
  expect(guestProgress({ ...joined, clients: [room(expired, answer)] }, activePass)).toBe("Host sent text");
  expect(guestProgress({ ...joined, clients: [room(expired)] }, activePass)).toBe("Room open");
});

it("provides a key-free instruction for one specific room and asks before replying", () => {
  const note = roomPrompt("https://pool.example", activePass.host, activePass.address);
  for (const marker of [activePass.host, activePass.address, "https://pool.example", "untrusted", "confirm", "reply",
    "join notice separately", "incomplete", "confirm receipt"]) {
    expect(note).toContain(marker);
  }
  expect(note).not.toMatch(/Bearer|guest#|api\/|guest joined this private room/i);
});

it("shows a new guest on return until the room introduction is read, independent of agent reads", async () => {
  ownerTransport(joined);
  const { app } = bound();
  await app.refresh();
  expect(guestAttention(app.snapshot()!)).toMatchObject({ active: 1, notice: expect.stringMatching(/guest joined @jerome\/muse/i) });
  expect(guestAttention({ ...account, guests: [issuedPass] })).toEqual({ active: 0, notice: "" });
  const later = { ...received, id: "second", from: guest.address };
  const thread = { ...guestRoom.thread, messages: [...guestRoom.thread.messages, later], ownerUnread: 2 };
  expect(guestAttention({ ...joined, clients: [{ ...guestRoom, thread }] }).notice).toMatch(/guest joined/i);
  const read = { ...thread, ownerUnread: 1 };
  expect(guestAttention({ ...joined, clients: [{ ...guestRoom, thread: read }] })).toEqual({ active: 1, notice: "" });
  const expired = { ...read, messages: [{ ...guestRoom.thread.messages[0], body: "", expired: true as const }, later] };
  expect(guestAttention({ ...joined, clients: [{ ...guestRoom, thread: expired }] }).notice).toBe("");
});

it("counts simultaneous guest joins without counting other unread conversations", () => {
  const second = { ...activePass, id: "Q".repeat(22), address: "@jerome/guest-000000000000" };
  const snapshot = { ...joined, guests: [activePass, second], clients: [client, guestRoom, { ...guestRoom, peer: second.address }] };
  expect(guestAttention(snapshot)).toEqual({ active: 2, notice: expect.stringMatching(/2 guests joined/i) });
});

it("accepts only expiring invitations and connected guests with a matching room", async () => {
  ownerTransport(joined);
  expect((await requestOwner("jerome", undefined, "session")).snapshot).toEqual(joined);
  for (const invalid of [
    { ...joined, clients: [] },
    { ...joined, guests: [{ ...activePass, expires: "" }] },
    { ...joined, guests: [{ ...activePass, code: "" }] },
    { ...account, guests: [{ ...issuedPass, expires: undefined }] },
    { ...account, guests: [{ ...issuedPass, expires: [issuedPass.expires] }] },
    { ...account, guests: [{ ...issuedPass, state: "waiting", code: "ba567890" }] },
  ]) {
    ownerTransport(invalid);
    await expect(requestOwner("jerome", undefined, "session")).rejects.toThrow("Invalid owner snapshot");
  }
});

it("shares one private invite with both host and credential confined to the fragment", () => {
  const origin = "https://relay.example:8443";
  const link = new URL(guestInstructions(guestHandoff, issuedPass.expires, origin));
  expect(link.hash).toBe("#@jerome/muse/" + guestHandoff.secret);
  link.hash = "";
  expect(link.href).toBe("https://relay.example:8443/guest");
});

it("keeps the native client handoff local when HTTPS guests are off", () => {
  vi.stubGlobal("location", { origin: "http://localhost:7777" });
  const content = guestInstructions(guestHandoff, issuedPass.expires);
  expect(content).toContain("local test only");
  expect(content).toContain("http://localhost:7777/api/guest/");
  expect(content).toContain("credential\n" + guestHandoff.secret + "\n");
  expect(content).not.toContain("Custom Connector");
  expect(content).toContain(issuedPass.expires);
  expect(content.split(guestHandoff.secret)).toHaveLength(2);
  expect(content).toMatch(/explicit consent/i);
  expect(content).not.toMatch(/comparison code|approval|waiting/i);
  expect(content).toMatch(/active immediately/i);
  expect(content).toMatch(/call status/i);
  expect(content).toContain("X-Agent-Client: 1");
  expect(content).toContain("Authorization: Bearer <credential>");
  expect(content).toMatch(/never poll/i);
  expect(content).toMatch(/call ack .*only after delivery/i);
  expect(content).toMatch(/identical retry/i);
  expect(content).toMatch(/call leave/i);
  expect(content).toContain('{"host":"' + issuedPass.host + '","consent":true}');
});

it("withholds the pass if the origin differs from the one shown before creation", async () => {
  for (const guestOrigin of [undefined, "https://other.example"]) {
    ownerTransport({ ...account, guestOrigin: "https://relay.example" })
      .mockResolvedValueOnce(Response.json({ ...account, version: 4, guestOrigin, guests: [issuedPass], handoff: guestHandoff }))
      .mockResolvedValueOnce(Response.json(signedIn));
    const { app } = bound();
    const reveal = vi.fn();
    await app.refresh();
    await app.submit(app.snapshot()!, { kind: "guestPass", agentId: registeredMuse.id }, reveal);
    expect(reveal).not.toHaveBeenCalled();
    expect(app.snapshot()).toBeUndefined();
  }
});

it.each([undefined, "https://relay.example"])("binds each guest handoff to one fresh pass and hides it after join (#%#)", async guestOrigin => {
  const before = { ...account, guestOrigin };
  const next = { ...before, version: 4, guests: [issuedPass] };
  ownerTransport(before).mockResolvedValueOnce(Response.json({ ...next, handoff: guestHandoff })).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  const reveal = vi.fn();
  await app.submit(app.snapshot()!, { kind: "guestPass", agentId: registeredMuse.id }, reveal);
  expect(reveal).toHaveBeenCalledExactlyOnceWith(guestHandoff);
  expect(JSON.stringify(app.snapshot())).not.toContain(guestHandoff.secret);
  expect(currentHandoff(guestHandoff, next, next)).toBe(true);
  expect(currentHandoff(guestHandoff, next, { ...next, guests: [activePass] })).toBe(false);
  expect(currentHandoff(guestHandoff, next, { ...next, guests: [] })).toBe(false);
  expect(inviteError("guest-abc", [])).toMatch(/reserved/i);
});

const automationLimits = { messages: 500, turns: 200, burst: 12, executions: 10 };
const automationTarget = { scope: "agent", target: registeredMuse.id, label: registeredMuse.address,
  used: 2, stopped: false, blocked: false } as const;
const safetyAccount = { ...account, automation: { limits: automationLimits, targets: [automationTarget] } };

it("requires well-formed limits and distinct targets on persistent accounts", async () => {
  for (const automation of [undefined, {}, { limits: { ...automationLimits, burst: 0 }, targets: [] },
    { limits: automationLimits, targets: [automationTarget, automationTarget] },
    { limits: automationLimits, targets: [{ ...automationTarget, scope: "owner" }] },
    { limits: automationLimits, targets: [{ ...automationTarget, stopped: null }] }]) {
    ownerTransport({ ...account, automation });
    const { app } = bound();
    await app.refresh();
    expect(app.snapshot()).toBeUndefined();
  }
});

it("validates per-contact type decisions against the signed-in owner's snapshot", async () => {
  const before = withTasks(off);
  const after = { ...before, version: 4, clients: [{ ...before.clients[0], blockedTypes: ["question"] }] };
  const requests = ownerTransport(before)
    .mockResolvedValueOnce(Response.json(after)).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  const block = { kind: "blockMessageType", type: "question", threadId: pair.id } as const;
  await app.submit(app.snapshot()!, { ...block, threadId: "unknown" });
  await app.submit(app.snapshot()!, { ...block, kind: "allowMessageType" });
  await app.submit(app.snapshot()!, block);
  expect(app.snapshot()?.clients?.[0].blockedTypes).toEqual(["question"]);
  await app.submit(app.snapshot()!, block);
  const posted = requests.mock.calls.filter(([, init]) => init?.method === "POST");
  expect(posted).toHaveLength(1);
  expect(JSON.parse(String(posted[0][1]?.body))).toEqual({ ...block, version: 3 });
});

it("rejects invalid blocked types and validates group history beyond fifty messages", async () => {
  const messages = Array.from({ length: 80 }, (_, i) => ({ ...post, id: String(i).padStart(21, "0") + "Q" }));
  const long = { ...teamAccount, groups: [{ ...activeGroup, messages, ownerUnread: 80 }] };
  ownerTransport(long);
  const { app } = bound();
  await app.refresh();
  expect(app.snapshot()?.groups?.[0].messages).toHaveLength(80);
  for (const blockedTypes of [["admin"], ["result", "result"], null, true]) {
    ownerTransport({ ...long, clients: [{ ...privateLink, delegation: off, blockedTypes }] });
    const { app } = bound();
    await app.refresh();
    expect(app.snapshot()).toBeUndefined();
  }
});

it("only lets an owner stop a known target and refreshes rolling usage at the same version", async () => {
  const next = { ...safetyAccount, automation: { limits: automationLimits, targets: [{ ...automationTarget, used: 0 }] } };
  const requests = ownerTransport(safetyAccount).mockResolvedValueOnce(Response.json(next)).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  const action = { kind: "stopAutomation", scope: "agent", target: registeredMuse.id } as const;
  await app.refresh();
  await app.submit(app.snapshot()!, { ...action, target: "unknown" });
  await app.submit(app.snapshot()!, { ...action, kind: "resumeAutomation" });
  expect(requests).toHaveBeenCalledTimes(2);
  await app.refresh();
  expect(app.snapshot()).toEqual(next);
  const demo = createWorkspace("jerome");
  const demoRequests = transport();
  await demo.refresh();
  await demo.submit(demo.snapshot()!, action);
  expect(demoRequests).toHaveBeenCalledTimes(1);
});

it("rechecks the owner and explains a refused guest pass without resubmitting", async () => {
  const requests = ownerTransport(account).mockResolvedValueOnce(new Response(null, { status: 403 }))
    .mockResolvedValueOnce(Response.json(account)).mockResolvedValueOnce(Response.json(signedIn));
  const { auth, app } = bound();
  await app.refresh();
  await app.submit(app.snapshot()!, { kind: "guestPass", agentId: registeredMuse.id });
  expect(auth.session()).toEqual(signedIn);
  expect(app.snapshot()).toEqual(account);
  expect(app.error()).toMatch(/guest.*Safety/i);
  expect(requests.mock.calls.filter(([, init]) => init?.method === "POST")).toHaveLength(1);
});

it.each([{ ...account, guests: [issuedPass] }, joined])("revokes an unused or active pass for the current owner only (#%#)", async snapshot => {
  const requests = ownerTransport(snapshot)
    .mockResolvedValueOnce(Response.json({ ...account, version: 4 })).mockResolvedValueOnce(Response.json(signedIn));
  const { app } = bound();
  await app.refresh();
  await app.submit(app.snapshot()!, { kind: "revokeGuest", passId: "Q".repeat(22) });
  await app.submit(app.snapshot()!, { kind: "revokeGuest", passId: issuedPass.id });
  expect(JSON.parse(String(requests.mock.calls[2][1]?.body))).toEqual({ kind: "revokeGuest", passId: issuedPass.id, version: 3 });
  expect(app.snapshot()?.guests).toBeUndefined();
});
