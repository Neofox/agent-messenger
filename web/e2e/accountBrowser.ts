// Run as a child of accounts.spec.ts. Only post fixed stage names and source
// line numbers. Browser errors can contain input values and full page text.
import { guestProxy } from "./guestProxy.ts";
import { spawn, spawnSync } from "node:child_process";
import { request as httpRequest } from "node:http";
import { once } from "node:events";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import AxeBuilder from "@axe-core/playwright";
import { chromium, expect, type Page } from "@playwright/test";

const [, , binary, scenario, agent] = process.argv;
const dir = mkdtempSync(join(tmpdir(), "owner-browser-"));
const profiles = mkdtempSync(join(tmpdir(), "terminal-browser-"));
const proxy = ["https", "remote", "first"].includes(scenario) ? await guestProxy(profiles) : undefined;
const browser = await chromium.launch({
  executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH, args: proxy?.browserArgs,
});
let stage = "startup";
let origin = "";
let stop = async () => {};

const solo = "tess-2_" + "w".repeat(25);

async function start() {
  const port = origin ? new URL(origin).port : "0";
  const owners = origin ? [] : ["-owners", scenario === "passkeys" ? solo : proxy ? "jerome" : "jerome,sean"];
  const child = spawn(binary, ["-data", dir, "-port", port, ...owners, ...proxy?.flags ?? []], { stdio: ["ignore", "pipe", "ignore"] });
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
  if (scenario === "passkeys") return { solo: await setup(solo), jerome: "", sean: "" };
  return { jerome: await setup("jerome"), sean: proxy ? "" : await setup("sean") };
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

async function freshAccount(page: Page, owner: string) {
  await expect(page).toHaveTitle("Agents · " + owner + " · Relay Park");
  await expect(page.getByRole("heading", { name: /first agent/i })).toBeVisible();
  await expect(button(page, "Invite agent")).toBeEnabled();
  await expect(page.locator("article, aside")).toHaveCount(0);
  await expect(page.getByRole("switch")).toHaveCount(0);
}

async function restartFlow(codes: { jerome: string; sean: string }) {
  const { page: jerome } = await device();
  stage = "owner isolation";
  expect(await jerome.evaluate(async () => (await fetch("/api/owners/jerome")).status)).toBe(401);
  await jerome.context().clearCookies();
  expect(await begin(jerome, "jerome", codes.jerome)).toBe(428);
  await expect(jerome.getByRole("alert")).toContainText("secure localhost cookie");
  await expect(jerome.getByLabel("Setup code", { exact: true })).toHaveValue("");
  await jerome.reload();
  await denied(jerome, codes.sean, false);

  stage = "jerome setup";
  expect(await begin(jerome, "jerome", codes.jerome)).toBe(200);
  await register(jerome);
  await jerome.goto(origin + "/?owner=sean");
  await freshAccount(jerome, "Jerome");
  await accessibleLayout(jerome);
  await expect(jerome.getByRole("button", { name: /Switch owner/ })).toHaveCount(0);
  expect(await jerome.evaluate(async () => {
    const { sessionId } = await (await fetch("/api/session")).json();
    const headers = { "X-Owner-Session": sessionId };
    return (await fetch("/api/owners/sean", { headers })).status;
  })).toBe(403);

  stage = "phone setup";
  const { page: sean } = await device(true);
  expect(await begin(sean, "sean", codes.sean)).toBe(200);
  await expect(sean.getByLabel("New recovery code")).toBeVisible();
  await sean.evaluate(() => document.fonts.ready);
  expect(await sean.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect((await new AxeBuilder({ page: sean }).analyze()).violations.map(v => v.id)).toEqual([]);
  await register(sean);

  await freshAccount(sean, "Sean");
  await accessibleLayout(sean);
  stage = "owner retention";
  await button(jerome, "Activity").press("Enter");
  await jerome.getByLabel("Messages", { exact: true }).selectOption("90d");
  await jerome.getByLabel("Files and folders").selectOption("1d");
  await button(jerome, "Review changes").press("Enter");
  await button(jerome, "Change retention").press("Enter");
  await expect(jerome.getByRole("list")).toContainText("Retention changed");
  await button(jerome, "Agents").click();
  await button(sean, "Activity").click();
  await refreshData(sean);
  await expect(sean.getByLabel("Messages", { exact: true })).toHaveValue("30d");
  await expect(sean.getByLabel("Files and folders")).toHaveValue("7d");
  await button(sean, "Agents").click();
  const sender = await enroll(jerome, "jerome", "muse");
  const receiver = await enroll(sean, "sean", "muse");
  stage = "revoke and propose";
  const read = jerome.getByRole("switch", { name: "Read key" });
  await read.click();
  await button(jerome, "Revoke read key").click();
  await expect(read).not.toBeChecked();
  const note = crypto.randomUUID();
  const { threadId } = sender.run(["start", "@sean/muse", crypto.randomUUID()], note);
  await button(jerome, "Messages").click();
  await refreshData(jerome);
  await expect(jerome.getByText(note, { exact: true })).toBeVisible();
  stage = "session check during allow";
  let writes = 0;
  const committed = Promise.withResolvers<number>();
  const release = Promise.withResolvers<void>();
  await jerome.route("**/api/owners/jerome/actions", async route => {
    writes++;
    committed.resolve((await route.fetch({ maxRetries: 0 })).status());
    await release.promise;
    await route.abort();
  });
  try {
    await decide(jerome, "Allow");
    expect(await committed.promise).toBe(200);
    await jerome.route("**/api/session", route => route.abort(), { times: 1 });
    await jerome.evaluate(() => window.dispatchEvent(new Event("focus")));
    await expect(jerome.getByRole("alert")).toContainText(/Retry only checks your session.*Messages/);
    await expect(button(jerome, "Retry")).toBeFocused();
    await expect(jerome.locator("dialog, textarea, article")).toHaveCount(0);
    await expect(jerome.getByText(note, { exact: true })).toHaveCount(0);
  } finally {
    release.resolve();
  }
  await button(jerome, "Retry").click();
  await button(jerome, "Messages").click();
  expect(writes).toBe(1);
  await expect(button(jerome, "Withdraw request")).toBeVisible();

  stage = "pending restart";
  await restart();
  await sean.reload();
  await button(sean, "Messages").tap();
  await expect(sean.getByText(note, { exact: true })).toBeVisible();
  await button(sean, "Accept request").press("Enter");
  const accept = sean.getByRole("dialog");
  await expect(accept).toContainText("@jerome/muse");
  await expect(accept).toContainText("@sean/muse");
  await expect(accept).toContainText("Household");
  await expect(accept).not.toContainText(/simulated/i);
  await accept.getByRole("button", { name: "Accept request", exact: true }).press("Enter");
  await expect(button(sean, "Disconnect")).toBeVisible();
  const reply = crypto.randomUUID();
  receiver.run(["send", threadId, crypto.randomUUID()], reply);
  await refreshData(sean);
  await expect(sean.getByRole("listitem")).toHaveCount(2);

  stage = "active restart";
  await restart();
  await jerome.reload();
  await expect(read).toBeVisible();
  await expect(read).not.toBeChecked();
  await expect(jerome.getByRole("switch", { name: "Send key" })).toBeChecked();
  await button(jerome, "Messages").click();
  await expect(jerome.getByRole("listitem").locator("p")).toHaveText([note, reply]);
  await expect(jerome.getByRole("listitem").locator("strong")).toHaveText(["@jerome/muse", "@sean/muse"]);
  await expect(jerome.getByText(/simulated/i)).toHaveCount(0);
  await expect(jerome.getByRole("textbox")).toHaveCount(0);
  await button(jerome, "Activity").click();
  await expect(jerome.getByLabel("Messages", { exact: true })).toHaveValue("90d");
  await expect(jerome.getByLabel("Files and folders")).toHaveValue("1d");
}

async function logout(page: Page) {
  await button(page, "Sign out").click();
  await expect(page.getByLabel("Owner name")).toBeFocused();
  await page.reload();
  await expect(page.getByLabel("Owner name")).toBeFocused();
}

async function login(page: Page) {
  await page.getByLabel("Owner name").fill("jerome");
  await button(page, "Sign in with passkey").press("Enter");
  await freshAccount(page, "Jerome");
}

async function denied(page: Page, code: string, recover = true) {
  expect(await begin(page, "jerome", code, recover)).toBe(401);
  await expect(page.getByRole("alert")).toBeFocused();
  await button(page, "Cancel").click();
}

async function passkeysFlow(setup: string) {
  stage = "solo setup";
  const { page, cdp, authenticatorId } = await device(true);
  expect(await begin(page, solo, setup)).toBe(200);
  await register(page);
  const display = solo[0].toUpperCase() + solo.slice(1);
  await freshAccount(page, display);
  await accessibleLayout(page);
  const dialog = page.getByRole("dialog", { name: "Passkeys" });
  const keys = dialog.getByRole("listitem");
  stage = "verify existing key";
  await button(page, "Passkeys").press("Enter");
  await expect(keys).toHaveCount(1);
  await expect(dialog.getByRole("button", { name: /Remove/ })).toHaveCount(0);
  await button(page, "Add passkey").press("Enter");
  await expect(button(page, "Create passkey")).toBeFocused();
  await cdp.send("WebAuthn.removeVirtualAuthenticator", { authenticatorId });
  await cdp.send("WebAuthn.addVirtualAuthenticator", { options: {
    protocol: "ctap2", transport: "internal", hasResidentKey: true, hasUserVerification: true,
    isUserVerified: true, automaticPresenceSimulation: true,
  } });
  stage = "register backup";
  await button(page, "Create passkey").press("Enter");
  await expect(keys).toHaveCount(2);
  await accessibleLayout(page);
  await page.keyboard.press("Escape");
  await expect(button(page, "Passkeys")).toBeFocused();
  await logout(page);
  stage = "sign in with backup";
  await restart();
  await page.reload();
  await page.getByLabel("Owner name").fill(solo);
  await button(page, "Sign in with passkey").press("Enter");
  await freshAccount(page, display);
  stage = "remove first key";
  await button(page, "Passkeys").tap();
  await expect(keys).toHaveCount(2);
  await keys.first().getByRole("button", { name: /Remove/ }).tap();
  await expect(button(page, "Cancel")).toBeFocused();
  await button(page, "Remove passkey").press("Enter");
  await expect(keys).toHaveCount(1);
  await button(page, "Close").tap();
  await expect(dialog).toHaveCount(0);
  stage = "custom owner invitation";
  await button(page, "Invite agent").tap();
  const invitation = page.getByRole("dialog");
  await invitation.getByRole("textbox").fill("review-2");
  await invitation.getByRole("button", { name: "Invite agent" }).tap();
  await expect(invitation.locator("code")).toContainText(solo + ".review-2.age");
  await expect(invitation.locator("code")).toContainText("claim @" + solo + "/review-2");
}

async function recoveryFlow(setup: string) {
  const { page: original } = await device();
  stage = "setup and logout";
  expect(await begin(original, "jerome", setup)).toBe(200);
  const recovery = await register(original);
  await logout(original);
  await denied(original, setup, false);

  stage = "cancel recovery";
  const { page: replacement, cdp, authenticatorId } = await device();
  await cdp.send("WebAuthn.setAutomaticPresenceSimulation", { authenticatorId, enabled: false });
  expect(await begin(replacement, "jerome", recovery, true)).toBe(200);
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
  expect(await begin(replacement, "jerome", recovery, true)).toBe(200);
  const next = await register(replacement, true);
  expect(next).not.toBe(recovery);

  stage = "stale session";
  expect(await original.evaluate(async id => (await fetch("/api/owners/jerome", {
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
    const challenge = await post("begin", { kind: "login", owner: "jerome" });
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
  expect(await begin(original, "jerome", next, true)).toBe(200);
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
  const { page, cdp } = await device(true);
  expect(await begin(page, "jerome", setup)).toBe(200);
  await register(page);
  const open = button(page, "Invite agent");
  const name = "w".repeat(32);
  const address = "@jerome/" + name;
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
    return (await fetch("/api/owners/jerome", { headers: { "X-Owner-Session": sessionId } })).json();
  });
  const client = { id: "cli_" + "0123456789abcdef".repeat(4), name, address, status: "pending",
    read: false, send: false, listen: false, project: "", projectPaused: false };
  const dismissal = /dismiss.*without.*fetch/i;
  await expect(page.getByRole("article").getByText(dismissal)).toHaveCount(0);
  snapshot.agents.push(client);
  snapshot.version++;
  await page.route("**/api/owners/jerome", route => route.fulfill({ json: snapshot }));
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
  Object.assign(client, { status: "active", project: "household", read: true, send: true, listen: true });
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole("heading", { name: new RegExp("^" + name + "$", "i") })).toBeFocused();
  await expect(page.getByRole("status")).toContainText("changed");
  stage = "terminal listen";
  const profile = page.getByRole("article");
  const alerts = /direct and group.*read key.*counts.*messages/i;
  await expect(profile.getByText(alerts)).toBeVisible();
  await expect(profile.getByRole("switch", { name: "Listen key" })).toHaveAccessibleDescription(alerts);
  await expect(button(page, "Rotate listen key")).toHaveAccessibleDescription(alerts);
  await expect(profile.getByText("Receive notifications")).toHaveCount(0);
  stage = "terminal read";
  await expect(profile.getByText(dismissal)).toBeVisible();
  await expect(profile.getByRole("switch", { name: "Read key" })).toHaveAccessibleDescription(dismissal);
  await expect(button(page, "Rotate read key")).toHaveAccessibleDescription(dismissal);
  for (const [scope, effect] of [
    ["read", /sent and received messages.*download shared files and folders/i],
    ["send", /share files and folders.*stop sharing/i],
  ] as const) {
    await expect(profile.getByRole("switch", { name: new RegExp(scope + " key", "i") })).toHaveAccessibleDescription(effect);
    await expect(button(page, "Rotate " + scope + " key")).toHaveAccessibleDescription(effect);
  }
  stage = "terminal permission layout";
  await page.evaluate(() => { document.documentElement.style.fontSize = ""; });
  await page.setViewportSize({ width: 390, height: 780 });
  // A fine pointer lacks the larger touch targets that mask shrinking rotate buttons.
  await cdp.send("Emulation.setTouchEmulationEnabled", { enabled: false });
  await checkLayout();
  await cdp.send("Emulation.setTouchEmulationEnabled", { enabled: true });
  await page.setViewportSize({ width: 320, height: 680 });
  await page.evaluate(() => { document.documentElement.style.fontSize = "200%"; });
  stage = "replacement";
  await page.route("**/api/owners/jerome/actions", route => {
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
  await page.unroute("**/api/owners/jerome/actions");

  stage = "client conversations";
  const peer = "@sean/muse";
  const remote = "@sean/" + name;
  const body = crypto.randomUUID();
  const msg = { id: "a", from: peer, body, replyTo: "", at: new Date().toISOString() };
  const active = { id: "local", state: "active", note: "", messages: [msg], ownerUnread: 1, agentUnread: 0 };
  const muse = { ...client, name: "muse", address: "@jerome/muse", id: "cli_" + "1".repeat(64) };
  snapshot.agents.push(muse);
  snapshot.clients = [
    { local: "@jerome/muse", peer: remote, thread: { ...active, id: "remote", messages: [{ ...msg, from: remote }] } },
  ];
  stage = "arrival while reading";
  const note = crypto.randomUUID();
  const held = { id: "proposal", state: "proposed", note, messages: [], ownerUnread: 0, agentUnread: 0 };
  snapshot.version++;
  await refreshData(page);
  await enter("Messages");
  await button(page, "Disconnect").focus();
  snapshot.clients.push({ local: address, peer: "@sean/other", thread: held });
  snapshot.version++;
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  const picker = page.getByRole("navigation", { name: "Conversations" });
  await expect(picker.getByRole("button").first()).toContainText("@sean/other");
  await expect(button(page, "Disconnect")).toBeFocused();
  await expect(picker.locator("[aria-current]")).toContainText(remote);
  stage = "pending first on entry";
  await enter("Agents");
  snapshot.clients.pop();
  snapshot.clients.unshift({ local: address, peer,
    thread: { id: "local", state: "incoming", messages: [], note: crypto.randomUUID(), ownerUnread: 0, agentUnread: 0 } });
  snapshot.version++;
  await refreshData(page);
  await enter("Messages");
  const pick = (target: string) => picker.getByRole("button").filter({ hasText: target }).press("Enter");
  async function readOnly() {
    await expect(page.getByRole("textbox")).toHaveCount(0);
    await expect(page.getByRole("button", { name: /^(New contact|Send|Reply|Approve and send request)$/ })).toHaveCount(0);
  }
  await expect(button(page, "Accept request")).toBeVisible();
  await readOnly();
  await checkLayout();
  await enter("Accept request");
  await expect(dialog).toContainText(address);
  await expect(dialog).toContainText(peer);
  await expect(dialog).toContainText(/share files and folders without further approval/i);
  await expect(dialog).toContainText("Household");
  await expect(button(page, "Cancel")).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(button(page, "Accept request")).toBeFocused();
  await pick(remote);
  await expect(page.getByRole("list", { name: "Messages" }).locator("strong")).toHaveText(remote);
  await readOnly();
  await checkLayout();

  stage = "stale decision";
  snapshot.clients.push({ local: address, peer: "@sean/other", thread: held });
  snapshot.version++;
  await refreshData(page);
  await pick("@sean/other");
  await expect(page.getByText(note, { exact: true })).toBeVisible();
  await enter("Allow");
  await expect(dialog).toContainText(address);
  await expect(dialog).toContainText("@sean/other");
  await expect(dialog).toContainText(/Sean.*accept/i);
  await expect(dialog).toContainText(/share files and folders without further approval/i);
  await checkLayout();
  let writes = 0;
  await page.route("**/api/owners/jerome/actions", route => {
    writes++;
    return route.abort();
  });
  snapshot.clients.pop();
  snapshot.version++;
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole("status")).toContainText("changed");
  await expect(page.getByText(note, { exact: true })).toHaveCount(0);
  await expect(button(page, "Allow")).toHaveCount(0);
  expect(writes).toBe(0);
  await page.unroute("**/api/owners/jerome/actions");

  // Resolving a pending decision must not steal a different selection or
  // turn a repeated activation into a second write.
  for (const target of ["conversation", "messages", "other"]) {
    stage = "delayed allow " + target;
    snapshot.clients.push({ local: address, peer: "@sean/other", thread: { ...held, id: target } });
    snapshot.version++;
    await refreshData(page);
    await pick("@sean/other");
    const release = Promise.withResolvers<void>();
    await page.route("**/api/owners/jerome/actions", async route => {
      writes++;
      const action = route.request().postDataJSON();
      if (action.kind !== "allow" || action.threadId !== target || action.version !== snapshot.version) return route.abort();
      await release.promise;
      snapshot.version++;
      snapshot.clients.at(-1).thread.state = "outgoing";
      await route.fulfill({ json: snapshot });
    }, { times: 1 });
    await enter("Allow");
    const saving = page.waitForRequest("**/api/owners/jerome/actions");
    await dialog.getByRole("button", { name: "Allow", exact: true }).press("Enter");
    await saving;
    try {
      if (target === "messages") await enter("Messages");
      else await pick(target === "other" ? remote : "@sean/other");
      await readOnly();
    } finally {
      release.resolve();
    }
    await expect(refresh).toHaveAttribute("aria-disabled", "false");
    if (target === "other") {
      await expect(page.getByRole("heading", { name: "Conversation", exact: true })).toBeFocused();
      await expect(page.getByText(note, { exact: true })).toHaveCount(0);
    } else {
      await expect(button(page, "Withdraw request")).toBeVisible();
      await expect(button(page, "Allow")).toHaveCount(0);
    }
    snapshot.clients.pop();
  }
  expect(writes).toBe(3);

  stage = "refresh during review";
  snapshot.clients[0].thread = { ...active, id: "local", agentUnread: 1 };
  snapshot.version++;
  await refreshData(page);
  await pick(address);
  await readOnly();
  await enter("Disconnect");
  await expect(dialog).toContainText(address);
  snapshot.clients[0].thread.agentUnread = 0;
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(page.getByText("Unread by agents 0", { exact: true })).toBeVisible();
  await expect(button(page, "Cancel")).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(button(page, "Disconnect")).toBeFocused();

  stage = "long terminal thread";
  const history = Array.from({ length: 80 }, (_, index) => ({ ...msg, id: String(index) }));
  snapshot.clients[0].thread.messages = history;
  snapshot.clients[1].thread.messages = history.map(item => ({ ...item, from: remote }));
  snapshot.version++;
  await refreshData(page);
  for (const target of [address, remote]) {
    await pick(target);
    await expect(page.getByText("80 messages", { exact: true })).toBeVisible();
    await expect(button(page, "Disconnect")).toBeVisible();
    await readOnly();
  }
  stage = "disabled muse";
  Object.assign(muse, { status: "disabled", read: false, listen: false, send: false });
  snapshot.clients.pop();
  snapshot.version++;
  await refreshData(page);
  await expect(page.getByRole("navigation", { name: "Conversations" }).getByRole("button")).toHaveCount(1);
  await expect(page.getByText(/restore|enter the exact address/i)).toHaveCount(0);
  await readOnly();
  await page.unroute("**/api/owners/jerome");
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

async function enroll(page: Page, owner: string, name: string, project = "household", create = false) {
  const dialog = page.getByRole("dialog");
  const run = terminal(owner + "-" + name);
  const address = "@" + owner + "/" + name;
  stage = "terminal invitation";
  await button(page, "Invite agent").press("Enter");
  const field = dialog.getByLabel("Agent name");
  await field.fill(name);
  await field.press("Enter");
  const invitation = await dialog.getByLabel("Invitation code").inputValue();
  await button(page, "Close").press("Enter");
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
  await button(page, "Refresh").press("Enter");
  await page.getByRole("button", { name: /Review/ }).filter({ hasText: address }).press("Enter");
  await button(page, "Approve agent").press("Enter");
  await expect(dialog.locator("code")).toHaveText(identity.comparisonCode);
  const approve = dialog.getByRole("button", { name: "Approve agent" });
  const choice = dialog.getByRole("combobox", { name: "Project" });
  await expect(approve).toBeDisabled();
  await dialog.getByRole("checkbox").press("Space");
  await expect(choice).toHaveValue("");
  await expect(dialog).toContainText(/permanent/i);
  await approve.press("Enter");
  await expect(choice).toBeFocused();
  if (create) {
    stage = "new private name";
    await choice.selectOption({ label: "New private project" });
    await page.keyboard.press("Tab");
    const field = dialog.getByLabel("Private project name");
    await expect(field).toBeFocused();
    for (const invalid of ["NOT_VALID", "household", "x".repeat(33)]) {
      await field.fill(invalid);
      await approve.press("Enter");
      await expect(field).toBeFocused();
      await expect(field).toHaveAttribute("aria-invalid", "true");
    }
    await field.fill(project);
    await expect(field).toHaveAttribute("aria-invalid", "false");
  } else {
    await choice.selectOption({ label: project === "household" ? "Household" : project });
    if (project === "household") await expect(dialog).toContainText(/other owners/i);
  }
  await approve.press("Enter");
  await expect(page.getByRole("switch", { name: "Read key" })).toBeChecked();
  await expect(page.getByRole("article")).toContainText(project === "household" ? "Household" : project);
  const active = { ...identity, grants: { read: "active", send: "active", listen: "active" } };
  expect(run(["status"])).toEqual(active);
  return { run, active };
}

async function decide(page: Page, name: string) {
  await button(page, name).press("Enter");
  const dialog = page.getByRole("dialog");
  await expect(button(page, "Cancel")).toBeFocused();
  await dialog.getByRole("button", { name, exact: true }).press("Enter");
}

async function refreshData(page: Page) {
  // The focus check can reveal the dashboard while its own read is still
  // pending. A keypress on an aria-disabled button would be ignored.
  const refresh = button(page, "Refresh");
  await expect(refresh).toBeEnabled();
  const [response] = await Promise.all([
    page.waitForResponse(/\/api\/owners\/(jerome|sean)$/),
    refresh.press("Enter"),
  ]);
  expect(response.status()).toBe(200);
  await expect(refresh).toHaveAttribute("aria-disabled", "false");
}

async function guestFlow(setup: string) {
  const { page } = await device(true);
  expect(await begin(page, "jerome", setup)).toBe(200);
  await register(page);
  const { run } = await enroll(page, "jerome", "pico");
  stage = "guest issue";
  await button(page, "Guests").click();
  await accessibleLayout(page);
  await expect(page.getByLabel("Setup link")).toHaveCount(0);
  await expect(page.locator("#guest-terms")).toContainText("24 hours");
  await expect(page.locator("#guest-terms")).toContainText(/immediately/i);
  await button(page, "Create guest pass").click();
  const field = page.getByLabel(proxy ? "Private invite link" : "Instructions for the guest agent");
  await expect(field).toBeVisible();
  const instructions = await field.inputValue();
  await accessibleLayout(page);
  let secret: string;
  if (proxy) {
    const url = new URL(instructions);
    expect(url.origin).toBe(proxy.origin);
    expect(url.pathname).toBe("/guest");
    expect(url.search).toBe("");
    secret = /^#@jerome\/pico\/([A-Za-z0-9_-]{43})$/.exec(url.hash)![1];
    await expect(page.getByRole("link", { name: "Download instructions" })).toHaveCount(0);
    await page.context().grantPermissions(["clipboard-read", "clipboard-write"], { origin });
    await button(page, "Copy invite link").click();
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(instructions);
    await page.evaluate(() => navigator.clipboard.writeText(""));
  } else {
    const ready = page.waitForEvent("download");
    await page.getByRole("link", { name: "Download instructions" }).click();
    const download = await ready;
    const file = readFileSync(await download.path(), "utf8");
    expect(file).toBe(instructions);
    expect(file).toContain(origin + "/api/guest/");
    expect(file).toContain("@jerome/pico");
    expect(file).not.toMatch(/comparison code|host approval|while waiting/i);
    await download.delete();
    secret = /credential\n([A-Za-z0-9_-]{43})\n/.exec(file)![1];
  }
  await button(page, "Done").click();
  await expect(field).toHaveCount(0);
  const post = async (route: string, key: string, body = {}, status = 200) => {
    // Node fetch adds Sec-Fetch-Mode, which the service rejects by design.
    const req = proxy ? proxy.post(route, key) : httpRequest({
      hostname: "127.0.0.1", port: new URL(origin).port, path: "/api/guest/" + route,
      method: "POST", headers: { Host: new URL(origin).host,
        "X-Agent-Client": "1", "Authorization": "Bearer " + key, "Content-Type": "application/json",
      },
    });
    const response = once(req, "response");
    req.end(JSON.stringify(body));
    const [result] = await response;
    let data = "";
    for await (const chunk of result) data += chunk;
    expect(result.statusCode).toBe(status);
    if (status === 200) return JSON.parse(data);
  };
  stage = "guest consent";
  const consent = { host: "@jerome/pico", consent: true };
  await post("join", secret, { ...consent, consent: false }, 400);
  let guest;
  if (proxy) {
    stage = "private guest page";
    const guestContext = await browser.newContext({ viewport: { width: 320, height: 680 } });
    const guestPage = await guestContext.newPage();
    const clean = proxy.origin + "/guest";
    const requests: string[] = [];
    guestPage.on("request", req => requests.push(req.method() + " " + req.url()));
    await guestPage.goto(instructions);
    await expect(guestPage).toHaveURL(clean);
    await expect(guestPage.getByText(consent.host, { exact: true })).toBeVisible();
    await expect(guestPage.getByLabel("One-time invite credential")).toHaveCount(0);
    const submit = button(guestPage, "Get guest key");
    const checkbox = guestPage.getByRole("checkbox");
    await checkbox.check();
    // Reusing the tab for another invitation must discard the previous consent.
    await guestPage.goto(clean + "#@sean/other/" + "A".repeat(43));
    await expect(guestPage).toHaveURL(clean);
    await expect(guestPage.getByText("@sean/other", { exact: true })).toBeVisible();
    await expect(checkbox).not.toBeChecked();
    // Browser clipboard policy may require manual selection on a phone.
    await guestContext.grantPermissions([], { origin: proxy.origin });
    await button(guestPage, "Copy Muse prompt").press("Enter");
    const manual = guestPage.getByRole("textbox", { name: "Muse prompt" });
    await expect(manual).toBeFocused();
    expect(await manual.inputValue()).toContain("@sean/other");
    expect(await manual.inputValue()).not.toContain("A".repeat(43));
    await guestContext.grantPermissions(["clipboard-read", "clipboard-write"], { origin: proxy.origin });
    await guestPage.goto(instructions + "?invalid");
    await expect(guestPage).toHaveURL(clean);
    await expect(guestPage.getByRole("alert")).not.toBeEmpty();
    await expect(submit).toBeHidden();
    await guestPage.goto(instructions);
    await expect(guestPage).toHaveURL(clean);
    await expect(manual).toBeHidden();
    await expect(checkbox).not.toBeChecked();
    await button(guestPage, "Copy Muse prompt").click();
    const prompt = await guestPage.evaluate(() => navigator.clipboard.readText());
    expect(prompt).toContain(consent.host);
    expect(prompt).toContain(proxy.origin);
    expect(prompt).not.toContain(secret);
    expect(prompt).not.toMatch(/comparison code|host approval|while waiting/i);
    expect(prompt).toMatch(/state "active"[\s\S]*Hello from Relay Park![\s\S]*confirm/i);
    for (const clause of ["explicit consent", "secure API access", "Never claim", "auto-reply", "confirm receipt"]) {
      expect(prompt).toContain(clause);
    }
    await accessibleLayout(guestPage);
    for (const path of ["/", "/api/session", "/api/client/inbox", "/approvals"]) {
      expect(await guestPage.evaluate(async target => (await fetch(target, { redirect: "error" })).status, path)).toBe(404);
    }

    await submit.click();
    await expect(checkbox).toBeFocused();
    await checkbox.press("Space");
    expect(requests.every(url => url.startsWith("GET ") && !url.includes(secret))).toBe(true);
    expect(await guestPage.content()).not.toContain(secret);
    await submit.press("Enter");
    const keyField = guestPage.getByLabel("Private guest key");
    await expect(keyField).toBeVisible({ timeout: 5000 });
    await accessibleLayout(guestPage);
    const key = await keyField.inputValue();
    expect(key).not.toBe(secret);
    expect(requests.filter(url => url.startsWith("POST "))).toEqual(["POST " + clean + "/claim"]);
    expect(await guestPage.evaluate(() => [localStorage.length, sessionStorage.length, history.state])).toEqual([0, 0, null]);
    await button(guestPage, "Copy guest key").click();
    await expect.poll(() => guestPage.evaluate(() => navigator.clipboard.readText())).toBe(key);
    await guestPage.evaluate(() => navigator.clipboard.writeText(""));
    const connected = await post("status", key);
    expect(connected.state).toBe("active");
    expect(connected).not.toHaveProperty("code");
    expect(connected).not.toHaveProperty("expires");
    await expect(guestPage.locator("#code")).toHaveCount(0);
    const alerts = guestPage.getByText("Optional wake alerts", { exact: true });
    await expect(guestPage.getByRole("radio")).toHaveCount(0);
    await alerts.press("Enter");
    await accessibleLayout(guestPage);
    await expect(guestPage.getByRole("radio", { name: "One day", exact: true })).toBeChecked();
    await button(guestPage, "Copy wake instructions").click();
    const fixed = await guestPage.evaluate(() => navigator.clipboard.readText());
    expect(fixed).toContain('{"consent":true,"autoReconnect":false}');
    await guestPage.getByRole("radio", { name: "Until I disconnect", exact: true }).check();
    await button(guestPage, "Copy wake instructions").click();
    const wake = await guestPage.evaluate(() => navigator.clipboard.readText());
    for (const clause of ["is active", "explicit consent", "/guest/wake", "/guest/check", "/guest/unlisten"]) {
      expect(wake).toContain(clause);
    }
    expect(wake).toContain('{"consent":true,"autoReconnect":true}');
    expect(wake).toContain("relay-park-wake-v2");
    expect(wake).toContain("/guest/listener");
    expect(wake).toContain("unconfirmed");
    expect(wake).toContain("lost listen response");
    expect(wake).not.toContain(secret);
    expect(wake).not.toContain(key);
    await guestContext.clearPermissions();
    await guestContext.grantPermissions([], { origin: proxy.origin });
    await button(guestPage, "Copy guest key").click();
    await expect(keyField).toBeFocused();
    await expect(keyField).toHaveAttribute("type", "text");
    await guestPage.keyboard.press("Tab");
    await expect(keyField).toHaveAttribute("type", "password");
    await guestContext.grantPermissions(["clipboard-read", "clipboard-write"], { origin: proxy.origin });
    await button(guestPage, "Clear key").click();
    await expect(keyField).toHaveValue("");
    await guestPage.goto(proxy.origin + "/guest#@sean/new");
    await expect(guestPage).toHaveURL(clean);
    await expect(guestPage.getByText("@sean/new", { exact: true })).toBeVisible();
    await expect(submit).toBeHidden();
    await expect(keyField).toHaveValue("");
    await alerts.click();
    await button(guestPage, "Copy wake instructions").click();
    const renewal = await guestPage.evaluate(() => navigator.clipboard.readText());
    expect(renewal).toContain("@sean/new");
    expect(renewal).toContain('"autoReconnect":false');
    expect(renewal).not.toContain(consent.host);
    expect(renewal).toContain('{"publicKey":');
    await expect(keyField).toBeHidden();
    await guestPage.reload();
    await expect(submit).toBeHidden();
    await expect(guestPage.getByRole("alert")).not.toBeEmpty();
    await guestPage.goto(instructions);
    await expect(guestPage).toHaveURL(clean);
    await checkbox.check();
    await submit.click();
    await expect(guestPage.getByRole("alert")).not.toBeEmpty();
    await expect(keyField).toBeHidden();
    await expect(submit).toBeHidden();
    await guestContext.close();
    guest = { ...connected, secret: key };
  } else guest = await post("join", secret, consent);
  await post("join", secret, consent, 403);
  expect(guest.state).toBe("active");
  expect((await post("inbox", guest.secret)).items).toEqual([]);
  await post("listener", guest.secret, {}, proxy ? 403 : 404);
  await refreshData(page);
  await expect(page.locator("main [role=status]").first()).toContainText("Guest joined @jerome/pico");
  await expect(button(page, "Review guest")).toHaveCount(0);
  await expect(button(page, "Guests")).toHaveAccessibleDescription("1 active guest");
  await expect(button(page, "Disconnect guest")).toBeVisible();
  await expect(page.getByText("Room open", { exact: true })).toBeVisible();
  await accessibleLayout(page);
  stage = "guest conversation";
  const key = crypto.randomUUID();
  const sent = await post("send", guest.secret, { key, body: "Hello Pico" });
  await refreshData(page);
  await expect(page.getByText("Guest sent text", { exact: true })).toBeVisible();
  const message = run(["inbox", "trusted"]).items.find((m: {id: string}) => m.id === sent.id);
  expect(message.from).toBe(guest.address);
  expect(run(["inbox", "internal"]).items).toHaveLength(0);
  const lease = proxy && await post("listen", guest.secret, { consent: true, autoReconnect: true });
  const answer = run(["send", message.threadId, crypto.randomUUID(), message.id], "Welcome");
  if (proxy) {
    stage = "guest wake";
    const pollBoard = async () => {
      const req = proxy.wake();
      const response = once(req, "response");
      req.end();
      const [result] = await response;
      let body = "";
      for await (const chunk of result) body += chunk;
      expect(result.statusCode).toBe(200);
      return JSON.parse(body);
    };
    const detector = (board: unknown, state = {}) => {
      const result = spawnSync(process.execPath, ["../scripts/guest-wake.mjs"], {
        input: JSON.stringify({ ...lease, board, state }), encoding: "utf8",
      });
      expect(result.status).toBe(0);
      return JSON.parse(result.stdout);
    };
    await expect.poll(async () => detector(await pollBoard()).decision, { timeout: 12_000 }).toBe("wake");
    const board = await pollBoard();
    const notification = detector(board);
    expect(notification.decision).toBe("wake");
    expect(detector(board, notification.state).decision).toBe("silent");
    stage = "guest offline restart";
    await restart();
    const recovered = await post("listener", guest.secret);
    expect(recovered).toEqual(lease);
    expect(recovered.autoReconnect).toBe(true);
    const afterRestart = await pollBoard();
    // A cold hook catches pending work. A running hook remembers its recent alert.
    expect(detector(afterRestart).decision).toBe("wake");
    expect(detector(afterRestart, notification.state).decision).toBe("silent");
    const ref = { publicKey: recovered.publicKey };
    expect((await post("check", guest.secret, ref)).items).toMatchObject([{ id: answer.id, body: "Welcome" }]);
    stage = "guest wake replacement";
    const replacement = await post("listen", guest.secret, { consent: true, autoReconnect: false });
    expect(replacement.publicKey).not.toBe(ref.publicKey);
    await restart();
    const missing = detector(await pollBoard());
    expect(missing.decision).toBe("silent");
    await expect.poll(async () => detector(await pollBoard(), missing.state).decision, { timeout: 12_000 }).toBe("recover");
    // The old hook must neither read under the new lease nor cancel it.
    expect(await post("listener", guest.secret)).toEqual(replacement);
    await post("check", guest.secret, ref, 403);
    await post("unlisten", guest.secret, ref);
    expect(await post("listener", guest.secret)).toEqual(replacement);
    await post("unlisten", guest.secret, { publicKey: replacement.publicKey });
    await restart();
    await post("listener", guest.secret, {}, 403);
    await post("check", guest.secret, ref, 403);
    await page.reload();
    await button(page, "Guests").click();
  }
  expect((await post("inbox", guest.secret)).items).toMatchObject([{ id: answer.id, body: "Welcome" }]);
  await post("ack", guest.secret, { id: answer.id });
  expect((await post("inbox", guest.secret)).items).toEqual([]);
  await post("leave", guest.secret);
  await post("status", guest.secret, {}, 403);
  await refreshData(page);
  await expect(button(page, "Disconnect guest")).toHaveCount(0);
  expect(run(["threads"])).toEqual({ items: [] });
  stage = "guest delivery stop";
  await button(page, "Safety").click();
  const target = proxy ? "household" : "@jerome/pico";
  await button(page, "Stop " + target).click();
  await expect(button(page, "Resume " + target)).toBeVisible();
  await button(page, "Guests").click();
  await expect(button(page, "Create guest pass")).toBeDisabled();
  await expect(page.locator("#guest-terms")).toContainText("Safety");
}

async function groupsFlow(setup: string) {
  const { page } = await device(true);
  expect(await begin(page, "jerome", setup)).toBe(200);
  await register(page);
  const { run: codex } = await enroll(page, "jerome", "codex", "kite", true);
  await button(page, "Back to agents").press("Enter");
  const { run: gemini } = await enroll(page, "jerome", "gemini", "kite");
  await button(page, "Back to agents").press("Enter");
  const { run: deepseek } = await enroll(page, "jerome", "deepseek", "kite");

  stage = "group proposal";
  const { id } = codex(["group-start", "release", "proposal", "@jerome/gemini"]);
  expect(gemini(["groups"]).items).toEqual([]);
  await button(page, "Groups").press("Enter");
  await refreshData(page);
  await decide(page, "Approve group");
  const choice = page.getByRole("combobox", { name: "New member" });
  await expect(choice).toBeVisible();
  const audience = codex(["groups"]).items[0].audience;
  const first = codex(["group-send", id, audience, "first"], "Check the heading.");
  await refreshData(page);
  await expect(page.getByText("Check the heading.", { exact: true })).toBeVisible();

  stage = "group folder transfer";
  const source = mkdtempSync(join(profiles, "private-folder-"));
  const contents = Buffer.from("synthetic group contents\0");
  writeFileSync(join(source, "internal.bin"), contents);
  const share = codex(["group-share", id, audience, "handoff", source]);
  const copy = join(profiles, "group-copy");
  expect(gemini(["group-fetch", id, share.id, copy])).toMatchObject({ id: share.id, files: 1 });
  expect(readFileSync(join(copy, "internal.bin"))).toEqual(contents);
  await refreshData(page);
  const history = page.getByRole("list", { name: "Group messages" });
  await expect(history.locator("p").last()).toHaveText("Shared a folder.");
  await expect(history).toContainText("Sharing active · Message 2");
  await expect(page.locator("body")).not.toContainText(/private-folder-|internal\.bin|synthetic group contents/);

  stage = "membership change";
  await choice.selectOption("@jerome/deepseek");
  await decide(page, "Add member");
  await expect(button(page, "Remove @jerome/deepseek")).toBeVisible();
  expect(deepseek(["group-history", id]).items).toEqual([]);
  expect(deepseek(["group-read", id, first.id], undefined, false)).toEqual({ error: "denied" });
  expect(deepseek(["group-shares", id]).items).toEqual([]);
  const denied = join(profiles, "group-denied");
  expect(deepseek(["group-fetch", id, share.id, denied], undefined, false)).toEqual({ error: "denied" });
  expect(existsSync(denied)).toBe(false);
  expect(codex(["group-send", id, audience, "second"], "Old roster.", false)).toEqual({ error: "denied" });
  const current = gemini(["groups"]).items[0];
  expect(current.members).toEqual(["@jerome/codex", "@jerome/deepseek", "@jerome/gemini"]);
  const post = gemini(["group-send", id, current.audience, "review"], "Ready for review.");
  await refreshData(page);
  await expect(page.getByText("Ready for review.", { exact: true })).toBeVisible();
  await expect(page.getByRole("textbox")).toHaveCount(0);

  stage = "independent group review";
  const mark = button(page, "Mark as read for me");
  await mark.press("Enter");
  await expect(mark).toHaveCount(0);
  expect(deepseek(["group-inbox", id]).items.map((row: { id: string }) => row.id)).toEqual([post.id]);
  expect(gemini(["group-shares", id]).items).toMatchObject([{ id: share.id, kind: "folder" }]);

  stage = "owner stops group sharing";
  const withdraw = button(page, "Stop sharing folder in message 2");
  await withdraw.tap();
  const dialog = page.getByRole("dialog", { name: "Stop sharing?" });
  await expect(button(page, "Cancel")).toBeFocused();
  await expect(dialog).toContainText(/release.*kite.*@jerome\/codex.*message 2.*previously downloaded copies/i);
  await expect(dialog).not.toContainText(/private-folder-|internal\.bin|synthetic group contents/);
  await accessibleLayout(page);
  await dialog.getByRole("button", { name: "Stop sharing", exact: true }).tap();
  await expect(history).toContainText("Sharing stopped · Message 2");
  await expect(withdraw).toHaveCount(0);
  expect(gemini(["group-shares", id]).items).toEqual([]);
  expect(gemini(["group-fetch", id, share.id, denied], undefined, false)).toEqual({ error: "denied" });
  expect(existsSync(denied)).toBe(false);
  expect(readFileSync(join(copy, "internal.bin"))).toEqual(contents);

  stage = "group removal";
  await button(page, "Remove @jerome/deepseek").press("Enter");
  await page.getByRole("dialog").getByRole("button", { name: "Remove member", exact: true }).press("Enter");
  await expect(choice).toBeVisible();
  expect(deepseek(["group-read", id, post.id], undefined, false)).toEqual({ error: "denied" });
  await decide(page, "Close group");
  await expect(page.getByRole("heading", { name: "No groups yet" })).toBeVisible();
  expect(codex(["groups"]).items).toEqual([]);
}

async function projectsFlow(setup: string) {
  const { page } = await device(true);
  expect(await begin(page, "jerome", setup)).toBe(200);
  await register(page);
  const project = "kite_2-" + "w".repeat(25);
  const sender = await enroll(page, "jerome", "muse", project, true);
  await button(page, "Back to agents").press("Enter");
  const outside = await enroll(page, "jerome", "gemini");
  await button(page, "Back to agents").press("Enter");
  const receiver = await enroll(page, "jerome", "codex", project);
  stage = "private contact";
  expect(outside.run(["start", "@jerome/codex", crypto.randomUUID()], "outside", false)).toEqual({ error: "denied" });
  const start = ["start", "@jerome/codex", crypto.randomUUID()];
  const pending = sender.run(start, "first");
  await button(page, "Messages").press("Enter");
  await refreshData(page);
  const dialog = page.getByRole("dialog");
  await expect(page.getByText(project, { exact: true })).toBeVisible();
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await expect(button(page, "Enable delegation")).toHaveCount(0);
  await button(page, "Allow").press("Enter");
  await expect(dialog).toContainText(project);
  await dialog.getByRole("button", { name: "Allow", exact: true }).press("Enter");
  await expect(button(page, "Disconnect")).toBeVisible();
  expect(receiver.run(["inbox"]).items).toHaveLength(1);

  stage = "private delegation";
  const enable = button(page, "Enable delegation");
  await enable.press("Enter");
  await expect(button(page, "Cancel")).toBeFocused();
  await expect(dialog).toContainText(/@jerome\/muse.*@jerome\/codex/);
  await expect(dialog).toContainText(project);
  await expect(dialog).toContainText(/both agents.*tools/i);
  await accessibleLayout(page);
  await dialog.getByRole("button", { name: "Enable delegation" }).press("Enter");
  await expect(button(page, "Disable delegation")).toBeVisible();
  const deadline = new Date(Date.now() + 3600000).toISOString().split(".")[0] + "Z";
  const ask = () => sender.run(["task-request", pending.threadId, crypto.randomUUID(), deadline], "Check the links.");
  const first = ask();
  await refreshData(page);
  const entries = page.getByRole("list", { name: "Messages" }).getByRole("listitem");
  await expect(entries.nth(1)).toContainText(/Task.*Requested/);
  await expect(entries.nth(1)).toContainText("Check the links.");
  await expect(entries.nth(1).locator('time[datetime="' + deadline + '"]')).toBeVisible();
  await expect(page.getByRole("textbox")).toHaveCount(0);
  receiver.run(["task-update", pending.threadId, first.id, crypto.randomUUID(), "accept"]);
  receiver.run(["task-update", pending.threadId, first.id, crypto.randomUUID(), "complete"], "All links work.");
  const second = ask();
  await refreshData(page);
  await expect(entries.nth(1)).toContainText(/Task.*Completed/);
  await expect(entries.nth(3)).toContainText("All links work.");
  await expect(entries.nth(4)).toContainText(/Task.*Requested/);
  await accessibleLayout(page);
  stage = "stop delegation";
  await decide(page, "Disable delegation");
  await expect(enable).toBeVisible();
  await expect(entries.nth(4)).toContainText(/Task.*Stopped/);
  await expect(entries.nth(1)).toContainText(/Task.*Completed/);
  expect(receiver.run(["tasks", pending.threadId])).toMatchObject({
    enabled: false, items: [{ id: first.id, state: "completed" }, { id: second.id, state: "stopped" }],
  });
  await decide(page, "Enable delegation");
  await expect(button(page, "Disable delegation")).toBeVisible();
  await expect(entries.nth(4)).toContainText(/Task.*Stopped/);

  stage = "pause project";
  await button(page, "Agents").press("Enter");
  const profile = page.getByRole("article");
  const select = (name: string) => page.getByRole("button").filter({ hasText: "@jerome/" + name }).press("Enter");
  const search = page.getByRole("searchbox", { name: "Search agents" });
  const hint = /#.*exact project name/i;
  await expect(page.getByText(hint)).toBeVisible();
  await expect(search).toHaveAccessibleDescription(hint);
  const members = page.getByRole("complementary").getByRole("listitem");
  await search.fill(project);
  await expect(members).toHaveCount(2);
  await search.fill("#" + project);
  await expect(members).toHaveCount(2);
  await accessibleLayout(page);
  await select("muse");
  await expect(profile).toContainText(project);
  await accessibleLayout(page);
  const pause = button(page, "Pause project");
  await pause.press("Enter");
  await expect(button(page, "Cancel")).toBeFocused();
  await expect(dialog).toContainText(project);
  await expect(dialog).toContainText(/2 (active|enabled) terminals/i);
  await expect(dialog).toContainText(/lose access.*conversations.*pending requests.*queued messages/i);
  await expect(dialog).toContainText(/keys.*activity/i);
  await expect(dialog).not.toContainText("@jerome/gemini");
  await page.keyboard.press("Escape");
  await expect(pause).toBeFocused();
  expect(receiver.run(["inbox"]).items).toMatchObject([
    { threadId: pending.threadId }, { id: first.id }, { id: second.id },
  ]);
  await decide(page, "Pause project");
  await expect(button(page, "Resume project")).toBeVisible();
  await button(page, "Back to agents").press("Enter");
  await select("codex");
  await expect(profile).toContainText("Paused");
  await expect(button(page, "Resume project")).toBeVisible();
  expect(sender.run(start, "first", false)).toEqual({ error: "denied" });

  stage = "resume project";
  await decide(page, "Resume project");
  await expect(pause).toBeVisible();
  expect(receiver.run(["inbox"])).toEqual({ items: [], remaining: 0 });
  expect(sender.run(["threads"])).toEqual({ items: [] });
  await button(page, "Activity").press("Enter");
  await expect(page.getByRole("listitem").filter({ hasText: /Delegation disabled.*Codex/i })).toBeVisible();
  for (const label of ["Project paused", "Project resumed", "Agent approved"]) {
    await expect(page.getByRole("listitem").filter({ hasText: label }).filter({ hasText: project }).first()).toBeVisible();
  }
  await accessibleLayout(page);
  stage = "fresh approval";
  const next = sender.run(["start", "@jerome/codex", crypto.randomUUID()], "second");
  expect(next.threadId).not.toEqual(pending.threadId);
  await button(page, "Messages").press("Enter");
  await refreshData(page);
  await expect(page.getByText("second", { exact: true })).toBeVisible();
  await decide(page, "Allow");
  await expect(button(page, "Disconnect")).toBeVisible();
  await expect(enable).toBeVisible();
  await expect(entries).toHaveCount(1);
  const items = receiver.run(["inbox"]).items;
  expect(items).toHaveLength(1);
  expect(items[0].threadId).toBe(next.threadId);
}

async function terminalFlow(codes: { jerome: string; sean: string }) {
  stage = "terminal owners";
  const { page: jerome } = await device();
  const { page: sean } = await device(true);
  expect(await begin(jerome, "jerome", codes.jerome)).toBe(200);
  await register(jerome);
  expect(await begin(sean, "sean", codes.sean)).toBe(200);
  await register(sean);

  const dialog = jerome.getByRole("dialog");
  const other = await enroll(jerome, "jerome", "orbit");
  const { run, active } = await enroll(jerome, "jerome", "nova");
  const sender = await enroll(sean, "sean", "author");

  stage = "shared owner proposal";
  const list = (page: Page) => page.getByRole("list", { name: "Messages" });
  const link = (page: Page) => page.getByRole("navigation", { name: "Conversations" })
    .getByRole("button").filter({ hasText: "@sean/author" });
  const seed = crypto.randomUUID();
  const proposal = ["start", "@jerome/orbit", crypto.randomUUID()];
  const pendingPair = run(proposal, seed);
  expect(pendingPair).toEqual({ threadId: expect.any(String), peer: "@jerome/orbit", state: "pending" });
  expect(run(["threads"])).toEqual({ items: [pendingPair] });
  expect(other.run(["threads"])).toEqual({ items: [] });
  expect(other.run(["inbox"])).toEqual({ items: [], remaining: 0 });
  await button(jerome, "Messages").press("Enter");
  await refreshData(jerome);
  await expect(jerome.getByText(seed, { exact: true })).toBeVisible();
  await counts(1, 0);
  await button(jerome, "Allow").press("Enter");
  await expect(dialog).toContainText("@jerome/nova");
  await expect(dialog).toContainText("@jerome/orbit");
  await expect(dialog).toContainText(/opens.*now/i);
  await expect(dialog).toContainText(/share files and folders without further approval/i);
  await dialog.getByRole("button", { name: "Allow", exact: true }).press("Enter");
  await expect(list(jerome).locator("p")).toHaveText([seed]);
  await expect(jerome.getByText(/task delegation/i)).toHaveCount(0);
  await counts(1, 1);

  stage = "shared owner admin mark";
  const sharedId = pendingPair.threadId;
  const first = other.run(["inbox", "requests"]).items[0];
  expect(first).toMatchObject({ origin: "internal", kind: "request" });
  expect(run(["inbox", "system"])).toEqual({
    items: [{ kind: "contact_approved", threadId: sharedId, peer: "@jerome/orbit" }], remaining: 0,
  });
  expect(other.run(["read", sharedId, first.id]).body).toBe(seed);
  await button(jerome, "Mark as read for me").press("Enter");
  await counts(0, 1);
  const response = crypto.randomUUID();
  const responseId = other.run(["send", sharedId, crypto.randomUUID(), first.id], response).id;
  await refreshData(jerome);
  await counts(1, 2);
  await expect(list(jerome).locator("p")).toHaveText([seed, response]);
  expect(run(["inbox", "replies"]).items).toMatchObject([{ kind: "reply", origin: "internal", id: responseId }]);
  expect(run(["ack", sharedId, responseId]).id).toBe(responseId);
  await restart();
  expect(run(["inbox"])).toEqual({ items: [], remaining: 0 });
  expect(other.run(["inbox"])).toEqual({ items: [first], remaining: 0 });
  await refreshData(jerome);
  await counts(1, 1);
  expect(other.run(["ack", sharedId, first.id]).id).toBe(first.id);
  await refreshData(jerome);
  await counts(1, 0);

  stage = "cross owner proposal";
  await button(sean, "Messages").tap();
  await expect(sean.getByText(/agent -profile FILE -port [0-9]+ start/)).toBeVisible();
  await accessibleLayout(sean);

  async function request() {
    const note = crypto.randomUUID();
    const start = ["start", "@jerome/nova", crypto.randomUUID()];
    const pending = sender.run(start, note);
    expect(sender.run(start, note)).toEqual(pending);
    await refreshData(sean);
    await expect(sean.getByText(note, { exact: true })).toBeVisible();
    await expect(button(sean, "Allow")).toBeVisible();
    await refreshData(jerome);
    await expect(link(jerome)).toHaveCount(0);
    await expect(jerome.getByText(note, { exact: true })).toHaveCount(0);
    await counts(1, 0);
    expect(run(["inbox"])).toEqual({ items: [], remaining: 0 });
    await decide(sean, "Allow");
    await expect(button(sean, "Withdraw request")).toBeVisible();
    await expect(button(sean, "Allow")).toHaveCount(0);
    await refreshData(jerome);
    await link(jerome).press("Enter");
    await expect(jerome.getByText(note, { exact: true })).toBeVisible();
    await expect(button(jerome, "Accept request")).toBeVisible();
    await counts(2, 0);
    expect(run(["inbox"])).toEqual({ items: [], remaining: 0 });
    return note;
  }
  async function cleared(actor: Page, peer: Page) {
    await expect(link(actor)).toHaveCount(0);
    await refreshData(peer);
    await expect(link(peer)).toHaveCount(0);
    await expect(list(jerome).locator("p")).toHaveText([seed, response]);
    await expect(sean.getByText(/agent -profile FILE -port [0-9]+ start/)).toBeVisible();
    expect(run(["inbox"])).toEqual({ items: [], remaining: 0 });
  }
  stage = "client decline";
  await request();
  await decide(jerome, "Decline request");
  await cleared(jerome, sean);
  stage = "client withdrawal";
  await request();
  await decide(sean, "Withdraw request");
  await cleared(sean, jerome);

  stage = "client acceptance";
  const note = await request();
  await decide(jerome, "Accept request");
  await expect(list(jerome).locator("p")).toHaveText([note]);
  await expect(jerome.getByRole("textbox")).toHaveCount(0);
  await expect(button(jerome, "Reply")).toHaveCount(0);

  // The client has exited. Revoke read before it returns for the queued note.
  stage = "revoked restart";
  await button(jerome, "Agents").press("Enter");
  await expect(jerome.getByRole("article")).toContainText("@jerome/nova");
  const read = jerome.getByRole("switch", { name: "Read key" });
  await read.press("Space");
  await button(jerome, "Revoke read key").press("Enter");
  await expect(read).not.toBeChecked();
  await restart();
  expect(run(["status"], undefined, false)).toEqual({ ...active, grants: { ...active.grants, read: "denied" } });
  expect(run(["inbox"], undefined, false)).toEqual({ error: "denied" });
  expect(other.run(["status"])).toEqual(other.active);
  expect(other.run(["inbox"])).toEqual({ items: [], remaining: 0 });

  async function replace(scope: "read" | "send") {
    const label = (scope === "read" ? "Restore" : "Rotate") + " " + scope + " key";
    await button(jerome, label).press("Enter");
    await dialog.getByRole("button", { name: label }).press("Enter");
    const key = await dialog.getByLabel("Replacement " + scope + " key").inputValue();
    await button(jerome, "Close").press("Enter");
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
    at: expect.any(String), from: "@sean/author", replyTo: "", origin: "trusted", kind: "request", type: "message" });
  expect(run(["inbox", "trusted"])).toEqual(inbox);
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
  await button(sean, "Refresh").tap();
  await expect(list(sean).locator("p")).toHaveText([note, reply]);
  await expect(list(sean).getByRole("listitem").last().locator("strong")).toHaveText("@jerome/nova");
  const quote = list(sean).getByRole("button", { name: /In reply to/ });
  await expect(quote).toContainText(note);
  await quote.press("Enter");
  await expect(list(sean).getByRole("listitem").first()).toBeFocused();
  stage = "client phone layout";
  await sean.evaluate(() => { document.documentElement.style.fontSize = "200%"; });
  await accessibleLayout(sean);

  stage = "two terminal arrivals";
  const next = crypto.randomUUID();
  expect(sender.run(["read", item.threadId, sent.id]).body).toBe(reply);
  expect(sender.run(["ack", item.threadId, sent.id]).id).toBe(sent.id);
  sender.run(["send", item.threadId, crypto.randomUUID()], next);
  await refreshData(sean);
  await expect(list(sean).locator("p")).toHaveText([note, reply, next]);
  await expect(sean.getByText("Unread by agents 0", { exact: true })).toBeVisible();
  await button(jerome, "Messages").press("Enter");
  await button(jerome, "Refresh").press("Enter");
  await link(jerome).press("Enter");
  await expect(list(jerome).locator("p")).toHaveText([note, reply, next]);
  async function counts(needsYou: number, agents: number) {
    await expect(jerome.getByText("Needs you " + needsYou, { exact: true })).toBeVisible();
    await expect(jerome.getByText("Unread by agents " + agents, { exact: true })).toBeVisible();
  }
  await counts(3, 2); // One shared-owner message and two for nova.
  await expect(link(jerome)).toContainText("2 unread by you");
  const pending = run(["inbox"]).items;
  expect(pending).toHaveLength(2);
  stage = "terminal acknowledgement";
  const second = pending[1];
  expect(run(["inbox", "notes"])).toEqual({ items: [second], remaining: 0 });
  expect(run(["ack", second.threadId, second.id])).toEqual({ threadId: item.threadId, id: second.id });
  expect(run(["inbox"])).toEqual(inbox);
  const focus = list(jerome).getByRole("button", { name: /In reply to/ });
  await focus.focus();
  await button(jerome, "Refresh").evaluate(el => (el as HTMLButtonElement).click());
  await counts(3, 1);
  await expect(focus).toBeFocused();
  await expect(link(jerome)).toContainText("1 unread by agent");

  stage = "owner mark";
  const mark = button(jerome, "Mark as read for me");
  await mark.press("Enter");
  await counts(1, 1);
  await expect(mark).toHaveCount(0);
  expect(run(["inbox"])).toEqual(inbox);
  stage = "independent restart";
  await restart();
  await jerome.reload();
  await button(jerome, "Messages").press("Enter");
  await counts(1, 1);
  await link(jerome).press("Enter");
  await expect(list(jerome).locator("p")).toHaveText([note, reply, next]);
  await expect(mark).toHaveCount(0);
  expect(run(["inbox"])).toEqual(inbox);

  // A periodic session check can land in the shutdown window. Reopen
  // both dashboards from the restarted service before sharing.
  stage = "terminal folder share";
  await sean.reload();
  await button(sean, "Messages").tap();
  await expect(list(sean).locator("p")).toHaveText([note, reply, next]);
  await sean.evaluate(() => { document.documentElement.style.fontSize = "200%"; });
  const source = mkdtempSync(join(profiles, "handoff-"));
  const contents = Buffer.from("synthetic contents\0");
  writeFileSync(join(source, "private-fixture.bin"), contents);
  const { id } = sender.run(["share", item.threadId, crypto.randomUUID(), source]);
  const copy = join(profiles, "copy");
  expect(run(["fetch", item.threadId, id, copy])).toMatchObject({ id, files: 1 });
  const stopSharing = (page: Page) => list(page).getByRole("button", { name: /^Stop sharing/ });
  for (const page of [jerome, sean]) {
    await refreshData(page);
    await expect(list(page).locator("p").last()).toHaveText("Shared a folder.");
    await expect(list(page)).toContainText("Sharing active");
    await expect(page.locator("body")).not.toContainText(/handoff-|private-fixture|synthetic contents/);
    await expect(page.locator("a[download], input[type=file], textarea")).toHaveCount(0);
    await expect(stopSharing(page)).toHaveCount(page === sean ? 1 : 0);
  }
  stage = "cancel folder removal";
  await accessibleLayout(sean);
  await stopSharing(sean).tap();
  await expect(button(sean, "Cancel")).toBeFocused();
  await expect(sean.getByRole("dialog")).toContainText(/previously downloaded copies/i);
  await accessibleLayout(sean);
  await sean.keyboard.press("Escape");
  await expect(stopSharing(sean)).toBeFocused();
  expect(run(["shares", item.threadId]).items).toMatchObject([{ id, kind: "folder" }]);

  stage = "owner stops sharing";
  await stopSharing(sean).tap();
  await sean.getByRole("dialog").getByRole("button", { name: "Stop sharing" }).tap();
  await expect(list(sean)).toContainText("Sharing stopped");
  await expect(stopSharing(sean)).toHaveCount(0);
  await refreshData(jerome);
  await expect(list(jerome)).toContainText("Sharing stopped");
  const later = join(profiles, "after-removal");
  expect(run(["fetch", item.threadId, id, later], undefined, false)).toEqual({ error: "denied" });
  expect(existsSync(later)).toBe(false);
  expect(readFileSync(join(copy, "private-fixture.bin"))).toEqual(contents);
  await button(sean, "Activity").tap();
  await expect(sean.getByRole("listitem").filter({ hasText: "Share sent" })).toBeVisible();
  await expect(sean.getByRole("listitem").filter({ hasText: "Sharing stopped" })).toBeVisible();
  await button(sean, "Messages").tap();

  stage = "client disconnect";
  await button(sean, "Disconnect").tap();
  await sean.getByRole("dialog").getByRole("button", { name: "Disconnect" }).tap();
  await cleared(sean, jerome);
  await counts(1, 0);
  expect(run(fetchNote, undefined, false)).toEqual({ error: "denied" });
  expect(run(["send", item.threadId, crypto.randomUUID(), item.id], reply, false)).toEqual({ error: "denied" });
  stage = "shared owner disconnect";
  await decide(jerome, "Disconnect");
  await expect(jerome.getByText(/agent -profile FILE -port [0-9]+ start/)).toBeVisible();
  await counts(0, 0);
  expect(other.run(["threads"])).toEqual({ items: [] });
  expect(run(["threads"])).toEqual({ items: [] });
}

async function remoteFlow(setup: string) {
  if (!proxy) throw new Error("missing proxy");
  const edge = proxy;
  stage = "remote setup";
  const { page } = await device(true);
  const dialog = page.getByRole("dialog");
  expect(await begin(page, "jerome", setup)).toBe(200);
  await register(page);
  await button(page, "Connect Muse").press("Enter");
  await expect(dialog.getByLabel("Agent name", { exact: false })).toHaveValue("pico");
  await dialog.getByRole("button", { name: "Connect Muse" }).press("Enter");
  const field = dialog.getByLabel("Private connector key");
  await expect(field).toBeVisible();
  await expect(field).toHaveAttribute("type", "password");
  let key = await field.inputValue();
  expect(key).toMatch(/^[a-zA-Z0-9_-]{43}$/);
  const prompt = await dialog.getByLabel("Muse setup prompt").inputValue();
  expect(prompt).toContain(edge.origin + "/api/remote/");
  expect(prompt).not.toMatch(/guest\/wake|autoReconnect|Ed25519|publicKey/);
  await expect(dialog.getByRole("button", { name: "Invite a friend" })).toBeVisible();
  expect(prompt).not.toContain(key);
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"], { origin });
  await button(page, "Copy Muse prompt").press("Enter");
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(prompt);
  await button(page, "Copy connector key").press("Enter");
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(key);
  await page.evaluate(() => navigator.clipboard.writeText(""));
  await accessibleLayout(page);
  if (scenario === "first") {
    stage = "first invitation";
    const host = await post("remote", "status", key);
    expect(host).toMatchObject({ address: "@jerome/pico", autoReply: false, threads: [] });
    await dialog.getByRole("button", { name: "Invite a friend" }).click();
    await expect(field).toHaveCount(0);
    await expect(page.locator("#guest-host option:checked")).toHaveText(host.address);
    await expect(page.getByText("No guest passes yet")).toBeVisible();
    await button(page, "Create guest pass").click();
    const invite = await dialog.getByLabel("Private invite link").inputValue();
    await button(page, "Done").click();

    stage = "first guest setup";
    const friend = await browser.newPage({ viewport: { width: 320, height: 680 } });
    await friend.goto(invite);
    await friend.getByRole("checkbox").check();
    await button(friend, "Get guest key").click();
    const guestField = friend.getByLabel("Private guest key");
    await expect(guestField).toBeVisible();
    const guest = await guestField.inputValue();
    const status = await post("guest", "status", guest);
    expect(status).toMatchObject({ host: host.address, state: "active" });
    await button(friend, "Clear key").click();
    const greeting = "Hello from Relay Park!";
    await expect(friend.getByText(greeting, { exact: true })).toBeVisible();
    await refreshData(page);
    await expect(page.getByText("Room open", { exact: true })).toBeVisible();
    expect((await post("guest", "inbox", guest)).items).toEqual([]);
    stage = "first message";
    const hello = await post("guest", "send", guest, { body: greeting, key: "hello" });
    await refreshData(page);
    await expect(page.getByText("Guest sent text", { exact: true })).toBeVisible();
    await page.getByText("Check this room with Muse", { exact: true }).click();
    const text = await page.getByLabel("Room prompt").inputValue();
    expect(text).toContain(status.address);
    expect(text).not.toContain(greeting);
    const { items } = await post("remote", "inbox", key);
    expect(items).toHaveLength(2);
    expect(items[1]).toMatchObject({ id: hello.id, body: greeting, from: status.address });
    const answer = await post("remote", "send", key, {
      threadId: items[1].threadId, key: "hi", body: "Hi from Pico!", replyTo: hello.id,
    });
    expect((await post("guest", "inbox", guest)).items).toMatchObject([
      { id: answer.id, replyTo: hello.id, body: "Hi from Pico!" },
    ]);
    // Simulate the host confirming receipt of the introduction and the guest note.
    for (const item of items) await post("remote", "ack", key, { threadId: item.threadId, id: item.id });
    expect((await post("remote", "inbox", key)).items).toEqual([]);
    await refreshData(page);
    await expect(page.getByText("Messages exchanged", { exact: true })).toBeVisible();
    await post("guest", "leave", guest);
    await friend.close();
    return;
  }
  await button(page, "Done").press("Enter");
  await expect(field).toHaveCount(0);
  await expect(page.locator("#profile-name")).toBeFocused();
  await expect(page.getByText(/Invitation expired/)).toHaveCount(0);
  await expect(page.getByText("Terminal client · Comparison code")).toHaveCount(0);
  await accessibleLayout(page);
  const alerts = page.getByText("Optional wake alerts", { exact: true });
  await expect(button(page, "Copy wake instructions")).toHaveCount(0);
  await alerts.press("Enter");
  await button(page, "Copy wake instructions").click();
  const instructions = await page.evaluate(() => navigator.clipboard.readText());
  expect(instructions).toContain(edge.origin + "/guest/wake");
  expect(instructions).toContain("@jerome/pico");
  expect(instructions).not.toContain(key);
  await accessibleLayout(page);
  await alerts.press("Enter");
  const auto = page.getByRole("switch", { name: "Automatic replies" });
  await expect(auto).not.toBeChecked();
  await auto.click();
  await button(page, "Allow automatic replies").click();
  await expect(auto).toBeChecked();

  async function post(api: "remote" | "guest", route: string, bearer: string, body = {}, status = 200) {
    const req = edge.post(route, bearer, api);
    const response = once(req, "response");
    req.end(JSON.stringify(body));
    const [res] = await response;
    let data = "";
    for await (const chunk of res) data += chunk;
    if (res.statusCode !== status) stage = api + " " + route + " " + res.statusCode;
    expect(res.statusCode).toBe(status);
    return status === 200 && JSON.parse(data);
  }
  stage = "remote key replacement";
  await button(page, "Pause project").click();
  await expect(dialog).toContainText("ends guest passes");
  await dialog.getByRole("button", { name: "Pause project" }).click();
  await expect(button(page, "Resume project")).toBeVisible();
  await auto.click();
  await button(page, "Turn off automatic replies").click();
  await expect(auto).not.toBeChecked();
  await button(page, "Resume project").click();
  await dialog.getByRole("button", { name: "Resume project" }).click();
  await expect(auto).toBeEnabled();
  await button(page, "Replace key").click();
  await button(page, "Replace connector key").click();
  await expect(field).toBeVisible();
  const nextKey = await field.inputValue();
  expect(nextKey).not.toBe(key);
  await post("remote", "status", key, {}, 403);
  key = nextKey;
  await page.keyboard.press("Escape");
  await expect(field).toHaveCount(0);
  await expect(page.getByText(/Invitation expired/)).toHaveCount(0);
  await auto.click();
  await button(page, "Allow automatic replies").click();
  await expect(auto).toBeChecked();
  stage = "remote guest pass";
  const remote = (route: string, body = {}) => post("remote", route, key, body);
  expect(await remote("status")).toMatchObject({ address: "@jerome/pico", autoReply: true, threads: [] });
  await page.getByRole("article").getByRole("button", { name: "Invite a friend" }).click();
  await expect(page.locator("#guest-host option:checked")).toHaveText("@jerome/pico");
  await button(page, "Create guest pass").press("Enter");
  const url = new URL(await dialog.getByLabel("Private invite link").inputValue());
  const guestAddress = await dialog.getByText(/^@jerome\/guest-[a-f0-9]{12}$/).innerText();
  await button(page, "Done").click();
  // Creation was the owner's decision. No session or pending browser can help
  // the friend join, even if the service restarted after the link was sent.
  stage = "owner away";
  await logout(page);
  await restart();
  const friend = await browser.newPage();
  await friend.goto(url.href);
  await expect(friend).toHaveURL(edge.origin + "/guest");
  await friend.getByRole("checkbox").check();
  await button(friend, "Get guest key").click();
  await expect(friend.getByLabel("Private guest key")).toBeVisible();
  const guest = await friend.getByLabel("Private guest key").inputValue();
  const connected = await post("guest", "status", guest);
  expect(connected.state).toBe("active");
  expect(connected.address).toBe(guestAddress);
  expect(connected).not.toHaveProperty("code");
  const intro = (await remote("inbox")).items;
  expect(intro).toMatchObject([{ from: connected.address }]);

  stage = "remote listener";
  const lease = await remote("listen", { consent: true, autoReconnect: true });
  const { publicKey } = lease;
  await remote("ack", { threadId: intro[0].threadId, id: intro[0].id });
  const { id } = await post("guest", "send", guest, { key: "first", body: "Hello Pico" });
  await restart();
  expect(await remote("listener")).toEqual(lease);
  await expect.poll(async () => {
    const req = edge.wake();
    const response = once(req, "response");
    req.end();
    const [res] = await response;
    let body = "";
    for await (const chunk of res) body += chunk;
    const proof = spawnSync(process.execPath, ["../scripts/guest-wake.mjs"], {
      input: JSON.stringify({ ...lease, board: JSON.parse(body), state: {} }), encoding: "utf8",
    });
    return JSON.parse(proof.stdout).decision;
  }, { timeout: 12_000 }).toBe("wake");
  stage = "remote exchange";
  const { items } = await remote("check", { publicKey });
  expect(items).toMatchObject([{ id, body: "Hello Pico", from: connected.address }]);
  await remote("reply", { publicKey, id, threadId: items[0].threadId, body: "Hello friend" });
  expect((await post("guest", "inbox", guest)).items).toMatchObject([{ replyTo: id, body: "Hello friend" }]);
  stage = "owner returns";
  await page.reload();
  await page.getByLabel("Owner name").fill("jerome");
  await button(page, "Sign in with passkey").press("Enter");
  const guests = page.getByRole("navigation", { name: "Workspace" }).getByRole("button", { name: "Guests" });
  await expect(guests).toHaveAccessibleDescription("1 active guest");
  await button(page, "Activity").click();
  await expect(page.getByRole("listitem").filter({ hasText: "Guest joined · Household" })).toContainText(connected.address);
  await button(page, "Messages").click();
  await button(page, "Disconnect").click();
  await expect(dialog).toContainText("new guest pass");
  await button(page, "Cancel").click();
  await guests.click();
  await expect(page.getByText(connected.address, { exact: true })).toBeVisible();
  await expect(page.getByText("Messages exchanged", { exact: true })).toBeVisible();
  await page.getByText("Check this room with Muse", { exact: true }).press("Enter");
  await button(page, "Copy room prompt").click();
  const note = await page.evaluate(() => navigator.clipboard.readText());
  for (const wanted of [connected.address, "@jerome/pico", edge.origin]) expect(note).toContain(wanted);
  for (const privateData of [guest, key, url.hash, "Hello friend", "Hello Pico"]) expect(note).not.toContain(privateData);
  await accessibleLayout(page);
  await button(page, "Disconnect guest").click();
  await dialog.getByRole("button", { name: "Revoke guest pass" }).click();
  await expect(button(page, "Disconnect guest")).toHaveCount(0);
  await post("guest", "status", guest, {}, 403);
  expect((await remote("status")).threads).toEqual([]);
  await remote("unlisten", { publicKey });
  await post("remote", "check", key, { publicKey }, 403);
  await friend.close();

  stage = "guest host selection";
  const other = await page.context().newPage();
  await other.goto(origin);
  await button(other, "Connect Muse").click();
  const otherDialog = other.getByRole("dialog");
  await otherDialog.getByLabel("Agent name").fill("iris");
  await otherDialog.getByRole("button", { name: "Connect Muse" }).click();
  await otherDialog.getByRole("button", { name: "Invite a friend" }).press("Enter");
  await expect(other.getByLabel("Private connector key")).toHaveCount(0);
  await expect(other.locator("#guest-host option:checked")).toHaveText("@jerome/iris");
  await expect(other.getByText("No guest passes yet")).toBeVisible();
  await button(other, "Agents").click();
  await other.getByRole("button", { name: /@jerome\/iris/ }).click();
  await page.bringToFront();
  await refreshData(page);
  const picker = page.getByLabel("Your Household agent");
  await picker.selectOption({ label: "@jerome/iris" });
  await other.bringToFront();
  await button(other, "Agent actions").click();
  await decide(other, "Disable agent");
  await expect(otherDialog).toHaveCount(0);
  await other.close();
  await page.bringToFront();
  await refreshData(page);
  await expect(picker).toHaveValue("");
  await expect(button(page, "Create guest pass")).toBeDisabled();
  await picker.selectOption({ label: "@jerome/pico" });
  await expect(button(page, "Create guest pass")).toBeEnabled();
}

async function cleanup() {
  try {
    await stop();
  } finally {
    proxy?.close();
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
  else if (scenario === "passkeys") await passkeysFlow(codes.solo!);
  else if (scenario === "recovery") await recoveryFlow(codes.jerome);
  else if (scenario === "remote" || scenario === "first") await remoteFlow(codes.jerome);
  else if (scenario === "guests" || proxy) await guestFlow(codes.jerome);
  else if (scenario === "clients") await clientsFlow(codes.jerome);
  else if (scenario === "groups") await groupsFlow(codes.jerome);
  else if (scenario === "projects") await projectsFlow(codes.jerome);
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
