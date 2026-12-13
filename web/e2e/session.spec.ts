import AxeBuilder from "@axe-core/playwright";
import { expect } from "@playwright/test";
import { test } from "./demo";

// Drive session failures independently of an authenticator. All fixtures here
// are deliberately inert, including the pre-registration response.
const signedIn = { mode: "accounts", owner: "alex", sessionId: "first" };
const anonymous = { mode: "accounts", owner: "", sessionId: "" };

test("a replaced session closes a private dialog and requires explicit review", async ({ page, demo }) => {
  let sessionId = "first";
  await page.route("**/api/session", route => route.fulfill({ json: { ...signedIn, sessionId } }));
  await page.goto(demo + "/?owner=sam");
  await expect(page.getByRole("article")).toContainText("@alex/muse");
  await expect(page.getByRole("button", { name: /Switch owner/ })).toHaveCount(0);
  await page.getByRole("button", { name: "Invite agent" }).click();
  await page.getByLabel("Agent name").fill("pending");
  sessionId = "changed";
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByRole("article")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Retry" })).toBeFocused();
  await page.keyboard.press("Enter");
  await page.getByRole("button", { name: "Invite agent" }).click();
  await expect(page.getByLabel("Agent name")).toHaveValue("");
});

test("a failed visible check clears the decision even on return to the same session", async ({ page, demo }) => {
  await page.clock.install();
  let offline = false;
  await page.route("**/api/session", route => offline ? route.abort() : route.fulfill({ json: signedIn }));
  await page.goto(demo);
  await page.getByRole("switch", { name: "Send key" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  offline = true;
  await page.clock.fastForward(30000);
  await expect(page.locator("dialog, article")).toHaveCount(0);
  offline = false;
  await page.getByRole("button", { name: "Retry" }).click();
  await expect(page.getByRole("switch", { name: "Send key" })).toBeChecked();
  await expect(page.getByRole("dialog")).toHaveCount(0);
});

test("persistent owners can only inspect and administer conversations", async ({ page, demo }) => {
  await page.route("**/api/session", route => route.fulfill({ json: signedIn }));
  await page.goto(demo);
  await page.getByRole("button", { name: "Messages", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
  await expect(page.getByRole("button", { name: /New contact|Send|Reply/i })).toHaveCount(0);
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await expect(page.getByText(/agent -profile FILE -port [0-9]+ start/)).toBeVisible();
});

test("a lost decision response stays visible through sign-in checks without replay", async ({ page, demo }) => {
  let session = signedIn;
  let writes = 0;
  await page.route("**/api/session", route => route.fulfill({ json: session }));
  await page.route("**/api/owners/alex/actions", async route => {
    writes++;
    expect((await route.fetch({ maxRetries: 0 })).status()).toBe(200);
    await route.abort();
  });
  await page.goto(demo);
  const send = page.getByRole("switch", { name: "Send key" });
  const retry = page.getByRole("button", { name: "Retry" });
  await send.click();
  await page.getByRole("button", { name: "Revoke send key" }).click();
  await expect(page.getByRole("alert")).toContainText("Check Activity in the original account");
  session = anonymous;
  await retry.click();
  await expect(page.getByRole("status")).toContainText("Messages or Activity");
  await page.route("**/api/session", route => route.abort(), { times: 1 });
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(page.getByRole("alert")).toContainText("Messages or Activity");
  session = signedIn;
  await retry.click();
  await expect(send).not.toBeChecked();
  expect(writes).toBe(1);
});

test("missing secure cookie clears the recovery code and focuses browser guidance", async ({ page, demo }) => {
  await page.setViewportSize({ width: 320, height: 680 });
  await page.route("**/api/session", route => route.fulfill({ json: anonymous }));
  await page.route("**/api/auth/begin", route => route.fulfill({ status: 428 }));
  await page.goto(demo);
  await page.getByRole("button", { name: "Recover account" }).click();
  await page.getByLabel("Owner name").fill("alex");
  const code = page.getByLabel("Recovery code", { exact: true });
  await code.fill("fixture");
  await code.press("Enter");
  const alert = page.getByRole("alert");
  await expect(alert).toBeFocused();
  await expect(alert).toContainText(/secure localhost cookie.*Chromium/i);
  await expect(code).toHaveValue("");
  await expect(page.getByLabel("New recovery code")).toHaveCount(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test("keyboard recovery on a narrow screen can cancel without creating a passkey", async ({ page, demo }) => {
  await page.setViewportSize({ width: 320, height: 680 });
  await page.emulateMedia({ colorScheme: "dark" });
  await page.route("**/api/session", route => route.fulfill({ json: anonymous }));
  await page.route("**/api/auth/begin", route => route.fulfill({ json: {
    flowId: "attempt", publicKey: { timeout: 300000, challenge: "AQI", rp: { name: "Test" }, user: { name: "alex", displayName: "alex", id: "AwQ" },
      pubKeyCredParams: [{ type: "public-key", alg: -7 }] },
    recoveryCode: "sample".repeat(8),
  } }));
  await page.goto(demo);
  await page.getByRole("button", { name: "Recover account" }).click();
  await page.getByLabel("Owner name").fill("alex");
  await page.getByLabel("Recovery code", { exact: true }).fill("fixture");
  await page.keyboard.press("Enter");
  const code = page.getByLabel("New recovery code", { exact: true });
  await expect(code).toBeVisible();
  await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  const { violations } = await new AxeBuilder({ page }).analyze();
  expect(violations.map(v => v.id)).toEqual([]);
  await page.getByRole("button", { name: "Cancel" }).press("Enter");
  await expect(code).toHaveCount(0);
  await expect(page.getByLabel("Owner name")).toBeFocused();
});

test("resuming conceals both workspace and modal while verification is delayed", async ({ page, demo }) => {
  const delayed = Promise.withResolvers<void>();
  let resume = false;
  await page.route("**/api/session", async route => {
    if (resume) await delayed.promise;
    await route.fulfill({ json: resume ? anonymous : signedIn });
  });
  await page.goto(demo);
  await page.getByRole("button", { name: "Invite agent" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  resume = true;
  const started = page.waitForRequest("**/api/session");
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await started;
  try {
    expect(await page.locator("dialog").isVisible()).toBe(false);
    expect(await page.locator("article").isVisible()).toBe(false);
  } finally {
    delayed.resolve();
  }
  await expect(page.getByLabel("Owner name")).toBeFocused();
  await expect(page.locator("dialog, article")).toHaveCount(0);
});

test("suspended recovery cannot reveal a code until the session is rechecked", async ({ page, demo }) => {
  const delayed = Promise.withResolvers<void>();
  let offline = false;
  await page.route("**/api/session", async route => {
    if (!offline) return route.fulfill({ json: anonymous });
    await delayed.promise;
    await route.abort();
  });
  await page.goto(demo);
  await page.getByRole("button", { name: "Recover account" }).click();
  const code = page.getByLabel("Recovery code", { exact: true });
  await code.fill("fixture");
  await page.getByRole("button", { name: "Show code" }).click();
  offline = true;
  const started = page.waitForRequest("**/api/session");
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await started;
  try {
    expect(await code.isVisible()).toBe(false);
  } finally {
    delayed.resolve();
  }
  await expect(page.getByRole("button", { name: "Retry" })).toBeFocused();
  await expect(code).toHaveCount(0);
});

test("the zoomed sign-in label fits the button on a narrow phone", async ({ page, demo }) => {
  await page.setViewportSize({ width: 1280, height: 810 });
  await page.route("**/api/session", route => route.fulfill({ json: anonymous }));
  await page.goto(demo);
  const submit = page.getByRole("button", { name: "Sign in with passkey" });
  await expect(submit).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
  await page.evaluate(() => { document.documentElement.style.fontSize = "200%"; });
  await expect(submit).toBeVisible();
  await page.emulateMedia({ colorScheme: "light", reducedMotion: "reduce", forcedColors: "none" });
  await page.setViewportSize({ width: 320, height: 640 });
  await page.evaluate(() => document.fonts.ready);
  expect(await submit.evaluate(el => {
    const box = el.getBoundingClientRect();
    const range = document.createRange();
    range.selectNodeContents(el);
    const label = range.getBoundingClientRect();
    return box.top <= label.top && label.bottom <= box.bottom &&
      box.left <= label.left && label.right <= box.right;
  })).toBe(true);
});
