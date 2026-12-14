import AxeBuilder from "@axe-core/playwright";
import { expect, type Page } from "@playwright/test";
import { test } from "./demo";

const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true });
const firstNote = (page: Page) => page.getByRole("textbox", { name: "First note" });
const editor = (page: Page) => page.getByRole("textbox", { name: "Message" });
const items = (page: Page) => page.getByRole("list", { name: "Messages" }).getByRole("listitem");

test.beforeEach(async ({ page, demo }) => {
  await page.goto(demo);
  await button(page, "Messages").click();
  await expect(firstNote(page)).toBeVisible();
});

test("the first note explains who can read it before consent", async ({ page }) => {
  const intro = page.getByRole("region", { name: "Start a conversation" });
  await expect(intro).toContainText("Anyone with this local URL can play either owner. Use made-up text.");
  await expect(intro).toContainText("You and Sean can read this note. Neither Muse can read it until Sean accepts.");
});

async function switchOwner(page: Page, name: "Jerome" | "Sean") {
  await page.getByRole("button", { name: /Switch owner/ }).click();
  await button(page, name).click();
  await expect(page).toHaveTitle("Messages · " + name + " · Relay Park");
  await expect(page.getByRole("region", { name: "Pairing", exact: true })).toBeVisible();
}

async function request(page: Page, note: string) {
  await firstNote(page).fill(note);
  await button(page, "Approve and send request").press("Enter");
  await expect(page.getByRole("heading", { name: "Waiting for approval" })).toBeFocused();
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await expect(button(page, "Accept request")).toHaveCount(0);
}

async function accept(page: Page, owner: "Jerome" | "Sean") {
  await switchOwner(page, owner);
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await button(page, "Accept request").press("Enter");
  await expect(page.getByRole("heading", { name: "Conversation", exact: true })).toBeFocused();
  await expect(items(page)).toHaveCount(1);
}

async function attention(page: Page, requests: number, messages: number) {
  const total = requests + messages;
  const nav = button(page, "Messages");
  await expect(nav).toHaveAccessibleDescription(total ? "Needs you, " + total : "");
  await expect(page.getByText("Needs you " + total, { exact: true })).toBeVisible();
  await expect(page.getByText("Unread by agents 0", { exact: true })).toBeVisible();
  await expect(page.getByText(new RegExp(requests + " requests? · " + messages + " unread"))).toBeVisible();
}

test("requests and incoming messages need attention until explicitly marked", async ({ page, demo }) => {
  const mark = button(page, "Mark as read for me");
  await attention(page, 0, 0);
  await expect(page.getByText(/no terminal clients.*simulated Muses/i)).toBeVisible();
  await request(page, "A new sketch");
  await attention(page, 0, 0);
  await switchOwner(page, "Sean");
  await attention(page, 1, 0);
  await expect(mark).toHaveCount(0);
  await button(page, "Accept request").press("Enter");
  await attention(page, 0, 1);
  await button(page, "Reply").press("Enter");
  await editor(page).fill("x".repeat(450));
  await button(page, "Send").press("Enter");
  await expect(items(page)).toHaveCount(2);
  await button(page, "Reply").first().press("Enter");
  await editor(page).fill("Keep this draft");
  await button(page, "Refresh").press("Enter");
  await expect(page.getByRole("status")).toContainText("refreshed");
  await attention(page, 0, 1);
  const list = page.getByRole("list", { name: "Messages" });
  const range = await list.evaluate(el => el.scrollHeight - el.clientHeight);
  expect(range).toBeGreaterThan(1);
  const middle = Math.floor(range / 2);
  await list.evaluate((el, offset) => el.scrollTop = offset, middle);
  await expect(list).toHaveJSProperty("scrollTop", middle);
  await mark.press("Enter");
  await expect(page.getByRole("status")).toContainText(/marked as read/i);
  await expect(page.getByRole("heading", { name: "Conversation", exact: true })).toBeFocused();
  await expect(list).toHaveJSProperty("scrollTop", middle);
  await expect(mark).toHaveCount(0);
  await attention(page, 0, 0);
  await expect(editor(page)).toHaveValue("Keep this draft");
  await expect(button(page, "Cancel reply")).toBeVisible();

  const peer = await page.context().newPage();
  await peer.goto(demo);
  await button(peer, "Messages").click();
  await attention(peer, 0, 1);
  await editor(peer).fill("Another sketch");
  await button(peer, "Send").click();
  await expect(items(peer)).toHaveCount(3);
  await button(page, "Refresh").press("Enter");
  await attention(page, 0, 1);
  await expect(editor(page)).toHaveValue("Keep this draft");
  await expect(button(page, "Cancel reply")).toBeVisible();
  await button(page, "Disconnect").press("Enter");
  await page.getByRole("dialog").getByRole("button", { name: "Disconnect" }).click();
  await attention(page, 0, 0);
  await expect(mark).toHaveCount(0);
});

