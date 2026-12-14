import AxeBuilder from "@axe-core/playwright";
import { expect, type Page } from "@playwright/test";
import type { Agent, OwnerGroup, Snapshot } from "../src/api";
import { test } from "./demo";

const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true });
const groupId = "A".repeat(22);
const codex = "@jerome/codex";
const deepseek = "@jerome/deepseek";
const gemini = "@jerome/gemini";
const post = {
  groupId, id: "B".repeat(21) + "A", from: codex, at: "2026-12-13T00:00:00Z", replyTo: "", body: "<b>봄</b>\n" + "x".repeat(450),
};

async function dashboard(page: Page, demo: string) {
  const project = "p".repeat(32);
  const agents: Agent[] = ["codex", "deepseek", "gemini", "other"].map((name, i) => ({
    id: "cli_" + String(i).repeat(64), name, address: "@jerome/" + name, project: i === 3 ? "household" : project,
    projectPaused: false, status: "active", read: true, send: true, listen: true,
  }));
  const group: OwnerGroup = {
    groupId, name: "launch", project, members: [codex, gemini], state: "pending",
    messages: [], proposer: codex, ownerUnread: 0, agentUnread: 0,
  };
  const snapshot: Snapshot = { owner: "jerome", agents, events: [], version: 4, retention: { messages: "30d", files: "7d" },
    automation: { limits: { messages: 500, turns: 200, burst: 12, executions: 10 }, targets: [] }, groups: [group], clients: [] };
  const writes: unknown[] = [];
  await page.route("**/api/session", route => route.fulfill({ json: { mode: "accounts", owner: "jerome", sessionId: "first" } }));
  await page.route("**/api/owners/jerome", route => route.fulfill({ json: snapshot }));
  await page.route("**/api/owners/jerome/actions", route => {
    writes.push(route.request().postDataJSON());
    snapshot.version++;
    return route.fulfill({ json: snapshot });
  });
  await page.goto(demo);
  await expect(button(page, "Groups")).toHaveAccessibleDescription("Needs you, 1");
  await button(page, "Groups").press("Enter");
  await expect(page.getByRole("heading", { name: "Groups", exact: true })).toBeFocused();
  return { group, snapshot, writes };
}

async function checkLayout(page: Page) {
  await page.evaluate(() => document.fonts.ready);
  const { violations } = await new AxeBuilder({ page }).analyze();
  expect(violations.map(({ id, nodes }) => [id, nodes.map(node => node.target)])).toEqual([]);
  const overflow = await page.locator("html, header nav, main section, main p, main ol, dialog[open]").evaluateAll(
    els => els.filter(el => el.scrollWidth > el.clientWidth).map(el => el.tagName),
  );
  expect(overflow).toEqual([]);
}

test("the disposable demo has no group controls", async ({ page, demo }) => {
  await page.goto(demo);
  await expect(button(page, "Messages")).toBeVisible();
  await expect(button(page, "Groups")).toHaveCount(0);
});

test("a changed proposal invalidates the dialog before another decision", async ({ page, demo }) => {
  const { group, snapshot, writes } = await dashboard(page, demo);
  await button(page, "Approve group").press("Enter");
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText(group.project);
  await expect(dialog).toContainText(/share files and folders without further approval/i);
  for (const member of group.members) await expect(dialog).toContainText(member);
  await expect(button(page, "Cancel")).toBeFocused();
  group.members = [codex, deepseek, gemini];
  snapshot.version++;
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole("status")).toContainText("changed");
  await expect(page.getByRole("heading", { name: "Groups", exact: true })).toBeFocused();
  await button(page, "Decline group").press("Enter");
  await expect(dialog).toContainText(deepseek);
  snapshot.groups!.pop();
  await dialog.getByRole("button", { name: "Decline group" }).press("Enter");
  await expect(page.getByRole("heading", { name: "No groups yet" })).toBeFocused();
  expect(writes).toEqual([{ kind: "declineGroup", version: 5, groupId }]);
});

