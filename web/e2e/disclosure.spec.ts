import { expect } from "@playwright/test";
import { test } from "./demo";

for (const native of [true, false]) {
  test(`disclosures dismiss and restore focus with ${native ? "native popovers" : "the fallback"}`, async ({ page, demo }) => {
    if (!native) await page.addInitScript(() => { Reflect.deleteProperty(HTMLElement.prototype, "popover"); });
    await page.goto(demo);
    const owner = page.getByRole("button", { name: /Switch owner/ });
    const actions = page.getByRole("button", { name: "Agent actions" });
    const disable = page.getByRole("button", { name: "Disable agent", exact: true });
    await expect(actions).toBeEnabled();

    await owner.click();
    await expect(owner).toHaveAttribute("aria-expanded", "true");
    await expect(page.locator("[popover]:popover-open")).toHaveCount(native ? 1 : 0);
    await page.getByRole("heading", { name: "Agents", exact: true }).click();
    await expect(owner).toHaveAttribute("aria-expanded", "false");

    await actions.press("Enter");
    await page.keyboard.press("Tab");
    await expect(disable).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(actions).toBeFocused();
    await expect(disable).toBeHidden();

    await actions.press("Space");
    await page.keyboard.press("Tab");
    await page.keyboard.press("Tab");
    await expect(actions).toHaveAttribute("aria-expanded", "false");
    await expect(page.getByRole("button", { name: "Rotate read key" })).toBeFocused();

    await actions.click();
    await disable.click();
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(actions).toBeFocused();
    await expect(actions).toHaveAttribute("aria-expanded", "false");
  });
}

test("refresh closes open agent actions while changes are unavailable", async ({ page, demo }) => {
  await page.goto(demo);
  const actions = page.getByRole("button", { name: "Agent actions" });
  await actions.click();
  await expect(actions).toHaveAttribute("aria-expanded", "true");
  const release = Promise.withResolvers<void>();
  await page.route("**/api/owners/jerome", async route => {
    await release.promise;
    await route.continue();
  });
  try {
    await page.evaluate(() => window.dispatchEvent(new Event("focus")));
    await expect(actions).toBeDisabled();
    await expect(actions).toHaveAttribute("aria-expanded", "false");
  } finally {
    release.resolve();
  }
  await expect(actions).toBeEnabled();
});