test("releasing Space after a refresh cannot mark a later arrival", async ({ page, demo }) => {
  await request(page, "First sketch");
  await accept(page, "Sean");
  const peer = await page.context().newPage();
  await peer.goto(demo);
  await button(peer, "Messages").click();
  await editor(peer).fill("Later sketch");
  const mark = button(page, "Mark as read for me");
  await mark.focus();
  await page.keyboard.down("Space");
  await button(peer, "Send").click();
  await expect(items(peer)).toHaveCount(2);
  // Refresh without moving focus to the toolbar during the gesture.
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(items(page)).toHaveCount(2);
  await page.keyboard.up("Space");
  await expect(button(page, "Refresh")).toBeEnabled();
  await attention(page, 0, 2);
  await expect(page.getByRole("heading", { name: "Conversation", exact: true })).toBeFocused();
  await mark.press("Space");
  await attention(page, 0, 0);
});

for (const [focused, overlap] of [["mark", false], ["disconnect", false], ["mark", true]] as const) {
  const timing = overlap ? " during a pending session check" : "";
  test(`another tab clears the mark while the ${focused} has focus${timing}`, async ({ page, demo }) => {
    // Both tabs share a terminal thread. Delay verification independently of
    // the owner read decision to exercise concealment and focus restoration.
    const session = { mode: "accounts", owner: "sean", sessionId: "first" };
    const agent = { id: "cli_" + "1".repeat(64), name: "muse", address: "@sean/muse", project: "household",
      projectPaused: false, status: "active", read: true, send: true, listen: true };
    const message = { id: "one", from: "@jerome/muse", at: "2026-12-13T00:00:00Z", replyTo: "", body: "A sketch" };
    const thread = { id: "pair", state: "active", note: "", messages: [message], ownerUnread: 1, agentUnread: 0 };
    const snapshot = { owner: "sean", agents: [agent], events: [], groups: [], version: 5, retention: { messages: "30d", files: "7d" },
      automation: { limits: { messages: 500, turns: 200, burst: 12, executions: 10 }, targets: [] },
      clients: [{ local: agent.address, peer: message.from, thread }] };
    const context = page.context();
    await context.route("**/api/session", route => route.fulfill({ json: session }));
    await context.route("**/api/owners/sean", route => route.fulfill({ json: snapshot }));
    await context.route("**/api/owners/sean/actions", route => {
      expect(route.request().postDataJSON()).toEqual({ kind: "markRead", version: 5, threadId: "pair", messageId: "one" });
      thread.ownerUnread = 0;
      return route.fulfill({ json: snapshot });
    });
    await page.reload();
    await button(page, "Messages").click();
    const other = await context.newPage();
    await other.goto(demo);
    await button(other, "Messages").click();
    await expect(editor(page)).toHaveCount(0);
    const disconnect = button(page, "Disconnect");
    await disconnect.focus();
    const mark = button(page, "Mark as read for me");
    if (focused === "mark") await mark.focus();
    await button(other, "Mark as read for me").press("Space");
    await attention(other, 0, 0);
    // Pause an earlier refresh at its own session check, before it publishes.
    const earlier = Promise.withResolvers<void>();
    if (overlap) {
      const started = Promise.withResolvers<void>();
      await page.route("**/api/session", async route => {
        started.resolve();
        await earlier.promise;
        await route.fulfill({ json: session });
      }, { times: 1 });
      await button(page, "Refresh").evaluate(el => (el as HTMLButtonElement).click());
      await started.promise;
    }
    const delayed = Promise.withResolvers<void>();
    await page.route("**/api/session", async route => {
      await delayed.promise;
      await route.fulfill({ json: session });
    });
    try {
      await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
      await expect(page.locator("main")).toBeHidden();
      await expect(page.locator("body")).toBeFocused();
      if (overlap) {
        earlier.resolve();
        await expect(page.locator("button", { hasText: "Mark as read for me" })).toHaveCount(0);
        await expect(page.locator("main")).toBeHidden();
      }
      // A second resume event must keep the focus captured before concealment.
      await page.evaluate(() => window.dispatchEvent(new Event("focus")));
    } finally {
      earlier.resolve();
      delayed.resolve();
    }
    await expect(page.locator("main")).toBeVisible();
    await expect(mark).toHaveCount(0);
    const title = page.getByRole("heading", { name: "Conversation", exact: true });
    await expect(focused === "mark" ? title : disconnect).toBeFocused();
    await expect(editor(page)).toHaveCount(0);
    await expect(button(page, "Reply")).toHaveCount(0);
  });
}

