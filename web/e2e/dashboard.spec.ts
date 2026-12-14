import { expect, type Page } from "@playwright/test";
import { test } from "./demo";

const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true });
const row = (page: Page, address: string) =>
  page.getByRole("complementary").getByRole("button").filter({ hasText: address });

async function confirm(page: Page, action: string, address: string) {
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText(address);
  await dialog.getByRole("button", { name: action, exact: true }).click();
}

async function invite(page: Page, name: string) {
  await button(page, "Invite agent").click();
  await page.getByLabel("Agent name").fill(name);
  await confirm(page, "Invite agent", "@jerome/" + name);
  await expect(page.getByRole("article")).toContainText("@jerome/" + name);
}

test.beforeEach(async ({ page, demo }) => {
  await page.goto(demo);
  await expect(row(page, "@jerome/muse")).toBeVisible();
});

test("selecting a distant desktop row brings its profile into view", async ({ page }) => {
  for (let i = 0; i < 10; i++) await invite(page, "helper" + i);
  const scout = row(page, "@jerome/scout");
  await scout.scrollIntoViewIfNeeded();
  await expect(page.getByRole("heading", { name: "Helper9" })).not.toBeInViewport();
  await scout.press("Enter");
  const title = page.getByRole("heading", { name: "Scout" });
  await expect(title).toBeFocused();
  await expect(title).toBeInViewport();
});

test("a lost write response and failed reload focus Retry and block edits", async ({ page }) => {
  let writes = 0;
  await page.route("**/api/owners/jerome/actions", async route => {
    writes++;
    await route.fetch();
    await route.abort();
  });
  await page.route("**/api/owners/jerome", route => route.abort(), { times: 1 });
  await page.getByRole("switch", { name: "Read key" }).click();
  await confirm(page, "Revoke read key", "@jerome/muse");
  await expect(page.getByRole("alert")).toBeVisible();
  await expect(button(page, "Invite agent")).toBeDisabled();
  await expect(page.getByRole("article")).toHaveCount(0);
  await expect(button(page, "Retry")).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("article")).toContainText("@jerome/muse");
  await expect(page.getByRole("switch", { name: "Read key" })).not.toBeChecked();
  await expect(page.getByRole("heading", { name: "Agents" })).toBeFocused();
  expect(writes).toBe(1);
});

async function fits(page: Page) {
  const overflow = await page.evaluate(async () => {
    await document.fonts.ready;
    const containers = [document.documentElement, ...document.querySelectorAll("dialog[open]")];
    return containers.some(el => el.scrollWidth > el.clientWidth);
  });
  expect(overflow).toBe(false);
}

test("invite, approve, rotate and permanently disable an identity", async ({ page }) => {
  const profile = page.getByRole("article");
  await expect(profile).toContainText("@jerome/muse");
  await fits(page);
  const open = button(page, "Invite agent");
  await open.press("Enter");
  const input = page.getByLabel("Agent name");
  await expect(input).toBeFocused();
  await input.fill("Bad name");
  await expect(input).toHaveAttribute("aria-invalid", "false");
  await expect(page.getByRole("dialog").getByRole("button", { name: "Invite agent" })).toBeEnabled();
  await input.press("Enter");
  await expect(input).toHaveAttribute("aria-invalid", "true");
  await expect(input).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(open).toBeFocused();

  await invite(page, "nova");
  await expect(profile.getByText("Blocked", { exact: true })).toHaveCount(3);
  await expect(profile.getByRole("switch")).toHaveCount(0);
  await button(page, "Approve agent").press("Enter");
  await expect(page.getByRole("dialog")).toContainText("grants no contacts");
  await confirm(page, "Approve agent", "@jerome/nova");
  await expect(page.getByRole("heading", { name: "Nova" })).toBeFocused();
  await expect(profile.getByRole("switch", { checked: true })).toHaveCount(3);
  await button(page, "Rotate send key").click();
  await confirm(page, "Rotate send key", "@jerome/nova");
  await expect(profile).toContainText("Send key rotated");
  await button(page, "Agent actions").click();
  await button(page, "Disable agent").click();
  await expect(page.getByRole("dialog")).toContainText("Permanently");
  await confirm(page, "Disable agent", "@jerome/nova");
  await expect(profile).toContainText("Permanently disabled");
  await page.reload();
  await row(page, "@jerome/nova").click();
  await expect(profile.getByText("Blocked", { exact: true })).toHaveCount(3);
  await expect(button(page, "Agent actions")).toHaveCount(0);
  await open.click();
  await input.fill("nova");
  await input.press("Tab");
  await expect(page.getByRole("dialog")).toContainText("permanently reserved");
  await button(page, "Cancel").click();
  await button(page, "View all").click();
  await expect(page.getByRole("combobox").locator("option:checked")).toHaveText("Nova");
  await expect(page.getByRole("listitem")).toHaveCount(5);
  await expect(page.locator("time[datetime]")).toHaveCount(5);
  await expect(page.getByRole("list")).not.toContainText("@jerome/muse");
  await page.getByRole("button", { name: /Agent disabled.*@jerome\/nova/ }).click();
  await expect(profile).toContainText("Permanently disabled");
});

