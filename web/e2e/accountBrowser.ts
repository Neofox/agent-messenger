// Run as a child of accounts.spec.ts. Only post fixed stage names and source
// line numbers. Browser errors can contain input values and full page text.
import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import AxeBuilder from "@axe-core/playwright";
import { chromium, expect, type Page } from "@playwright/test";

const [, , binary, scenario] = process.argv;
const browser = await chromium.launch({ executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH });
const dir = mkdtempSync(join(tmpdir(), "owner-browser-"));
let stage = "startup";
let origin = "";
let stop = async () => {};

async function start() {
  const port = origin ? new URL(origin).port : "0";
  const child = spawn(binary, ["-data", dir, "-port", port], { stdio: ["ignore", "pipe", "ignore"] });
  const closed = once(child, "close");
  const lines = createInterface({ input: child.stdout });
  const input = lines[Symbol.asyncIterator]();
  stop = async () => {
    child.kill("SIGTERM");
    const [code] = await closed;
    expect(code).toBe(0);
    expect((await input.next()).done).toBe(true);
  };
  const first = (await input.next()).value ?? "";
  expect(first).toMatch(/^http:\/\/localhost:\d+$/);
  if (origin) {
    expect(first).toBe(origin);
    return;
  }
  origin = first;
  async function setup(owner: string) {
    const line = (await input.next()).value ?? "";
    const match = new RegExp("^Setup " + owner + " ([a-zA-Z0-9_-]{43})$").exec(line);
    if (!match) throw new Error("Missing setup code");
    return match[1];
  }
  return { alex: await setup("alex"), sam: await setup("sam") };
}

async function restart() {
  await stop();
  await start();
}

async function device(phone = false) {
  const context = await browser.newContext(phone ? {
    viewport: { width: 320, height: 680 }, isMobile: true, hasTouch: true, colorScheme: "dark",
  } : {});
  context.setDefaultTimeout(5000);
  const page = await context.newPage();
  const cdp = await context.newCDPSession(page);
  await cdp.send("WebAuthn.enable");
  const { authenticatorId } = await cdp.send("WebAuthn.addVirtualAuthenticator", { options: {
    protocol: "ctap2", transport: "internal", hasResidentKey: true, hasUserVerification: true,
    isUserVerified: true, automaticPresenceSimulation: true,
  } });
  await page.goto(origin);
  await expect(page.getByLabel("Owner name")).toBeFocused();
  return { page, cdp, authenticatorId };
}

const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true });

async function begin(page: Page, owner: string, code: string, recover = false) {
  await button(page, recover ? "Recover account" : "Set up a passkey").press("Enter");
  await page.getByLabel("Owner name").fill(owner);
  await page.keyboard.press("Tab");
  const input = page.getByLabel(recover ? "Recovery code" : "Setup code", { exact: true });
  await expect(input).toBeFocused();
  await input.fill(code);
  const response = page.waitForResponse("**/api/auth/begin");
  await page.keyboard.press("Enter");
  return (await response).status();
}

async function save(page: Page) {
  const code = page.getByLabel("New recovery code");
  await expect(code).toBeVisible();
  const value = await code.inputValue();
  expect(value).toMatch(/^[a-zA-Z0-9_-]{43}$/);
  await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(code).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(page.getByRole("checkbox")).toBeFocused();
  await page.keyboard.press("Space");
  await page.keyboard.press("Tab");
  return value;
}

async function register(page: Page, recover = false) {
  const code = await save(page);
  await expect(button(page, recover ? "Replace passkey" : "Create passkey")).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(button(page, "Sign out")).toBeVisible();
  return code;
}