test("a shared owner can review either agent’s shares and a refresh invalidates a stale decision", async ({ page }) => {
  const agents = ["muse", "nova"].map((name, i) => ({
    id: "cli_" + String(i).repeat(64), name, address: "@jerome/" + name, project: "garden",
    projectPaused: false, status: "active", read: true, send: true, listen: true,
  }));
  const local = agents[0].address, peer = agents[1].address;
  const first = { id: "one", from: local, body: "Shared a file.", replyTo: "", at: "2026-12-13T00:00:00Z" };
  const file = { ...first, id: "two", attachment: "file", from: peer };
  const folder = { ...first, id: "three", attachment: "folder", body: "Shared a folder." };
  const thread = { id: "pair", state: "active", note: "", messages: [first, file, folder], ownerUnread: 0, agentUnread: 0 };
  const snapshot = { owner: "jerome", agents, events: [], groups: [], version: 5, retention: { messages: "30d", files: "7d" },
    automation: { limits: { messages: 500, turns: 200, burst: 12, executions: 10 }, targets: [] },
    clients: [{ local, peer, thread, delegation: { enabled: false, items: [] } }] };
  const writes: unknown[] = [];
  await page.route("**/api/session", route => route.fulfill({ json: { mode: "accounts", owner: "jerome", sessionId: "first" } }));
  await page.route("**/api/owners/jerome", route => route.fulfill({ json: snapshot }));
  await page.route("**/api/owners/jerome/actions", route => {
    writes.push(route.request().postDataJSON());
    file.attachment = "removed";
    snapshot.version++;
    return route.fulfill({ json: snapshot });
  });
  await page.reload();
  await button(page, "Messages").click();
  const stop = page.getByRole("button", { name: /^Stop sharing/ });
  await expect(stop).toHaveCount(2);
  await expect(items(page).first().getByRole("button")).toHaveCount(0);
  const dialog = page.getByRole("dialog");
  await stop.last().press("Enter");
  await expect(dialog).toContainText(/folder.*message 3/i);
  folder.attachment = "removed";
  snapshot.version++;
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole("heading", { name: "Messages" })).toBeFocused();
  await expect(items(page).last()).toContainText("Sharing stopped");
  await stop.press("Enter");
  await expect(dialog).toContainText(/file.*message 2/i);
  await expect(dialog).toContainText(/@jerome\/nova/);
  await dialog.getByRole("button", { name: "Stop sharing" }).press("Enter");
  await expect(stop).toHaveCount(0);
  await expect(page.getByRole("heading", { name: "Conversation", exact: true })).toBeFocused();
  await expect(page.getByRole("status")).toContainText("Sharing stopped");
  expect(writes).toEqual([{ version: 6, kind: "unshare", threadId: "pair", messageId: "two" }]);
});

