import AxeBuilder from "@axe-core/playwright";
import { expect, type Page } from "@playwright/test";
import type { Agent, DirectMessage, Snapshot } from "../src/api";
import { test } from "./demo";

const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true });
const messages = (page: Page) => page.getByRole("combobox", { name: "Messages" });
const files = (page: Page) => page.getByRole("combobox", { name: "Files and folders" });
const at = "2026-12-13T00:00:00Z";
const session = { mode: "accounts", owner: "jerome", sessionId: "first" };

async function open(page: Page, demo: string) {
  const agents: Agent[] = ["codex", "muse"].map((name, i) => ({
    id: "cli_" + String(i).repeat(64), name, project: "kite", projectPaused: false,
    address: "@jerome/" + name, status: "active", read: true, send: true, listen: true,
  }));
  const snapshot: Snapshot = {
    owner: "jerome", agents, clients: [], groups: [], version: 4, retention: { messages: "30d", files: "7d" },
    automation: { limits: { messages: 500, turns: 200, burst: 12, executions: 10 }, targets: [] },
    events: [{ sequence: 4, at, name: "", scope: "", agentId: "", kind: "owner_created" }],
  };
  await page.route("**/api/session", route => route.fulfill({ json: session }));
  await page.route("**/api/owners/jerome", route => route.fulfill({ json: snapshot }));
  await page.goto(demo);
  await expect(button(page, "Invite agent")).toBeEnabled();
  return snapshot;
}

async function layout(page: Page) {
  await page.evaluate(() => document.fonts.ready);
  expect(await page.locator("html, main form, dialog[open], table").evaluateAll(
    nodes => nodes.filter(el => el.scrollWidth > el.clientWidth).map(el => el.tagName),
  )).toEqual([]);
  const { violations } = await new AxeBuilder({ page }).analyze();
  expect(violations.map(v => [v.id, v.nodes.map(node => node.target)])).toEqual([]);
}

test("only a persistent owner can review and confirm both retention periods", async ({ page, demo }) => {
  await page.setViewportSize({ width: 320, height: 680 });
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto(demo);
  await button(page, "Activity").click();
  await expect(messages(page)).toHaveCount(0);
  const snapshot = await open(page, demo);
  const writes: unknown[] = [];
  await page.route("**/api/owners/jerome/actions", route => {
    writes.push(route.request().postDataJSON());
    snapshot.version++;
    snapshot.retention = { messages: "1d", files: "forever" };
    snapshot.events.push({ ...snapshot.events[0], kind: "retention_changed", sequence: 5 },
      { ...snapshot.events[0], kind: "content_expired", sequence: 6 });
    return route.fulfill({ json: snapshot });
  });
  await expect(messages(page)).toHaveCount(0);
  await button(page, "Activity").press("Enter");
  const review = button(page, "Review changes");
  await expect(messages(page)).toHaveValue("30d");
  await expect(files(page)).toHaveValue("7d");
  await expect(review).toBeDisabled();
  await layout(page);
  await messages(page).selectOption("1d");
  await files(page).selectOption("forever");
  await files(page).focus();
  await page.keyboard.press("Tab");
  await expect(review).toBeFocused();
  await page.keyboard.press("Enter");
  const modal = page.getByRole("dialog", { name: /retention/i });
  await expect(button(page, "Cancel")).toBeFocused();
  await expect(modal).toContainText(/30 days.*1 day/);
  await expect(modal).toContainText(/7 days.*Keep indefinitely/);
  await expect(modal).toContainText(/existing.*future.*Jerome’s agents.*Household/i);
  await expect(modal).toContainText(/immediately.*everyone/i);
  await expect(modal).toContainText(/cannot undo|can’t undo/i);
  await layout(page);
  await page.keyboard.press("Escape");
  await expect(review).toBeFocused();
  expect(writes).toEqual([]);
  await review.press("Enter");
  await button(page, "Change retention").press("Enter");
  await expect(page.getByRole("status")).toContainText(/retention/i);
  await expect(page.getByRole("heading", { name: /retention/i })).toBeFocused();
  await expect(review).toBeDisabled();
  await expect(page.getByRole("list")).toContainText(/Content expired.*Retention changed/);
  expect(writes).toEqual([{ kind: "setRetention", version: 4, retention: { messages: "1d", files: "forever" } }]);
});

