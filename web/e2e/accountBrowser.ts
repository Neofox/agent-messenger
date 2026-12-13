// Run as a child of accounts.spec.ts. Only post fixed stage names and source
// line numbers. Browser errors can contain input values and full page text.
import { spawn, spawnSync } from "node:child_process";
import { once } from "node:events";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import AxeBuilder from "@axe-core/playwright";
import { chromium, expect, type Page } from "@playwright/test";

const [, , binary, scenario, agent] = process.argv;
const browser = await chromium.launch({ executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH });
const dir = mkdtempSync(join(tmpdir(), "owner-browser-"));
const profiles = mkdtempSync(join(tmpdir(), "terminal-browser-"));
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
  await expect(alex.getByRole("alert")).toContainText("secure localhost cookie");
  await expect(alex.getByLabel("Setup code", { exact: true })).toHaveValue("");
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
  stage = "session check during send";
  let writes = 0;
  const committed = Promise.withResolvers<number>();
  const release = Promise.withResolvers<void>();
  await alex.route("**/api/owners/alex/actions", async route => {
    writes++;
    committed.resolve((await route.fetch({ maxRetries: 0 })).status());
    await release.promise;
    await route.abort();
  });
  try {
    await button(alex, "Approve and send request").click();
    expect(await committed.promise).toBe(200);
    await alex.route("**/api/session", route => route.abort(), { times: 1 });
    await alex.evaluate(() => window.dispatchEvent(new Event("focus")));
    await expect(alex.getByRole("alert")).toContainText(/Retry only checks your session.*Messages/);
    await expect(button(alex, "Retry")).toBeFocused();
    await expect(alex.locator("textarea, article")).toHaveCount(0);
  } finally {
    release.resolve();
  }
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

async function accessibleLayout(page: Page) {
  await page.evaluate(() => document.fonts.ready);
  const overflow = await page.locator("html, main section, main p, main ol, dialog[open], button")
    .evaluateAll(nodes => nodes.some(el => el.scrollWidth > el.clientWidth + 1));
  expect(overflow).toBe(false);
  expect((await new AxeBuilder({ page }).analyze()).violations.map(v => v.id)).toEqual([]);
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
  const checkLayout = () => accessibleLayout(page);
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
  await expect(dialog.getByText(/keep .*profile.*status.*refresh Agents in another tab.*new filename/i)).toBeVisible();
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
  const dismissal = /dismiss.*without.*fetch/i;
  await expect(page.getByRole("article").getByText(dismissal)).toHaveCount(0);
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
  stage = "terminal listen";
  const profile = page.getByRole("article");
  const polling = /no notifications.*inbox.*read key/i;
  await expect(profile.getByText(polling)).toBeVisible();
  await expect(profile.getByRole("switch", { name: "Listen key" })).toHaveAccessibleDescription(polling);
  await expect(profile.getByText("Receive notifications")).toHaveCount(0);
  stage = "terminal read";
  await expect(profile.getByText(dismissal)).toBeVisible();
  await expect(profile.getByRole("switch", { name: "Read key" })).toHaveAccessibleDescription(dismissal);
  await expect(button(page, "Rotate read key")).toHaveAccessibleDescription(dismissal);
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
  await expect(dialog.getByText(/original encrypted profile/i)).toBeVisible();
  await expect(dialog.getByText(/new filename/i)).toHaveCount(0);
  await checkLayout();
  await enter("Close");
  await page.unroute("**/api/owners/alex/actions");

  stage = "client conversations";
  const peer = "@sam/muse";
  const remote = "@sam/" + name;
  const body = crypto.randomUUID();
  const msg = { id: "a", from: peer, body, replyTo: "", at: new Date().toISOString() };
  const active = { id: "seed", state: "active", note: "", messages: [msg], ownerUnread: 1, agentUnread: 0 };
  snapshot.thread = active;
  snapshot.clients = [
    { local: address, peer, thread: { id: "local", state: "incoming", messages: [], note: crypto.randomUUID(), ownerUnread: 0, agentUnread: 0 } },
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
  snapshot.clients[0].thread = { ...active, id: "local", agentUnread: 1 };
  snapshot.version++;
  await refresh.press("Enter");
  await expect(button(page, "Disconnect")).toBeVisible();
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await expect(button(page, "Reply")).toHaveCount(0);
  await enter("Disconnect");
  await expect(dialog).toContainText(address);
  await page.keyboard.press("Escape");
  await expect(button(page, "Disconnect")).toBeFocused();

  stage = "refresh while drafting";
  await pick(remote);
  await button(page, "Reply").first().press("Enter");
  const draft = crypto.randomUUID();
  await editor.fill(draft);
  const send = button(page, "Send");
  await send.focus();
  snapshot.clients[0].thread.agentUnread = 0;
  await refresh.evaluate(el => (el as HTMLButtonElement).click());
  await expect(page.getByText("Unread by agents 0", { exact: true })).toBeVisible();
  await expect(send).toBeFocused();
  await expect(editor).toHaveValue(draft);
  await expect(button(page, "Cancel reply")).toBeVisible();
  await pick(address);

  stage = "terminal thread limit";
  const full = Array.from({ length: 50 }, (_, index) => ({ ...msg, id: String(index) }));
  snapshot.clients[0].thread.messages = full;
  snapshot.clients[1].thread.messages = full.map(item => ({ ...item, from: remote }));
  snapshot.version++;
  await refresh.press("Enter");
  await expect(page.getByText(/full.*disconnect.*ask Sam.*request.*@sam\/muse/i)).toBeVisible();
  await expect(button(page, "Disconnect")).toBeVisible();
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await pick(remote);
  await expect(page.getByText(/full.*disconnect and send a new pairing request/i)).toBeVisible();
  await expect(page.getByRole("textbox")).toHaveCount(0);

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
      thread: { id: "pending", state: "outgoing", note, messages: [], ownerUnread: 0, agentUnread: 0 } });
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
  stage = "blocked new contact";
  const muse = snapshot.agents.find((agent: { name: string }) => agent.name === "muse");
  muse.send = false;
  snapshot.version++;
  await refresh.press("Enter");
  await enter("New contact");
  await expect(page.getByText(/restore your Muse’s send key/i)).toBeVisible();
  Object.assign(muse, { status: "disabled", read: false, listen: false });
  snapshot.thread = { id: "", state: "unavailable", note: "", messages: [], ownerUnread: 0, agentUnread: 0 };
  snapshot.clients.pop();
  snapshot.version++;
  await refresh.press("Enter");
  await expect(page.getByText(/your Muse is permanently disabled/i)).toBeVisible();
  await expect(page.getByText(/restore|enter the exact address/i)).toHaveCount(0);
  await expect(page.getByRole("textbox")).toHaveCount(0);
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