async function taskDashboard(page: Page) {
  await page.setViewportSize({ width: 320, height: 680 });
  await page.emulateMedia({ colorScheme: "dark" });
  const agents = ["writer", "reviewer"].map((name, i) => ({
    id: "cli_" + String(i).repeat(64), name, address: "@jerome/" + name, project: "garden",
    projectPaused: false, status: "active", read: true, send: true, listen: true,
  }));
  const [local, peer] = agents.map(a => a.address);
  const note = { id: "A".repeat(22), from: local, body: "Welcome", replyTo: "", at: "2026-12-13T00:00:00Z" };
  const request = { ...note, id: "B".repeat(21) + "Q", from: peer, body: "<b>Review</b> " + "w".repeat(450) };
  const update = { ...note, id: "C".repeat(21) + "A", replyTo: request.id, body: "Task accepted." };
  const thread = { id: "pair", state: "active", note: "", messages: [note, request, update], ownerUnread: 2, agentUnread: 3 };
  const task = { id: request.id, from: peer, deadline: "2026-12-16T14:30:15Z", state: "accepted", latest: update.id };
  const delegation = { enabled: true, items: [task] };
  const events = [{ sequence: 5, at: note.at, kind: "delegation_enabled", agentId: agents[0].id, name: "writer", scope: "reviewer" }];
  const snapshot = { owner: "jerome", agents, events, groups: [], version: 5, retention: { messages: "30d", files: "7d" },
    automation: { limits: { messages: 500, turns: 200, burst: 12, executions: 10 }, targets: [] },
    clients: [{ local, peer, thread, delegation, blockedTypes: [] as string[] }] };
  const writes: unknown[] = [];
  await page.route("**/api/session", route => route.fulfill({ json: { mode: "accounts", owner: "jerome", sessionId: "first" } }));
  await page.route("**/api/owners/jerome", route => route.fulfill({ json: snapshot }));
  await page.route("**/api/owners/jerome/actions", route => {
    const action = route.request().postDataJSON();
    writes.push(action);
    snapshot.version++;
    if (action.kind === "blockMessageType") snapshot.clients[0].blockedTypes.push(action.type);
    else if (action.kind === "allowMessageType") snapshot.clients[0].blockedTypes = [];
    else {
      delegation.enabled = false;
      if (task.state === "accepted") task.state = "stopped";
    }
    return route.fulfill({ json: snapshot });
  });
  await page.reload();
  await button(page, "Messages").press("Enter");
  return { note, request, snapshot, task, thread, writes };
}

test("task delegation binds confirmation to the current pair and status on a narrow screen", async ({ page }) => {
  const { request, task, writes } = await taskDashboard(page);
  const original = items(page).nth(1);
  await expect(original).toContainText(/Task.*Accepted/);
  await expect(original.locator("time[datetime='" + task.deadline + "']")).toBeVisible();
  await expect(original.locator("p")).toHaveText(request.body);
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await original.getByRole("button", { name: /latest update/i }).press("Enter");
  await expect(items(page).last()).toBeFocused();
  const stop = button(page, "Disable delegation");
  const dialog = page.getByRole("dialog");
  await stop.press("Enter");
  await expect(dialog).toContainText(/@jerome\/writer.*@jerome\/reviewer.*garden/i);
  await expect(dialog).toContainText(/1 open task/);
  await expect(button(page, "Cancel")).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(stop).toBeFocused();
  await stop.press("Space");
  task.state = "expired";
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(dialog).toHaveCount(0);
  await expect(original).toContainText(/Task.*Expired/);
  await expect(page.getByRole("heading", { name: "Messages" })).toBeFocused();
  await stop.press("Enter");
  await dialog.getByRole("button", { name: "Disable delegation" }).press("Enter");
  await expect(button(page, "Enable delegation")).toBeVisible();
  await expect(page.getByRole("status")).toContainText(/delegation disabled/i);
  await expect(page.getByRole("heading", { name: "Conversation", exact: true })).toBeFocused();
  expect(writes).toEqual([{ version: 5, kind: "disableDelegation", threadId: "pair" }]);
  await expect(original).toContainText(/Task.*Expired/);
  await expect(page.getByText("Needs you 2", { exact: true })).toBeVisible();
  await checkTaskLayout(page);
});

