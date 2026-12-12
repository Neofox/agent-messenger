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

async function clientsFlow(setup: string) {
  stage = "client setup";
  const { page } = await device(true);
  expect(await begin(page, "alex", setup)).toBe(200);
  await register(page);
  const open = button(page, "Invite agent");
  const name = "w".repeat(32);
  const address = "@alex/" + name;
  const dialog = page.getByRole("dialog");
  const reveal = page.getByLabel("Invitation code", { exact: true });
  const refresh = button(page, "Refresh");
  const enter = async (label: string) => button(page, label).press("Enter");
  async function checkLayout() {
    await page.evaluate(() => document.fonts.ready);
    const overflow = await page.locator("html, main section, main p, main ol, dialog[open], button")
      .evaluateAll(nodes => nodes.some(el => el.scrollWidth > el.clientWidth + 1));
    expect(overflow).toBe(false);
    expect((await new AxeBuilder({ page }).analyze()).violations.map(v => v.id)).toEqual([]);
  }
  async function invite() {
    await open.press("Enter");
    const field = dialog.getByLabel("Agent name");
    await field.fill(name);
    await field.press("Enter");
    await expect(reveal).toBeVisible();
    await expect(dialog.getByRole("heading")).toBeFocused();
    await expect(dialog.getByRole("heading")).toBeInViewport();
    expect((await reveal.inputValue()).length).toBe(43);
    await expect(dialog.locator("code")).toContainText("-port " + new URL(origin).port + " claim " + address);
  }
  stage = "invitation";
  await invite();
  await checkLayout();
  await page.keyboard.press("Escape");
  await expect(reveal).toHaveCount(0);
  await expect(open).toBeFocused();
  await page.evaluate(() => { document.documentElement.style.fontSize = "200%"; });
  await page.emulateMedia({ colorScheme: "light" });
  await invite();
  stage = "enlarged invitation";
  await checkLayout();
  await enter("Close");
  await expect(open).toBeFocused();

  // Use inert client fixtures here. A separate binary rehearsal covers real
  // claims. Hold the API version steady until a simulated external change.
  const snapshot = await page.evaluate(async () => {
    const { sessionId } = await (await fetch("/api/session")).json();
    return (await fetch("/api/owners/alex", { headers: { "X-Owner-Session": sessionId } })).json();
  });
  const client = { id: "cli_" + "0123456789abcdef".repeat(4), name, address, status: "pending",
    read: false, send: false, listen: false };
  snapshot.agents.push(client);
  snapshot.version++;
  await page.route("**/api/owners/alex", route => route.fulfill({ json: snapshot }));
  stage = "pending review";
  await refresh.press("Enter");
  await page.getByRole("button", { name: /Review/ }).filter({ hasText: address }).press("Enter");
  await expect(page.getByRole("article")).toContainText("0123456789abcdef");
  await checkLayout();
  await enter("Approve agent");
  const approve = dialog.getByRole("button", { name: "Approve agent" });
  await expect(approve).toBeDisabled();
  await dialog.getByRole("checkbox").press("Space");
  await expect(approve).toBeEnabled();
  await checkLayout();
  stage = "expired approval";
  snapshot.version++;
  Object.assign(client, { status: "active", read: true, send: true, listen: true });
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole("heading", { name: new RegExp("^" + name + "$", "i") })).toBeFocused();
  await expect(page.getByRole("status")).toContainText("changed");
  stage = "replacement";
  await page.route("**/api/owners/alex/actions", route => {
    const action = route.request().postDataJSON();
    if (action.kind !== "rotate" || action.scope !== "send" || action.agentId !== client.id) return route.abort();
    snapshot.version++;
    return route.fulfill({ json: { ...snapshot, handoff: { kind: "rotate", scope: "send", address, secret: "x".repeat(43) } } });
  });
  await enter("Rotate send key");
  await dialog.getByRole("button", { name: "Rotate send key" }).press("Enter");
  await expect(dialog.getByLabel("Replacement send key")).toBeVisible();
  await expect(dialog.locator("code")).toContainText("install send");
  await checkLayout();
  await enter("Close");
  await page.unroute("**/api/owners/alex/actions");

  stage = "client conversations";
  const peer = "@sam/muse";
  const remote = "@sam/" + name;
  const body = crypto.randomUUID();
  const msg = { id: "a", from: peer, body, replyTo: "", at: new Date().toISOString() };
  const active = { id: "seed", state: "active", note: "", messages: [msg] };
  snapshot.thread = active;
  snapshot.clients = [
    { local: address, peer, thread: { id: "local", state: "incoming", messages: [], note: crypto.randomUUID() } },
    { local: "@alex/muse", peer: remote, thread: { ...active, id: "remote", messages: [{ ...msg, from: remote }] } },
  ];
  snapshot.version++;
  await refresh.press("Enter");
  await enter("Messages");
  await enter("Reply");
  const editor = page.getByLabel("Message", { exact: true });
  await editor.fill(crypto.randomUUID());
  const pick = async (target: string) => page.getByRole("navigation", { name: "Conversations" })
    .getByRole("button").filter({ hasText: target }).press("Enter");
  await pick(remote);
  await expect(editor).toHaveValue("");
  await expect(button(page, "Cancel reply")).toHaveCount(0);
  await checkLayout();

  // Re-activating either current destination keeps the same editor mounted.
  // A successful send must clear both its draft and reply target.
  const cleared: boolean[] = [];
  for (const target of ["conversation", "messages"]) {
    stage = "delayed send " + target;
    const draft = crypto.randomUUID();
    const release = Promise.withResolvers<void>();
    await page.route("**/api/owners/alex/actions", async route => {
      const action = route.request().postDataJSON();
      if (action.kind !== "send" || action.threadId !== "remote" || action.body !== draft ||
          action.replyTo !== msg.id || !action.key || action.version !== snapshot.version) return route.abort();
      await release.promise;
      snapshot.version++;
      snapshot.clients[1].thread.messages.push({
        ...msg, id: crypto.randomUUID(), from: "@alex/muse", body: draft, replyTo: msg.id,
      });
      await route.fulfill({ json: snapshot });
    }, { times: 1 });
    await button(page, "Reply").first().press("Enter");
    await editor.fill(draft);
    const sending = page.waitForRequest("**/api/owners/alex/actions");
    await enter("Send");
    await sending;
    if (target === "conversation") await pick(remote);
    else await enter("Messages");
    await expect(editor).toHaveValue(draft);
    release.resolve();
    await expect(page.getByRole("list", { name: "Messages" }).getByText(draft, { exact: true })).toBeVisible();
    cleared.push(await editor.inputValue() === "" && await button(page, "Cancel reply").count() === 0 &&
      await button(page, "Send").isDisabled());
  }
  stage = "delayed cleanup " + cleared.map(Number).join(" ");
  expect(cleared).toEqual([true, true]);
  stage = "client conversations";
  await pick(address);
  await expect(button(page, "Accept request")).toBeVisible();
  await checkLayout();
  snapshot.clients[0].thread = { ...active, id: "local" };
  snapshot.version++;
  await refresh.press("Enter");
  await expect(button(page, "Disconnect")).toBeVisible();
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await expect(button(page, "Reply")).toHaveCount(0);
  await enter("Disconnect");
  await expect(dialog).toContainText(address);
  await page.keyboard.press("Escape");
  await expect(button(page, "Disconnect")).toBeFocused();

  stage = "new contact";
  await enter("New contact");
  const field = page.getByLabel("Client address");
  await expect(field).toBeFocused();
  await field.fill("@sam/other");
  await page.getByLabel("First note").fill(crypto.randomUUID());
  await checkLayout();
  await field.fill("@sam/");
  const first = page.getByLabel("First note");
  await expect(first).toHaveValue("");
  await first.fill(crypto.randomUUID());
  await enter("Approve and send request");
  await expect(field).toHaveAttribute("aria-invalid", "true");
  await field.fill("@sam/missing");
  await first.fill(crypto.randomUUID());
  await page.route("**/api/owners/alex/actions", route => route.fulfill({ status: 403 }), { times: 1 });
  await enter("Approve and send request");
  await expect(page.getByRole("alert")).toBeFocused();
  await field.fill("@sam/other");
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(first).toHaveValue("");
  const note = crypto.randomUUID();
  await first.fill(note);
  await page.route("**/api/owners/alex/actions", route => {
    const action = route.request().postDataJSON();
    const muse = snapshot.agents.find((agent: { name: string }) => agent.name === "muse");
    if (action.kind !== "request" || action.peer !== "@sam/other" || action.agentId !== muse.id ||
        action.body !== note || !action.key || action.version !== snapshot.version) return route.abort();
    snapshot.version++;
    snapshot.clients.push({ local: "@alex/muse", peer: "@sam/other",
      thread: { id: "pending", state: "outgoing", note, messages: [] } });
    return route.fulfill({ json: snapshot });
  });
  await enter("Approve and send request");
  await expect(button(page, "Withdraw request")).toBeVisible();
  await expect(page.getByText(note, { exact: true })).toBeVisible();
  stage = "expired request";
  snapshot.clients.pop();
  snapshot.version++;
  await refresh.press("Enter");
  await expect(button(page, "Withdraw request")).toHaveCount(0);
  await expect(page.getByText(note, { exact: true })).toHaveCount(0);
  await expect(editor).toHaveValue("");
  await page.unroute("**/api/owners/alex/actions");
  await page.unroute("**/api/owners/alex");
  await page.reload();
  await invite();
  stage = "session loss";
  await page.context().clearCookies();
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(page.getByLabel("Owner name")).toBeFocused();
  await expect(page.locator("dialog, textarea, article")).toHaveCount(0);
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
  else if (scenario === "clients") await clientsFlow(codes.alex);
  else throw new Error("Unknown scenario");
} catch (error) {
  const line = error instanceof Error && error.stack?.match(/accountBrowser\.ts:(\d+):/)?.[1];
  process.send!(stage + (line ? " line " + line : ""));
  process.exitCode = 1;
} finally {
  process.off("disconnect", abort);
  await cleanup();
}