test("a changed policy invalidates an open review and a conflict never replays a write", async ({ page, demo }) => {
  await page.clock.install();
  const snapshot = await open(page, demo);
  let writes = 0;
  await page.route("**/api/owners/jerome/actions", route => {
    writes++;
    snapshot.version++;
    snapshot.retention = { messages: "90d", files: "1d" };
    return route.fulfill({ status: 409 });
  });
  await button(page, "Activity").click();
  await messages(page).selectOption("forever");
  await button(page, "Review changes").click();
  snapshot.version++;
  snapshot.retention = { messages: "7d", files: "30d" };
  await page.clock.fastForward(30000);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByRole("status")).toContainText(/changed/);
  await expect(messages(page)).toHaveValue("7d");
  await expect(files(page)).toHaveValue("30d");
  expect(writes).toBe(0);
  await files(page).selectOption("90d");
  await button(page, "Review changes").click();
  await button(page, "Change retention").click();
  await expect(page.getByRole("alert")).toBeFocused();
  await expect(messages(page)).toHaveValue("90d");
  await expect(files(page)).toHaveValue("1d");
  await expect(button(page, "Review changes")).toBeDisabled();
  expect(writes).toBe(1);
});

test("a quiet refresh preserves a focused draft and an unchanged decision", async ({ page, demo }) => {
  await page.clock.install();
  await open(page, demo);
  await button(page, "Activity").click();
  await files(page).selectOption("30d");
  await files(page).focus();
  const read = page.waitForResponse("**/api/owners/jerome", { timeout: 2500 });
  await page.clock.fastForward(30000);
  await read;
  await expect(files(page)).toBeFocused();
  await expect(files(page)).toHaveValue("30d");
  await button(page, "Review changes").click();
  const confirm = button(page, "Change retention");
  await confirm.focus();
  const checked = page.waitForResponse("**/api/owners/jerome");
  await page.clock.fastForward(30000);
  await checked;
  await expect(confirm).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(files(page)).toHaveValue("30d");
});

for (const pageName of ["Messages", "Groups"]) {
  test(pageName + " replaces stale content and targets the last live post", async ({ page, demo }) => {
    await page.clock.install();
    const snapshot = await open(page, demo);
    const [local, peer] = snapshot.agents.map(a => a.address);
    const groupId = "A".repeat(22);
    const first = { id: "B".repeat(21) + "Q", from: local, at, replyTo: "", body: "Initial text" };
    const reply = { ...first, id: "C".repeat(21) + "A", from: peer, replyTo: first.id, body: "Still here" };
    const last = { ...first, id: "D".repeat(21) + "g", from: peer, body: "Shared a file.", attachment: "file" } as const;
    const posts: DirectMessage[] = [first, reply, last];
    const publish = (ownerUnread: number) => {
      snapshot.version++;
      if (pageName === "Groups") {
        snapshot.groups = [{ groupId, name: "launch", project: "kite", members: [local, peer], proposer: local,
          state: "active", messages: posts.map(m => ({ ...m, groupId })), ownerUnread, agentUnread: 0 }];
      } else {
        snapshot.clients = [{ local, peer, delegation: { enabled: false, items: [] },
          thread: { id: "pair", note: "", state: "active", messages: posts, ownerUnread, agentUnread: 0 } }];
      }
    };
    const writes: unknown[] = [];
    await page.route("**/api/owners/jerome/actions", route => {
      writes.push(route.request().postDataJSON());
      publish(0);
      return route.fulfill({ json: snapshot });
    });
    publish(3);
    await button(page, "Refresh").click();
    await button(page, pageName).click();
    await expect(page.getByText("Initial text", { exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: /Stop sharing/ })).toBeVisible();
    await page.getByRole("button", { name: /In reply to .*Initial text/ }).focus();
    posts[0] = { ...first, body: "", expired: true };
    posts[2] = { ...last, body: "", expired: true, attachment: undefined };
    publish(1);
    await page.clock.fastForward(30000);
    await expect(page.getByText("Message expired", { exact: true })).toHaveCount(2);
    await expect(page.locator("body")).not.toContainText("Initial text");
    await expect(page.getByRole("button", { name: /Stop sharing/ })).toHaveCount(0);
    await expect(page.getByText("Still here")).toBeVisible();
    await expect(page.getByRole("button", { name: /In reply to .*expired/i })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("list", { name: /messages/i }).getByRole("listitem").first()).toBeFocused();
    await button(page, "Mark as read for me").click();
    await expect(button(page, "Mark as read for me")).toHaveCount(0);
    expect(writes).toEqual([pageName === "Groups"
      ? { kind: "markGroupRead", version: 6, groupId, messageId: reply.id }
      : { kind: "markRead", version: 6, threadId: "pair", messageId: reply.id }]);
  });
}