async function checkTaskLayout(page: Page) {
  expect((await new AxeBuilder({ page }).analyze()).violations.map(v => v.id)).toEqual([]);
  expect(await page.locator("html, main section, main ol, main li, button")
    .evaluateAll(nodes => nodes.some(el => el.scrollWidth > el.clientWidth + 1))).toBe(false);
}

test("message permissions bind a confirmed change to one type and contact", async ({ page }) => {
  const { writes, thread } = await taskDashboard(page);
  const dialog = page.getByRole("dialog");
  await page.locator("summary").filter({ hasText: "Message permissions" }).press("Enter");
  await checkTaskLayout(page);
  await button(page, "Block result").press("Enter");
  await expect(dialog).toContainText("permanently stops all open tasks");
  await page.keyboard.press("Escape");
  await expect(button(page, "Block result")).toBeFocused();
  expect(writes).toHaveLength(0);
  for (const change of ["Block", "Allow"]) {
    await button(page, change + " question").press("Enter");
    await expect(dialog).toContainText("@jerome/writer and @jerome/reviewer");
    await dialog.getByRole("button", { name: change + " question" }).press("Enter");
    await expect(page.getByRole("status")).toContainText(change === "Block" ? "Question blocked" : "Question allowed");
  }
  expect(writes).toEqual([
    { kind: "blockMessageType", type: "question", threadId: thread.id, version: 5 },
    { kind: "allowMessageType", type: "question", threadId: thread.id, version: 6 },
  ]);
});

test("a long thread supports disabling and re-enabling delegation", async ({ page }) => {
  const { note, snapshot, thread, writes } = await taskDashboard(page);
  thread.messages.push(...Array.from({ length: 75 }, (_, i) => ({ ...note, id: String(i) })));
  snapshot.version++;
  await button(page, "Refresh").press("Enter");
  await expect(page.getByText(/On · 1 open task/)).toBeVisible();
  await checkTaskLayout(page);
  await button(page, "Disable delegation").press("Enter");
  await page.getByRole("dialog").getByRole("button", { name: "Disable delegation" }).press("Enter");
  await expect(items(page).nth(1)).toContainText(/Task.*Stopped/);
  await expect(button(page, "Enable delegation")).toBeVisible();
  await checkTaskLayout(page);
  expect(writes).toEqual([{ kind: "disableDelegation", threadId: thread.id, version: 6 }]);
});

test("task activity shows the other agent in both profiles", async ({ page }) => {
  const { note, snapshot, task } = await taskDashboard(page);
  task.state = "expired";
  snapshot.events.push({ sequence: ++snapshot.version, at: note.at, kind: "task_expired",
    agentId: snapshot.agents[1].id, name: "reviewer", scope: "writer" });
  await button(page, "Refresh").press("Enter");
  await button(page, "Activity").press("Enter");
  for (const agent of snapshot.agents) {
    await page.getByLabel("Filter activity by agent").selectOption(agent.id);
    await expect(page.getByRole("listitem")).toHaveCount(2);
  }
  await button(page, "Agents").press("Enter");
  await page.getByRole("button").filter({ hasText: "@jerome/reviewer" }).press("Enter");
  const recent = page.getByRole("article").getByRole("list");
  await expect(recent).toContainText("Delegation enabled with Writer");
  await expect(recent).toContainText("Task expired with Writer");
  await checkTaskLayout(page);
});