async function restartFlow(codes: { alex: string; sam: string }) {
  const { page: alex } = await device();
  stage = "owner isolation";
  expect(await alex.evaluate(async () => (await fetch("/api/owners/alex")).status)).toBe(401);
  await alex.context().clearCookies();
  expect(await begin(alex, "alex", codes.alex)).toBe(428);
  await expect(alex.getByRole("alert")).toContainText("secure cookies");
  await alex.reload();
  await denied(alex, codes.sam, false);

  stage = "alex setup";
  expect(await begin(alex, "alex", codes.alex)).toBe(200);
  await register(alex);
  await alex.goto(origin + "/?owner=sam");
  await expect(alex.getByRole("article")).toContainText("@alex/muse");
  await expect(alex.getByRole("button", { name: /Switch owner/ })).toHaveCount(0);
  expect(await alex.evaluate(async () => {
    const { sessionId } = await (await fetch("/api/session")).json();
    const headers = { "X-Owner-Session": sessionId };
    return (await fetch("/api/owners/sam", { headers })).status;
  })).toBe(403);

  stage = "phone setup";
  const { page: sam } = await device(true);
  expect(await begin(sam, "sam", codes.sam)).toBe(200);
  await expect(sam.getByLabel("New recovery code")).toBeVisible();
  await sam.evaluate(() => document.fonts.ready);
  expect(await sam.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect((await new AxeBuilder({ page: sam }).analyze()).violations.map(v => v.id)).toEqual([]);
  await register(sam);

  stage = "revoke and send request";
  const read = alex.getByRole("switch", { name: "Read key" });
  await read.click();
  await button(alex, "Revoke read key").click();
  await expect(read).not.toBeChecked();
  await button(alex, "Messages").click();
  const note = crypto.randomUUID();
  await alex.getByLabel("First note").fill(note);
  stage = "lost send response";
  let writes = 0;
  await alex.route("**/api/owners/alex/actions", async route => {
    writes++;
    expect((await route.fetch({ maxRetries: 0 })).status()).toBe(200);
    await route.abort();
  });
  await button(alex, "Approve and send request").click();
  await expect(alex.getByRole("alert")).toContainText("Messages");
  await expect(alex.locator("textarea, article")).toHaveCount(0);
  await button(alex, "Retry").click();
  await button(alex, "Messages").click();
  expect(writes).toBe(1);
  await expect(button(alex, "Withdraw request")).toBeVisible();

  stage = "pending restart";
  await restart();
  await sam.reload();
  await button(sam, "Messages").tap();
  await expect(sam.getByText(note, { exact: true })).toBeVisible();
  await button(sam, "Accept request").tap();
  const reply = crypto.randomUUID();
  await sam.getByLabel("Message", { exact: true }).fill(reply);
  await button(sam, "Send").tap();
  await expect(sam.getByRole("listitem")).toHaveCount(2);

  stage = "active restart";
  await restart();
  await alex.reload();
  await expect(read).toBeVisible();
  await expect(read).not.toBeChecked();
  await expect(alex.getByRole("switch", { name: "Send key" })).toBeChecked();
  await button(alex, "Messages").click();
  await expect(alex.getByRole("listitem").locator("p")).toHaveText([note, reply]);
}

async function logout(page: Page) {
  await button(page, "Sign out").click();
  await expect(page.getByLabel("Owner name")).toBeFocused();
  await page.reload();
  await expect(page.getByLabel("Owner name")).toBeFocused();
}

async function login(page: Page) {
  await page.getByLabel("Owner name").fill("alex");
  await button(page, "Sign in with passkey").press("Enter");
  await expect(page.getByRole("article")).toContainText("@alex/muse");
}

async function denied(page: Page, code: string, recover = true) {
  expect(await begin(page, "alex", code, recover)).toBe(401);
  await expect(page.getByRole("alert")).toBeFocused();
  await button(page, "Cancel").click();
}

async function recoveryFlow(setup: string) {
  const { page: original } = await device();
  stage = "setup and logout";
  expect(await begin(original, "alex", setup)).toBe(200);
  const recovery = await register(original);
  await logout(original);
  await denied(original, setup, false);

  stage = "cancel recovery";
  const { page: replacement, cdp, authenticatorId } = await device();
  await cdp.send("WebAuthn.setAutomaticPresenceSimulation", { authenticatorId, enabled: false });
  expect(await begin(replacement, "alex", recovery, true)).toBe(200);
  const provisional = await save(replacement);
  await replacement.keyboard.press("Enter");
  await expect(replacement.getByRole("status")).toContainText("Waiting for your passkey");
  await button(replacement, "Cancel").click();
  await expect(replacement.getByLabel("Owner name")).toBeFocused();
  await expect(replacement.getByLabel("New recovery code")).toHaveCount(0);
  await denied(replacement, provisional);

  stage = "original login after cancel";
  await login(original);
  const session = await original.evaluate(async () => (await (await fetch("/api/session")).json()).sessionId);
  await button(original, "Invite agent").click();
  await expect(original.getByRole("dialog")).toBeVisible();

  stage = "replace credential";
  await cdp.send("WebAuthn.setAutomaticPresenceSimulation", { authenticatorId, enabled: true });
  expect(await begin(replacement, "alex", recovery, true)).toBe(200);
  const next = await register(replacement, true);
  expect(next).not.toBe(recovery);

  stage = "stale session";
  expect(await original.evaluate(async id => (await fetch("/api/owners/alex", {
    headers: { "X-Owner-Session": id },
  })).status, session)).toBe(401);
  await original.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(original.getByLabel("Owner name")).toBeFocused();
  await expect(original.locator("dialog, article")).toHaveCount(0);
  await denied(original, recovery);

  stage = "old credential denial";
  // Obtain a real signature from the old resident key. Let Chromium discover
  // it so we exercise Go verification even though the new allow-list omits it.
  expect(await original.evaluate(async () => {
    const post = (path: string, body: object, flowId?: string) => fetch("/api/auth/" + path, {
      method: "POST", body: JSON.stringify(body),
      headers: { "Content-Type": "application/json", ...(flowId && { "X-Owner-Flow": flowId }) },
    });
    const challenge = await post("begin", { kind: "login", owner: "alex" });
    const options = await challenge.json();
    const publicKey = PublicKeyCredential.parseRequestOptionsFromJSON(options.publicKey);
    const assertion = await navigator.credentials.get({ publicKey: { ...publicKey, allowCredentials: [] } });
    if (!(assertion instanceof PublicKeyCredential)) throw new Error("Missing assertion");
    return (await post("finish", assertion.toJSON(), options.flowId)).status;
  })).toBe(401);
  await original.reload();
  await expect(original.getByLabel("Owner name")).toBeFocused();

  stage = "new passkey login";
  await logout(replacement);
  await login(replacement);
  expect(await begin(original, "alex", next, true)).toBe(200);
  await button(original, "Cancel").click();
}

async function cleanup() {
  try {
    await stop();
  } finally {
    rmSync(dir, { recursive: true, force: true });
    await browser.close();
  }
}

async function abort() {
  await cleanup().finally(() => process.exit(1));
}
process.once("SIGTERM", abort);
process.once("disconnect", abort);

try {
  const codes = await start();
  if (!codes) throw new Error("Missing first launch");
  if (scenario === "restart") await restartFlow(codes);
  else if (scenario === "recovery") await recoveryFlow(codes.alex);
  else throw new Error("Unknown scenario");
} catch (error) {
  const line = error instanceof Error && error.stack?.match(/accountBrowser\.ts:(\d+):/)?.[1];
  process.send!(stage + (line ? " line " + line : ""));
  process.exitCode = 1;
} finally {
  process.off("disconnect", abort);
  await cleanup();
}
