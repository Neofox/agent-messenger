import { expect } from "@playwright/test";
import { test } from "./demo";

test("confirmation names the target and defaults to Cancel without writing", async ({ page, demo }) => {
  await page.goto(demo);
  let writes = 0;
  page.on("request", request => { if (request.method() === "POST") writes++; });
  const toggle = page.getByRole("switch", { name: "Read key" });
  await toggle.press("Space");
  const dialog = page.getByRole("dialog", { name: "Revoke read key?" });
  await expect(dialog).toHaveAccessibleDescription(/@jerome\/muse.*stop working immediately/);
  await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(toggle).toBeFocused();
  await expect(toggle).toBeChecked();
  expect(writes).toBe(0);
});

test("invite validates on commit and sends one corrected name", async ({ page, demo }) => {
  await page.goto(demo);
  const names: string[] = [];
  page.on("request", request => {
    if (request.method() === "POST") names.push(request.postDataJSON().name);
  });
  const open = page.getByRole("button", { name: "Invite agent" });
  await expect(open).toBeEnabled();
  await open.press("Enter");
  const dialog = page.getByRole("dialog");
  const input = dialog.getByLabel("Agent name");
  await expect(input).toHaveAccessibleDescription(/1–32 lowercase letters/);
  await expect(input).toHaveJSProperty("required", true);
  await input.press("Enter");
  await expect(input).toHaveAttribute("aria-invalid", "true");
  await expect(input).toBeFocused();

  const long = "a".repeat(33);
  await input.fill(long);
  await expect(input).toHaveValue(long);
  expect(await input.evaluate((el: HTMLInputElement) => el.validity.patternMismatch)).toBe(true);
  await input.press("Enter");
  await expect(input).toHaveAttribute("aria-invalid", "true");
  await input.fill("muse");
  await expect(dialog.getByText("@jerome/muse")).toBeVisible();
  await expect(dialog.locator("[aria-live]")).not.toContainText("@jerome/muse");
  await expect(dialog).not.toContainText("already in use");
  await input.press("Tab");
  await expect(input).toHaveAccessibleDescription(/already in use/);
  await dialog.getByRole("button", { name: "Invite agent" }).click();
  await expect(input).toBeFocused();
  expect(names).toEqual([]);

  const valid = "a_1-" + "b".repeat(28);
  await input.fill(valid);
  await expect(input).toHaveAttribute("aria-invalid", "false");
  await expect(input).not.toHaveAccessibleDescription(/already in use/);
  await input.press("Enter");
  await expect(page.getByRole("article")).toContainText("@jerome/" + valid);
  expect(names).toEqual([valid]);
});

test("invite can be cancelled with one click while leaving an invalid field", async ({ page, demo }) => {
  await page.setViewportSize({ width: 320, height: 650 });
  await page.goto(demo);
  const open = page.getByRole("button", { name: "Invite agent" });
  await open.click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Agent name").fill("muse");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(open).toBeFocused();
});