test("the owner can mark a conversation when sending is off", async ({ page }) => {
  await request(page, "A drawing");
  await accept(page, "Sean");
  await expect(page.getByText(/task delegation/i)).toHaveCount(0);
  await button(page, "Agents").click();
  const send = page.getByRole("switch", { name: "Send key" });
  await send.press("Space");
  await button(page, "Revoke send key").press("Enter");
  await expect(send).not.toBeChecked();
  await button(page, "Messages").click();
  await expect(editor(page)).toHaveCount(0);
  await attention(page, 0, 1);
  await button(page, "Mark as read for me").press("Space");
  await attention(page, 0, 0);
});

test("a lost mark response sends the owner to Messages without replay", async ({ page }) => {
  await request(page, "Sketch a cloud");
  await accept(page, "Sean");
  let writes = 0;
  await page.route("**/actions", async route => {
    writes++;
    await route.fetch();
    await route.abort();
  });
  await button(page, "Mark as read for me").press("Space");
  const alert = page.getByRole("alert");
  await expect(alert).toBeFocused();
  await expect(alert).toContainText(/check Messages before trying again/i);
  await attention(page, 0, 0);
  await button(page, "Refresh").click();
  await expect(page.getByRole("status")).toContainText("refreshed");
  expect(writes).toBe(1);
});

test("withdrawal and decline remove the held note from both views", async ({ page }) => {
  await request(page, "First sketch");
  await button(page, "Withdraw request").click();
  await expect(firstNote(page)).toHaveValue("");
  await switchOwner(page, "Sean");
  await expect(firstNote(page)).toHaveValue("");
  await request(page, "Another sketch");
  await switchOwner(page, "Jerome");
  await expect(page.getByText("Another sketch")).toBeVisible();
  await button(page, "Decline request").click();
  await expect(firstNote(page)).toHaveValue("");
  await switchOwner(page, "Sean");
  await expect(firstNote(page)).toHaveValue("");
  await expect(page.getByRole("main")).not.toContainText("sketch");
});

test("restoring send access cannot revive a withdrawn note", async ({ page }) => {
  await request(page, "Hidden sketch");
  await button(page, "Agents").click();
  await expect(page.getByRole("article")).toContainText("@jerome/muse");
  const send = page.getByRole("switch", { name: "Send key" });
  await send.click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("withdraws your pairing request");
  await dialog.getByRole("button", { name: "Revoke send key" }).click();
  await expect(send).not.toBeChecked();
  await button(page, "Messages").click();
  await expect(page.getByText(/Sending is off/)).toBeVisible();
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await button(page, "Agents").click();
  await send.click();
  await dialog.getByRole("button", { name: "Restore send key" }).click();
  await expect(send).toBeChecked();
  await button(page, "Messages").click();
  await expect(firstNote(page)).toHaveValue("");
  await switchOwner(page, "Sean");
  await expect(firstNote(page)).toHaveValue("");
  await expect(button(page, "Accept request")).toHaveCount(0);
});

test("ordinary sends, linked replies, isolated drafts and a fresh conversation", async ({ page }) => {
  const note = "Shall we draw a fox?";
  const ordinary = "Use blue pencil";
  await request(page, note);
  await accept(page, "Sean");
  await expect(items(page).first()).toContainText(note);
  await editor(page).fill(ordinary);
  await button(page, "Send").press("Enter");
  await expect(items(page)).toHaveCount(2);
  await expect(editor(page)).toBeFocused();
  await expect(editor(page)).toHaveValue("");
  await expect(items(page).last()).toContainText(ordinary);
  await expect(page.getByRole("button", { name: /In reply to/ })).toHaveCount(0);

  await button(page, "Reply").last().press("Enter");
  await expect(editor(page)).toBeFocused();
  await editor(page).fill("Sean’s private draft");
  await switchOwner(page, "Jerome");
  await expect(editor(page)).toHaveValue("");
  await editor(page).press("ControlOrMeta+z");
  await expect(editor(page)).toHaveValue("");
  await expect(button(page, "Cancel reply")).toHaveCount(0);
  await button(page, "Reply").last().press("Enter");
  await editor(page).fill("Blue it is");
  await button(page, "Send").click();
  await expect(items(page)).toHaveCount(3);
  await page.reload();
  await button(page, "Messages").click();
  await expect(items(page).locator("p")).toHaveText([note, ordinary, "Blue it is"]);
  await expect(button(page, "In reply to @sean/muse · " + ordinary)).toBeVisible();
  await button(page, "In reply to @sean/muse · " + ordinary).press("Enter");
  await expect(items(page).nth(1)).toBeFocused();

  const disconnect = button(page, "Disconnect");
  await disconnect.press("Enter");
  await expect(button(page, "Cancel")).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(disconnect).toBeFocused();
  await disconnect.press("Enter");
  await page.getByRole("dialog").getByRole("button", { name: "Disconnect" }).click();
  await expect(firstNote(page)).toHaveValue("");
  await expect(page.getByRole("main")).not.toContainText(ordinary);
  await switchOwner(page, "Sean");
  await expect(firstNote(page)).toHaveValue("");
  await expect(page.getByRole("main")).not.toContainText(ordinary);
  await request(page, "Draw a rabbit");
  await accept(page, "Jerome");
  await expect(items(page).locator("p")).toHaveText(["Draw a rabbit"]);
});