test.describe("narrow phone", () => {
  test.use({ viewport: { width: 320, height: 650 }, isMobile: true, hasTouch: true });

  test("filter, drill down, cancel and repeat a key decision, then return to the same row", async ({ page }) => {
    const search = page.getByLabel("Search agents");
    await search.fill("missing");
    await expect(page.getByText("No matching agents.")).toBeVisible();
    await button(page, "Clear search").tap();
    await expect(search).toBeFocused();
    await search.fill("muse");
    const muse = row(page, "@jerome/muse");
    await muse.tap();
    await expect(search).toBeHidden();
    const toggle = page.getByRole("switch", { name: "Listen key" });
    let writes = 0;
    page.on("request", request => { if (request.method() === "POST") writes++; });
    await toggle.press("Space");
    await page.keyboard.press("Escape");
    await expect(toggle).toBeFocused();
    await expect(toggle).toBeChecked();
    expect(writes).toBe(0);
    for (let i = 0; i < 2; i++) {
      await toggle.tap();
      await confirm(page, "Revoke listen key", "@jerome/muse");
      await expect(toggle).not.toBeChecked();
      await expect(page.getByText("2 of 3 on")).toBeVisible();
      await button(page, "Restore listen key").tap();
      await confirm(page, "Restore listen key", "@jerome/muse");
      await expect(toggle).toBeChecked();
    }
    expect(writes).toBe(4);
    await button(page, "Back to agents").tap();
    await expect(muse).toBeFocused();
    await expect(search).toHaveValue("muse");
    await expect(page.getByRole("article")).toBeHidden();
    await fits(page);
    await invite(page, "a".repeat(32));
    await fits(page);
    await button(page, "Approve agent").tap();
    await fits(page);
    await button(page, "Cancel").tap();
    await expect(button(page, "Approve agent")).toBeFocused();
    await button(page, "View all").tap();
    await fits(page);
    await page.getByRole("button", { name: /Invitation claimed/ }).tap();
    await button(page, "Back to agents").tap();
    await fits(page);
    await expect(row(page, "@jerome/" + "a".repeat(32))).toBeFocused();
  });

  test("retrying from a profile restores visible focus after a failed refresh", async ({ page }) => {
    await row(page, "@jerome/deepseek").tap();
    await page.route("**/api/owners/jerome", route => route.abort(), { times: 1 });
    await button(page, "Refresh").tap();
    await expect(button(page, "Retry")).toBeFocused();
    await page.keyboard.press("Enter");
    const heading = page.getByRole("heading", { name: "DeepSeek" });
    await expect(heading).toBeVisible();
    await expect(heading).toBeFocused();
    await expect(heading).toBeInViewport();
  });
});

