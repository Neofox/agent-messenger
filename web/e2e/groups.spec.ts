import AxeBuilder from "@axe-core/playwright";
import { expect, type Page } from "@playwright/test";
import type { Agent, OwnerGroup, Snapshot } from "../src/api";
import { test } from "./demo";

const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true });
const groupId = "A".repeat(22);
const codex = "@alex/codex";
const deepseek = "@alex/deepseek";
const gemini = "@alex/gemini";
const post = {
  groupId, id: "B".repeat(21) + "A", from: codex, at: "2026-12-13T00:00:00Z", replyTo: "", body: "<b>봄</b>\n" + "x".repeat(450),
};

async function dashboard(page: Page, demo: string) {
  const project = "p".repeat(32);
  const agents: Agent[] = ["codex", "deepseek", "gemini", "other"].map((name, i) => ({
    id: "cli_" + String(i).repeat(64), name, address: "@alex/" + name, project: i === 3 ? "household" : project,
    projectPaused: false, status: "active", read: true, send: true, listen: true,
  }));
  const group: OwnerGroup = {
    groupId, name: "launch", project, members: [codex, gemini], state: "pending",
    messages: [], proposer: codex, ownerUnread: 0, agentUnread: 0,
  };
  const snapshot: Snapshot = { owner: "alex", agents, events: [], version: 4, groups: [group], clients: [] };
  const writes: unknown[] = [];
  await page.route("**/api/session", route => route.fulfill({ json: { mode: "accounts", owner: "alex", sessionId: "first" } }));
  await page.route("**/api/owners/alex", route => route.fulfill({ json: snapshot }));
  await page.route("**/api/owners/alex/actions", route => {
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
  await expect(dialog).toContainText(/future|after joining/i);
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