test("returning to a tab waits for fresh content as well as the session", async ({ page, demo }) => {
  const snapshot = await open(page, demo);
  const [local, peer] = snapshot.agents.map(a => a.address);
  snapshot.clients = [{ local, peer, thread: { id: "pair", note: "Held note", state: "proposed", messages: [], ownerUnread: 0, agentUnread: 0 } }];
  await button(page, "Refresh").click();
  await button(page, "Messages").click();
  await expect(page.getByText("Held note")).toBeVisible();
  snapshot.clients = [];
  const delayed = Promise.withResolvers<void>();
  await page.route("**/api/owners/jerome", async route => {
    await delayed.promise;
    await route.fulfill({ json: snapshot });
  });
  const reading = page.waitForRequest("**/api/owners/jerome");
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await reading;
  try {
    expect(await page.locator("main").isVisible()).toBe(false);
  } finally {
    delayed.resolve();
  }
  await expect(page.getByRole("heading", { name: "No conversations yet" })).toBeVisible();
  await expect(page.locator("body")).not.toContainText("Held note");
});

test("a visible poll restores focus to Messages when a held request expires", async ({ page, demo }) => {
  await page.clock.install();
  const snapshot = await open(page, demo);
  const [local, peer] = snapshot.agents.map(a => a.address);
  snapshot.clients = [{ local, peer, thread: { id: "pair", note: "Held note", state: "proposed", messages: [], ownerUnread: 0, agentUnread: 0 } }];
  await button(page, "Refresh").click();
  await button(page, "Messages").click();
  await button(page, "Allow").focus();
  snapshot.clients = [];
  snapshot.version++;
  await page.clock.fastForward(30000);
  await expect(page.getByRole("heading", { name: "No conversations yet" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Messages", exact: true })).toBeFocused();
});

for (const kind of ["rotate", "invite"] as const) {
  test("a visible poll preserves a current " + kind + " handoff until it is superseded", async ({ page, demo }) => {
    await page.clock.install();
    const snapshot = await open(page, demo);
    const [local, peer] = snapshot.agents.map(a => a.address);
    snapshot.clients = [{ local, peer, thread: { id: "pair", note: "Held note", state: "proposed", messages: [], ownerUnread: 0, agentUnread: 0 } }];
    await button(page, "Refresh").click();
    const inbox = page.locator("nav button").filter({ hasText: "Messages" });
    await expect(inbox).toHaveAttribute("aria-description", "Needs you, 1");
    const rotate = kind === "rotate";
    const name = rotate ? snapshot.agents[0].name : "nova";
    const scope = rotate ? "send" : "";
    const issue = () => snapshot.events.push({
      sequence: ++snapshot.version, at: new Date().toISOString(), agentId: rotate ? snapshot.agents[0].id : "",
      name, kind: rotate ? "rotated" : "invited", scope,
    });
    await page.route("**/api/owners/jerome/actions", route => {
      issue();
      return route.fulfill({ json: {
        ...snapshot, handoff: { kind, address: "@jerome/" + name, scope, secret: "x".repeat(43) },
      } });
    });
    const action = rotate ? "Rotate send key" : "Invite agent";
    await button(page, action).click();
    if (!rotate) await page.getByLabel("Agent name").fill(name);
    await page.getByRole("dialog").getByRole("button", { name: action }).click();
    const field = page.getByLabel(rotate ? "Replacement send key" : "Invitation code");
    await field.focus();
    snapshot.clients = [];
    snapshot.events.push({ ...snapshot.events[0], sequence: ++snapshot.version, kind: "content_expired" });
    await page.clock.fastForward(30000);
    await expect(inbox).not.toHaveAttribute("aria-description");
    await expect(field).toBeFocused();
    await expect(field).toHaveValue("x".repeat(43));
    issue();
    await page.clock.fastForward(30000);
    await expect(page.locator("dialog, textarea")).toHaveCount(0);
    await expect(page.getByRole("status")).toContainText(/changed/i);
  });
}