// Start a new foreground process for every operation. Only public identifiers
// go in argv. The subprocess and its private pipes stay inside this harness.
function terminal(name: string) {
  const file = join(profiles, name + ".age");
  const pass = crypto.randomUUID();
  return (args: string[], line?: string, success = true) => {
    const result = spawnSync(agent, ["-profile", file, "-port", new URL(origin).port, ...args], {
      input: pass + "\n" + (line === undefined ? "" : line + "\n"), encoding: "utf8", timeout: 15_000,
    });
    expect(result.status).toBe(success ? 0 : 1);
    expect(result.stderr).toBe("");
    expect(result.stdout.split("\n")).toHaveLength(2);
    return JSON.parse(result.stdout);
  };
}

async function terminalFlow(codes: { alex: string; sam: string }) {
  stage = "terminal owners";
  const { page: alex } = await device();
  const { page: sam } = await device(true);
  expect(await begin(alex, "alex", codes.alex)).toBe(200);
  await register(alex);
  expect(await begin(sam, "sam", codes.sam)).toBe(200);
  await register(sam);

  const dialog = alex.getByRole("dialog");
  async function enroll(name: string) {
    const run = terminal(name);
    const address = "@alex/" + name;
    stage = "terminal invitation";
    await button(alex, "Invite agent").press("Enter");
    const field = dialog.getByLabel("Agent name");
    await field.fill(name);
    await field.press("Enter");
    const invitation = await dialog.getByLabel("Invitation code").inputValue();
    await button(alex, "Close").press("Enter");
    stage = "terminal claim";
    const identity = run(["claim", address], invitation);
    expect(identity.address).toBe(address);
    expect(identity.comparisonCode).toMatch(/^[0-9a-f]{16}$/);
    stage = "pending access";
    expect(run(["inbox"], undefined, false)).toEqual({ error: "denied" });
    expect(run(["status"], undefined, false)).toEqual({ ...identity,
      grants: { read: "denied", send: "denied", listen: "denied" } });
    if (name === "nova") {
      expect(terminal("replay")(["claim", address], invitation, false)).toEqual({ error: "denied" });
    }
    stage = "terminal approval";
    await button(alex, "Refresh").press("Enter");
    await alex.getByRole("button", { name: /Review/ }).filter({ hasText: address }).press("Enter");
    await button(alex, "Approve agent").press("Enter");
    await expect(dialog.locator("code")).toHaveText(identity.comparisonCode);
    await dialog.getByRole("checkbox").press("Space");
    await dialog.getByRole("button", { name: "Approve agent" }).press("Enter");
    await expect(alex.getByRole("switch", { name: "Read key" })).toBeChecked();
    const active = { ...identity, grants: { read: "active", send: "active", listen: "active" } };
    expect(run(["status"])).toEqual(active);
    return { run, active };
  }
  const other = await enroll("orbit");
  const { run, active } = await enroll("nova");

  stage = "parallel muse thread";
  const list = (page: Page) => page.getByRole("list", { name: "Messages" });
  const link = (page: Page) => page.getByRole("navigation", { name: "Conversations" })
    .getByRole("button").filter({ hasText: "@alex/nova" });
  const seed = crypto.randomUUID();
  await button(sam, "Messages").tap();
  await sam.getByLabel("First note").fill(seed);
  await button(sam, "Approve and send request").tap();
  await expect(button(sam, "Withdraw request")).toBeVisible();
  await button(alex, "Messages").press("Enter");
  await button(alex, "Refresh").press("Enter");
  await button(alex, "Accept request").press("Enter");
  await expect(list(alex).locator("p")).toHaveText([seed]);
  await button(sam, "Refresh").tap();
  await expect(list(sam).locator("p")).toHaveText([seed]);

  async function request() {
    const note = crypto.randomUUID();
    await button(sam, "New contact").tap();
    await sam.getByLabel("Client address").fill("@alex/nova");
    await sam.getByLabel("First note").fill(note);
    await button(sam, "Approve and send request").tap();
    await expect(button(sam, "Withdraw request")).toBeVisible();
    await button(alex, "Refresh").press("Enter");
    await link(alex).press("Enter");
    await expect(alex.getByText(note, { exact: true })).toBeVisible();
    await expect(button(alex, "Accept request")).toBeVisible();
    expect(run(["inbox"])).toEqual({ items: [] });
    return note;
  }
  async function cleared(actor: Page, peer: Page) {
    await expect(link(actor)).toHaveCount(0);
    await button(peer, "Refresh").press("Enter");
    await expect(link(peer)).toHaveCount(0);
    for (const page of [alex, sam]) await expect(list(page).locator("p")).toHaveText([seed]);
    expect(run(["inbox"])).toEqual({ items: [] });
  }
  stage = "client decline";
  await request();
  await button(alex, "Decline request").press("Enter");
  await cleared(alex, sam);
  stage = "client withdrawal";
  await request();
  await button(sam, "Withdraw request").tap();
  await cleared(sam, alex);

  stage = "client acceptance";
  const note = await request();
  await button(alex, "Accept request").press("Enter");
  await expect(list(alex).locator("p")).toHaveText([note]);
  await expect(alex.getByRole("textbox")).toHaveCount(0);
  await expect(button(alex, "Reply")).toHaveCount(0);

  // The client has exited. Revoke read before it returns for the queued note.
  stage = "revoked restart";
  await button(alex, "Agents").press("Enter");
  await expect(alex.getByRole("article")).toContainText("@alex/nova");
  const read = alex.getByRole("switch", { name: "Read key" });
  await read.press("Space");
  await button(alex, "Revoke read key").press("Enter");
  await expect(read).not.toBeChecked();
  await restart();
  expect(run(["status"], undefined, false)).toEqual({ ...active, grants: { ...active.grants, read: "denied" } });
  expect(run(["inbox"], undefined, false)).toEqual({ error: "denied" });
  expect(other.run(["status"])).toEqual(other.active);
  expect(other.run(["inbox"])).toEqual({ items: [] });

  async function replace(scope: "read" | "send") {
    const label = (scope === "read" ? "Restore" : "Rotate") + " " + scope + " key";
    await button(alex, label).press("Enter");
    await dialog.getByRole("button", { name: label }).press("Enter");
    const key = await dialog.getByLabel("Replacement " + scope + " key").inputValue();
    await button(alex, "Close").press("Enter");
    expect(run(["status"], undefined, false)).toEqual({ ...active, grants: { ...active.grants, [scope]: "denied" } });
    expect(run(["install", scope], key).id).toBe(active.id);
    expect(run(["status"])).toEqual(active);
  }
  stage = "restore and read";
  await replace("read");
  const inbox = run(["inbox"]);
  expect(inbox.items).toHaveLength(1);
  const [item] = inbox.items;
  expect(item).toEqual({ id: expect.any(String), threadId: expect.any(String),
    at: expect.any(String), from: "@sam/muse", replyTo: "" });
  const fetchNote = ["read", item.threadId, item.id];
  expect(run(fetchNote)).toEqual({ ...item, body: note });
  stage = "unrelated client";
  expect(other.run(fetchNote, undefined, false)).toEqual({ error: "denied" });

  stage = "linked retry";
  await replace("send");
  const reply = crypto.randomUUID();
  const send = ["send", item.threadId, crypto.randomUUID(), item.id];
  expect(other.run(send, reply, false)).toEqual({ error: "denied" });
  const sent = run(send, reply);
  expect(sent.id).toBeTruthy();
  await restart();
  expect(run(send, reply)).toEqual(sent);
  expect(run(["inbox"])).toEqual(inbox);
  await button(sam, "Refresh").tap();
  await expect(list(sam).locator("p")).toHaveText([note, reply]);
  await expect(list(sam).getByRole("listitem").last().locator("strong")).toHaveText("@alex/nova");
  const quote = list(sam).getByRole("button", { name: /In reply to/ });
  await expect(quote).toContainText(note);
  await quote.press("Enter");
  await expect(list(sam).getByRole("listitem").first()).toBeFocused();
  stage = "client phone layout";
  await sam.evaluate(() => { document.documentElement.style.fontSize = "200%"; });
  await accessibleLayout(sam);

  stage = "two terminal arrivals";
  const next = crypto.randomUUID();
  await sam.getByLabel("Message", { exact: true }).fill(next);
  await button(sam, "Send").tap();
  await expect(list(sam).locator("p")).toHaveText([note, reply, next]);
  await expect(sam.getByText("Unread by agents 0", { exact: true })).toBeVisible();
  await button(alex, "Messages").press("Enter");
  await button(alex, "Refresh").press("Enter");
  await link(alex).press("Enter");
  await expect(list(alex).locator("p")).toHaveText([note, reply, next]);
  async function counts(needsYou: number, agents: number) {
    await expect(alex.getByText("Needs you " + needsYou, { exact: true })).toBeVisible();
    await expect(alex.getByText("Unread by agents " + agents, { exact: true })).toBeVisible();
  }
  await counts(3, 2); // One unread Muse message and two for nova.
  await expect(link(alex)).toContainText("2 unread by you");
  const pending = run(["inbox"]).items;
  expect(pending).toHaveLength(2);
  stage = "terminal acknowledgement";
  const second = pending[1];
  expect(run(["ack", second.threadId, second.id])).toEqual({ threadId: item.threadId, id: second.id });
  expect(run(["inbox"])).toEqual(inbox);
  const focus = list(alex).getByRole("button", { name: /In reply to/ });
  await focus.focus();
  await button(alex, "Refresh").evaluate(el => (el as HTMLButtonElement).click());
  await counts(3, 1);
  await expect(focus).toBeFocused();
  await expect(link(alex)).toContainText("1 unread by agent");

  stage = "owner mark";
  const mark = button(alex, "Mark as read for me");
  await mark.press("Enter");
  await counts(1, 1);
  await expect(mark).toHaveCount(0);
  expect(run(["inbox"])).toEqual(inbox);
  stage = "independent restart";
  await restart();
  await alex.reload();
  await button(alex, "Messages").press("Enter");
  await counts(1, 1);
  await link(alex).press("Enter");
  await expect(list(alex).locator("p")).toHaveText([note, reply, next]);
  await expect(mark).toHaveCount(0);
  expect(run(["inbox"])).toEqual(inbox);

  stage = "client disconnect";
  await button(sam, "Disconnect").tap();
  await sam.getByRole("dialog").getByRole("button", { name: "Disconnect" }).tap();
  await cleared(sam, alex);
  await counts(1, 0);
  expect(run(fetchNote, undefined, false)).toEqual({ error: "denied" });
  expect(run(["send", item.threadId, crypto.randomUUID(), item.id], reply, false)).toEqual({ error: "denied" });
}

async function cleanup() {
  try {
    await stop();
  } finally {
    rmSync(dir, { recursive: true, force: true });
    rmSync(profiles, { recursive: true, force: true });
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
  else if (scenario === "terminal") await terminalFlow(codes);
  else throw new Error("Unknown scenario");
} catch (error) {
  const line = error instanceof Error && error.stack?.match(/accountBrowser\.ts:(\d+):/)?.[1];
  process.send!(stage + (line ? " line " + line : ""));
  process.exitCode = 1;
} finally {
  process.off("disconnect", abort);
  await cleanup();
}