test("review, membership and owner reading work on a narrow screen without a composer", async ({ page, demo }) => {
  await page.setViewportSize({ width: 320, height: 680 });
  const { group, snapshot, writes } = await dashboard(page, demo);
  group.name = "w".repeat(32);
  snapshot.version++;
  await button(page, "Refresh").press("Enter");
  const title = page.getByRole("heading", { name: group.name, exact: true });
  await expect(title).toBeVisible();
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await checkLayout(page);
  const dialog = page.getByRole("dialog");
  await button(page, "Approve group").press("Enter");
  await checkLayout(page);
  group.state = "active";
  await dialog.getByRole("button", { name: "Approve group" }).press("Enter");
  await expect(title).toBeFocused();
  const choice = page.getByRole("combobox", { name: "New member" });
  await expect(choice.locator("option")).toHaveCount(2);
  await choice.selectOption(deepseek);
  await button(page, "Add member").press("Enter");
  await expect(dialog).toContainText(deepseek);
  await expect(dialog).toContainText(/future messages, files and folders/i);
  group.members = [codex, deepseek, gemini];
  await dialog.getByRole("button", { name: "Add member" }).press("Enter");
  await expect(title).toBeFocused();
  group.messages = [post];
  group.agentUnread = 2;
  group.ownerUnread = 1;
  snapshot.version++;
  await button(page, "Refresh").press("Enter");
  await expect(page.getByText(post.body)).toHaveJSProperty("textContent", post.body);
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await expect(button(page, "Reply")).toHaveCount(0);
  await checkLayout(page);
  group.ownerUnread = 0;
  await button(page, "Mark as read for me").press("Space");
  await expect(title).toBeFocused();
  await expect(button(page, "Groups")).toHaveAccessibleDescription("");
  await expect(page.getByText("Unread by agents 2", { exact: true })).toBeVisible();
  await button(page, "Remove " + codex).press("Enter");
  await expect(dialog).toContainText(codex);
  await expect(dialog).toContainText(/sharing stops.*files and folders.*previously downloaded/i);
  group.members = [deepseek, gemini];
  await dialog.getByRole("button", { name: "Remove member" }).press("Enter");
  await expect(title).toBeFocused();
  await expect(page.getByText(post.body)).toBeVisible();
  await button(page, "Remove " + gemini).press("Enter");
  await expect(dialog).toContainText(/close/i);
  await expect(button(page, "Cancel")).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(button(page, "Remove " + gemini)).toBeFocused();
  await button(page, "Close group").press("Enter");
  await expect(dialog).toContainText(/stops all sharing.*previously downloaded/i);
  snapshot.groups!.pop();
  await dialog.getByRole("button", { name: "Close group" }).press("Enter");
  await expect(page.getByRole("heading", { name: "No groups yet" })).toBeFocused();
  expect(writes).toEqual([
    { kind: "approveGroup", version: 5, groupId },
    { kind: "addMember", version: 6, groupId, member: deepseek },
    { kind: "markGroupRead", version: 8, groupId, messageId: post.id },
    { kind: "removeMember", version: 9, groupId, member: codex },
    { kind: "closeGroup", version: 10, groupId },
  ]);
});

test("a new proposal does not replace a selected group or extend a pending read gesture", async ({ page, demo }) => {
  await page.setViewportSize({ width: 320, height: 480 });
  const { group, snapshot, writes } = await dashboard(page, demo);
  group.state = "active";
  group.messages = [post];
  group.ownerUnread = 1;
  snapshot.version++;
  await button(page, "Refresh").press("Enter");
  const mark = button(page, "Mark as read for me");
  await mark.focus();
  await mark.evaluate(el => el.scrollIntoView({ block: "start" }));
  await page.keyboard.down("Space");
  const proposal = {
    ...group, name: "design", groupId: "D".repeat(21) + "Q", state: "pending" as const, messages: [], ownerUnread: 0,
  };
  snapshot.groups!.push(proposal);
  snapshot.events.push({ sequence: 6, at: post.at, kind: "group_proposed", agentId: snapshot.agents[0].id, name: "codex", scope: "design" });
  group.messages.push({ ...post, id: "C".repeat(21) + "g", from: gemini, replyTo: post.id, body: "Second message" });
  group.ownerUnread++;
  snapshot.version++;
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(page.getByText("Second message")).toBeVisible();
  await page.keyboard.up("Space");
  const title = page.getByRole("heading", { name: group.name, exact: true });
  await expect(title).toBeFocused();
  await expect(title).toBeInViewport();
  expect(writes).toEqual([]);
  await page.getByRole("button", { name: /In reply to/ }).press("Enter");
  await expect(page.getByRole("list", { name: "Group messages" }).getByRole("listitem").first()).toBeFocused();
  await page.getByRole("button", { name: /^design/ }).press("Enter");
  await expect(page.getByRole("heading", { name: "design", exact: true })).toBeFocused();
  await expect(page.getByText("Second message")).toHaveCount(0);
  await button(page, "Activity").press("Enter");
  await expect(page.getByRole("list")).toContainText("Group proposed · design");
});