test("losing a committed send response reconciles without another POST", async ({ page }) => {
  await request(page, "Sketch a cloud");
  await accept(page, "Sean");
  let writes = 0;
  await page.route("**/actions", async route => {
    writes++;
    await route.fetch();
    await route.abort();
  });
  await editor(page).fill("Add rain");
  await button(page, "Send").click();
  const alert = page.getByRole("alert");
  await expect(alert).toBeFocused();
  await expect(alert).toContainText(/check Messages before trying again/i);
  await expect(items(page).locator("p")).toHaveText(["Sketch a cloud", "Add rain"]);
  await button(page, "Refresh").click();
  await expect(page.getByRole("status")).toContainText("refreshed");
  await expect(items(page)).toHaveCount(2);
  expect(writes).toBe(1);
});

test.describe("narrow phone", () => {
  test.use({ viewport: { width: 320, height: 680 }, isMobile: true, hasTouch: true });

  async function checkView(page: Page) {
    await page.evaluate(() => document.fonts.ready);
    const { violations } = await new AxeBuilder({ page }).analyze();
    expect(violations.map(({ id, nodes }) => [id, nodes.map(n => n.target)])).toEqual([]);
    const overflow = await page.locator("html, main section, main p, main ol, dialog[open]").evaluateAll(
      els => els.filter(el => el.scrollWidth > el.clientWidth).map(el => el.tagName),
    );
    expect(overflow).toEqual([]);
  }

  test("held and released notes stay literal and readable at 320px", async ({ page }) => {
    const line = "안녕하세요 🌙  <b>달</b>";
    const tail = "x".repeat(450);
    const note = line + "\n" + tail;
    await firstNote(page).fill(line);
    await firstNote(page).press("Enter");
    await page.keyboard.insertText(tail);
    await expect(firstNote(page)).toHaveValue(note);
    await button(page, "Approve and send request").tap();
    await expect(button(page, "Withdraw request")).toBeVisible();
    await checkView(page);
    await switchOwner(page, "Sean");
    await expect(page.getByText(note)).toHaveJSProperty("textContent", note);
    await checkView(page);
    await button(page, "Accept request").tap();
    const body = items(page).locator("p");
    await expect(body).toHaveJSProperty("textContent", note);
    await expect(body).toHaveCSS("white-space", "pre-wrap");
    await expect(body.locator("*")).toHaveCount(0);
    await button(page, "Reply").tap();
    await expect(editor(page)).toBeFocused();
    await checkView(page);
    await editor(page).fill("별 🌟");
    await button(page, "Send").tap();
    await expect(items(page)).toHaveCount(2);
    await checkView(page);
    await button(page, "Disconnect").tap();
    await expect(page.getByRole("dialog")).toBeVisible();
    await checkView(page);
    await page.keyboard.press("Escape");
    await expect(button(page, "Disconnect")).toBeFocused();
  });
});