test("two tabs submit competing decisions and only the first change takes effect", async ({ page, context, demo }) => {
  const other = await context.newPage();
  await other.goto(demo);
  await row(other, "@jerome/deepseek").click();
  await button(other, "Agent actions").click();
  await button(other, "Disable agent").click();

  // Hold one decision in transit so tab focus refresh cannot erase the race.
  const release = Promise.withResolvers<void>();
  await other.route("**/actions", async route => {
    await release.promise;
    await route.continue();
  });
  const pending = other.waitForRequest("**/actions");
  const rejected = other.waitForResponse("**/actions");
  await confirm(other, "Disable agent", "@jerome/deepseek");
  const firstVersion = (await pending).postDataJSON().version;
  await row(page, "@jerome/deepseek").click();
  await button(page, "Approve agent").click();
  const accepted = page.waitForResponse("**/actions");
  await confirm(page, "Approve agent", "@jerome/deepseek");
  const success = await accepted;
  expect(success.request().postDataJSON().version).toBe(firstVersion);
  expect(success.status()).toBe(200);
  release.resolve();
  expect((await rejected).status()).toBe(409);
  await expect(other.getByRole("alert")).toContainText("Another tab");
  await expect(other.getByRole("alert")).toBeFocused();
  await expect(other.getByRole("switch", { checked: true })).toHaveCount(3);
  await expect(other.getByRole("dialog")).toHaveCount(0);
  await button(other, "Refresh").click();
  await expect(other.getByRole("status")).toContainText("refreshed");
  await expect(other.getByRole("article")).toContainText("Agent approved");
  await expect(other.getByRole("article")).not.toContainText("Agent disabled");
});

async function switchOwner(page: Page, owner: string) {
  await page.getByRole("button", { name: /Switch owner/ }).click();
  await button(page, owner).click();
  await expect(page.getByRole("article")).toContainText("@" + owner.toLowerCase() + "/muse");
}

test("switching owners from index.html survives reload", async ({ page, demo }) => {
  await page.goto(demo + "/index.html");
  await switchOwner(page, "Sean");
  expect((await page.reload())?.status()).toBe(200);
  await expect(row(page, "@sean/muse")).toBeVisible();
});

test("an unclaimed invitation shows the address without linking to a missing agent", async ({ page }) => {
  await page.route("**/api/owners/sean", async route => {
    const response = await route.fetch();
    const snapshot = await response.json();
    snapshot.events.push({
      kind: "invited", name: "nova", agentId: "", scope: "",
      sequence: ++snapshot.version, at: new Date().toISOString(),
    });
    await route.fulfill({ response, json: snapshot });
  });
  await switchOwner(page, "Sean");
  await button(page, "Activity").click();
  const latest = page.getByRole("listitem").first();
  await expect(latest).toContainText("Invitation created");
  await expect(latest).toContainText("@sean/nova");
  await expect(latest.getByRole("button")).toHaveCount(0);
});

test("a refresh from an earlier visit cannot clear the new visit’s status", async ({ page }) => {
  const release = Promise.withResolvers<void>();
  await page.route("**/api/owners/jerome", async route => {
    await release.promise;
    await route.continue();
  }, { times: 1 });
  const pending = page.waitForRequest("**/api/owners/jerome");
  await button(page, "Refresh").click();
  await pending;
  await switchOwner(page, "Sean");
  await switchOwner(page, "Jerome");
  await button(page, "Refresh").click();
  const status = page.getByRole("status");
  await expect(status).toContainText("refreshed");
  const finished = page.waitForEvent("requestfinished", req => req.url().endsWith("/jerome"));
  release.resolve();
  await finished;
  await page.evaluate(() => new Promise<void>(resolve => requestAnimationFrame(() => resolve())));
  expect(await status.textContent()).toContain("refreshed");
});