test("a proposal disappearing in another tab leaves focus on Groups", async ({ page, demo }) => {
  const { snapshot, writes } = await dashboard(page, demo);
  await button(page, "Approve group").focus();
  snapshot.groups!.pop();
  snapshot.version++;
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(page.getByRole("heading", { name: "No groups yet" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Groups", exact: true })).toBeFocused();
  expect(writes).toEqual([]);
});

async function sharedGroup(page: Page, demo: string) {
  const fixture = await dashboard(page, demo);
  const { group, snapshot } = fixture;
  group.state = "active";
  group.messages = [
    { ...post, body: "Shared a file.", attachment: "file" },
    { ...post, id: "C".repeat(21) + "A", body: "Shared a folder." },
    { ...post, id: "D".repeat(21) + "g", from: gemini, body: "Shared a folder.", attachment: "folder" },
  ];
  snapshot.version++;
  snapshot.events.push({ sequence: 5, at: post.at, kind: "group_share_sent", agentId: snapshot.agents[2].id, name: "gemini", scope: group.name });
  await button(page, "Refresh").press("Enter");
  const list = page.getByRole("list", { name: "Group messages" });
  await expect(list.getByRole("listitem")).toHaveCount(3);
  return { ...fixture, list, stop: button(page, "Stop sharing folder in message 3") };
}

test("an owner can stop an exact group share with only a generic note on a narrow screen", async ({ page, demo }) => {
  await page.setViewportSize({ width: 320, height: 680 });
  await page.emulateMedia({ colorScheme: "dark" });
  const { group, snapshot, writes, list, stop } = await sharedGroup(page, demo);
  await expect(list.locator("p")).toHaveText(["Shared a file.", "Shared a folder.", "Shared a folder."]);
  await expect(list.getByText(/Sharing active/)).toHaveCount(2);
  await expect(list.getByRole("listitem").nth(1).getByRole("button")).toHaveCount(0);
  await expect(page.locator("a[download], input[type=file], textarea")).toHaveCount(0);
  await checkLayout(page);
  await stop.press("Enter");
  const dialog = page.getByRole("dialog", { name: "Stop sharing?" });
  await expect(button(page, "Cancel")).toBeFocused();
  await expect(dialog).toContainText(group.project);
  await expect(dialog).toContainText(group.name);
  await expect(dialog).toContainText(/folder.*@jerome\/gemini.*message 3.*previously downloaded copies/i);
  await checkLayout(page);
  await page.keyboard.press("Escape");
  await expect(stop).toBeFocused();
  expect(writes).toEqual([]);
  await stop.press("Space");
  group.messages[2].attachment = "removed";
  snapshot.events.push({ ...snapshot.events[0], sequence: 6, kind: "group_share_removed" });
  await dialog.getByRole("button", { name: "Stop sharing", exact: true }).press("Enter");
  await expect(page.getByRole("heading", { name: group.name, exact: true })).toBeFocused();
  await expect(page.getByRole("status")).toHaveText("Sharing stopped.");
  await expect(list).toContainText("Sharing stopped · Message 3");
  await expect(stop).toHaveCount(0);
  await expect(button(page, "Stop sharing file in message 1")).toBeVisible();
  expect(writes).toEqual([{ kind: "unshareGroup", groupId, messageId: group.messages[2].id, version: 5 }]);
  await button(page, "Activity").press("Enter");
  for (const event of ["Group share sent", "Group sharing stopped"]) {
    await expect(page.getByRole("listitem").filter({ hasText: event + " · launch" })).toContainText(gemini);
  }
});

test("a changed group note cancels an open withdrawal and a pending keyboard gesture", async ({ page, demo }) => {
  const { group, writes, list, stop } = await sharedGroup(page, demo);
  await stop.press("Enter");
  await expect(button(page, "Cancel")).toBeFocused();
  group.messages[2].from = codex;
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByRole("status")).toContainText("changed");
  await expect(page.getByRole("heading", { name: "Groups", exact: true })).toBeFocused();
  await stop.focus();
  await page.keyboard.down("Space");
  group.messages[2].attachment = "removed";
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(list).toContainText("Sharing stopped · Message 3");
  await page.keyboard.up("Space");
  await expect(page.getByRole("heading", { name: group.name, exact: true })).toBeFocused();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect(writes).toEqual([]);
});

test("send revocation warns about a group upload even without a direct conversation", async ({ page, demo }) => {
  const { writes } = await sharedGroup(page, demo);
  await button(page, "Agents").press("Enter");
  const send = page.getByRole("switch", { name: "Send key" });
  await expect(send).toHaveAccessibleDescription(/share files and folders.*groups.*stop sharing/i);
  const read = page.getByRole("switch", { name: "Read key" });
  await expect(read).toHaveAccessibleDescription(/download shared files and folders.*groups/i);
  await send.press("Space");
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText(codex);
  await expect(dialog).toContainText(/permanently stops sharing.*previously downloaded/i);
  await page.keyboard.press("Escape");
  await read.press("Space");
  await expect(dialog).toContainText(/download.*until.*restore/i);
  await page.keyboard.press("Escape");
  await button(page, "Rotate send key").press("Enter");
  await expect(dialog).toContainText(/existing shares stay available/i);
  expect(writes).toEqual([]);
});
