import AxeBuilder from "@axe-core/playwright";
import { expect, type Page } from "@playwright/test";
import { test } from "./demo";

async function checkView(page: Page) {
  await page.evaluate(() => document.fonts.ready);
  const { violations } = await new AxeBuilder({ page }).analyze();
  expect(violations.map(({ id, nodes }) => [id, nodes.map(n => n.target)])).toEqual([]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
}

test("keyboard users can bypass navigation and distinguish the two views", async ({ page, demo }) => {
  await page.goto(demo);
  await expect(page.getByRole("article")).toBeVisible();
  await page.keyboard.press("Tab");
  await expect(page.getByRole("link", { name: "Skip to content" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("main")).toBeFocused();
  // A fragment entry would allow Back to restore a previous owner's URL.
  expect(page.url()).toBe(demo + "/");
  await expect(page).toHaveTitle(/Agents.*Jerome/);
  await checkView(page);
  await page.getByRole("button", { name: "Activity", exact: true }).click();
  await expect(page).toHaveTitle(/Activity.*Jerome/);
  await checkView(page);
});

test.describe("phone accessibility", () => {
  test.use({ viewport: { width: 320, height: 680 }, hasTouch: true, isMobile: true });

  async function checkTargets(page: Page) {
    const small = await page.locator("button:visible, input:visible, select:visible").evaluateAll(els =>
      els.filter(el => {
        const box = el.getBoundingClientRect();
        return box.width < 44 || box.height < 44;
      }).map(el => el.getAttribute("aria-label") || el.textContent));
    expect(small).toEqual([]);
  }

  test("roster, permissions, and confirmation meet touch and accessibility checks", async ({ page, demo }) => {
    await page.goto(demo);
    const muse = page.getByRole("button", { name: /@jerome\/muse/ });
    await expect(muse).toBeVisible();
    await checkTargets(page);
    await checkView(page);
    await muse.tap();
    await expect(page.getByRole("heading", { level: 1 })).toHaveCount(1);
    await checkTargets(page);
    await checkView(page);
    await page.getByRole("switch", { name: "Read key" }).tap();
    await checkTargets(page);
    await checkView(page);
  });

  test("large text reflows without hiding actions in the dark theme", async ({ page, demo }) => {
    await page.emulateMedia({ colorScheme: "dark" });
    await page.goto(demo);
    await expect(page.getByRole("complementary")).toBeVisible();
    const heading = page.getByRole("heading", { level: 1 });
    const original = await heading.evaluate(el => parseFloat(getComputedStyle(el).fontSize));
    await page.evaluate(() => { document.documentElement.style.fontSize = "200%"; });
    await expect(heading).toHaveCSS("font-size", `${2 * original}px`);
    await checkView(page);
    await page.getByRole("button", { name: /@jerome\/muse/ }).tap();
    await checkView(page);
    await page.getByRole("button", { name: "Rotate read key" }).tap();
    await checkView(page);
    await page.getByRole("button", { name: "Cancel" }).tap();
    await page.getByRole("button", { name: "Activity", exact: true }).tap();
    await checkView(page);
  });
});

test("manual feedback leaves the roster in place", async ({ page, demo }) => {
  await page.goto(demo);
  const roster = page.getByRole("complementary");
  await expect(roster).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
  const before = await roster.boundingBox();
  await page.getByRole("button", { name: "Refresh" }).click();
  await expect(page.getByRole("status")).toContainText("refreshed");
  expect((await roster.boundingBox())?.y).toBe(before?.y);
});

test("a delayed invite updates activity without taking the user back to the profile", async ({ page, demo }) => {
  await page.goto(demo);
  const release = Promise.withResolvers<void>();
  await page.route("**/actions", async route => {
    const response = await route.fetch();
    await release.promise;
    await route.fulfill({ response });
  });
  await page.getByRole("button", { name: "Invite agent" }).click();
  const input = page.getByLabel("Agent name");
  await input.fill("nova");
  const started = page.waitForRequest("**/actions");
  await input.press("Enter");
  await started;
  try {
    await expect(page.getByRole("progressbar", { name: "Saving changes" })).toBeVisible();
    await page.getByRole("button", { name: "Activity", exact: true }).click();
    await page.getByRole("combobox").focus();
  } finally {
    release.resolve();
  }
  await expect(page.getByRole("list")).toContainText("@jerome/nova");
  await expect(page.getByRole("progressbar")).toHaveCount(0);
  await expect(page.getByRole("combobox")).toBeFocused();
});