test("pixel avatars distinguish names with the same initial and survive reload", async ({ page }) => {
  const avatar = page.getByRole("article").locator('header span[aria-hidden="true"]');
  await invite(page, "nova");
  const nova = await avatar.screenshot();
  await invite(page, "nora");
  expect(nova.equals(await avatar.screenshot())).toBe(false);
  await page.reload();
  await row(page, "@jerome/nova").click();
  expect(nova.equals(await avatar.screenshot())).toBe(true);
});

test("a late Jerome response cannot replace Sean’s profile, controls, focus or activity", async ({ page }) => {
  const release = Promise.withResolvers<void>();
  const committed = Promise.withResolvers<void>();
  await page.route("**/actions", async route => {
    const response = await route.fetch();
    committed.resolve();
    await release.promise;
    await route.fulfill({ response });
  }, { times: 1 });
  const done = page.waitForEvent("requestfinished", req => req.method() === "POST");
  await page.getByRole("switch", { name: "Read key" }).click();
  await confirm(page, "Revoke read key", "@jerome/muse");
  await committed.promise;
  await expect(button(page, "Invite agent")).toBeDisabled();
  await switchOwner(page, "Sean");
  const search = page.getByLabel("Search agents");
  await search.fill("muse");
  release.resolve();
  await done;
  await expect(search).toBeFocused();
  await expect(page.getByRole("switch", { name: "Read key" })).toBeChecked();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByRole("main")).not.toContainText("@jerome/");
  await button(page, "Activity").click();
  await expect(page.getByRole("list")).toContainText("@sean/muse");
  await expect(page.getByRole("list")).not.toContainText("Read key revoked");
  await expect(page.getByRole("list")).not.toContainText("@jerome/");
  await page.reload();
  await expect(row(page, "@sean/muse")).toBeVisible();
  await switchOwner(page, "Jerome");
  await expect(page.getByRole("switch", { name: "Read key" })).not.toBeChecked();
  await expect(page.getByRole("article")).toContainText("Read key revoked");
});

test("a late reconciliation failure cannot focus another owner’s Retry", async ({ page }) => {
  const release = Promise.withResolvers<void>();
  await page.route("**/actions", route => route.abort());
  await page.route("**/api/owners/jerome", async route => {
    await release.promise;
    await route.abort();
  });
  const reconciling = page.waitForRequest("**/api/owners/jerome");
  await button(page, "Rotate read key").click();
  await confirm(page, "Rotate read key", "@jerome/muse");
  await reconciling;
  await switchOwner(page, "Sean");
  await page.route("**/api/owners/sean", route => route.abort(), { times: 1 });
  const refresh = button(page, "Refresh");
  await refresh.click();
  await expect(button(page, "Retry")).toBeFocused();
  await refresh.focus();
  const failed = page.waitForEvent("requestfailed", req => req.url().endsWith("/jerome"));
  release.resolve();
  await failed;
  await page.evaluate(() => new Promise<void>(resolve => requestAnimationFrame(() => resolve())));
  await expect(refresh).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("article")).toContainText("@sean/muse");
});

test("resuming a tab closes an obsolete approval and returns focus to its agent", async ({ page, context, demo }) => {
  const other = await context.newPage();
  await other.goto(demo);
  for (const tab of [page, other]) {
    await row(tab, "@jerome/deepseek").click();
    await button(tab, "Approve agent").click();
    await expect(tab.getByRole("dialog")).toBeVisible();
  }
  await confirm(other, "Approve agent", "@jerome/deepseek");
  await expect(other.getByRole("switch", { checked: true })).toHaveCount(3);
  // Headless Chromium can keep both tabs visible. Deliver the window resume event explicitly.
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByRole("switch", { checked: true })).toHaveCount(3);
  await expect(page.getByRole("heading", { name: "DeepSeek" })).toBeFocused();
});

test("a failed resume closes an open approval before focusing Retry", async ({ page }) => {
  await row(page, "@jerome/deepseek").click();
  await button(page, "Approve agent").click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.route("**/api/owners/jerome", route => route.abort(), { times: 1 });
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(button(page, "Retry")).toBeFocused();
});
