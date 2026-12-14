import { execFileSync, fork } from "node:child_process";
import { dirname, join } from "node:path";
import { once } from "node:events";
import { test } from "./demo";

test.skip(!["darwin", "linux"].includes(process.platform), "Persistent profiles require macOS or Linux.");

// Even with tracing off, Playwright Test can save the page on failure.
// Keep the actual Playwright Library sessions outside the runner. No browser
// events, stdout, stderr or assertion payloads enter the report.
async function rehearse(binary: string, scenario: string, agent?: string) {
  const timeout = scenario === "terminal" ? 240_000 : agent ? 120_000 : 45_000;
  test.setTimeout(timeout + 15_000);
  const child = fork("e2e/accountBrowser.ts", [binary, scenario, ...(agent ? [agent] : [])], {
    execArgv: ["--experimental-strip-types"],
    env: { ...process.env, DEBUG: "", PWDEBUG: "", NODE_OPTIONS: "" },
    stdio: ["ignore", "ignore", "ignore", "ipc"],
    timeout,
  });
  let checkpoint = "startup";
  child.on("message", value => {
    if (typeof value === "string" && /^[a-z :0-9]{1,60}$/.test(value)) checkpoint = value;
  });
  const [code] = await once(child, "close");
  if (code !== 0) throw new Error("Account rehearsal failed at " + checkpoint);
}

test("owner isolation, pending and active messages and revoked grants survive restart", async ({ binary }) => {
  await rehearse(binary, "restart", buildAgent(binary));
});

test("custom owner adds a backup passkey, restarts and retires the first one", async ({ binary }) => {
  await rehearse(binary, "passkeys");
});

test("cancel keeps the old key, recovery rejects replays, stale sessions and the old key", async ({ binary }) => {
  await rehearse(binary, "recovery");
});

test("guest pass connects a private text room without an account and permits guest exit", async ({ binary }) => {
  await rehearse(binary, "guests", buildAgent(binary));
});

test("two Muses exchange a first message with manual delivery and no extra setup", async ({ binary }) => {
  await rehearse(binary, "first");
});

test("remote Muse hosts a guest while the owner is signed out and resumes signed notifications after restart", async ({ binary }) => {
  await rehearse(binary, "remote");
});

test("HTTPS guest pass works through secure key entry and an offline restart", async ({ binary }) => {
  await rehearse(binary, "https", buildAgent(binary));
});

test("one-time invitation, client review and isolated conversations on a narrow phone", async ({ binary }) => {
  await rehearse(binary, "clients");
});

test("terminal enrollment, consent, offline delivery, linked retries and independent grants", async ({ binary }) => {
  await rehearse(binary, "terminal", buildAgent(binary));
});

test("private projects isolate terminals and require fresh approval after a pause", async ({ binary }) => {
  await rehearse(binary, "projects", buildAgent(binary));
});

test("project groups bind three terminals to an owner-approved roster", async ({ binary }) => {
  await rehearse(binary, "groups", buildAgent(binary));
});

function buildAgent(binary: string) {
  const agent = join(dirname(binary), "agent");
  execFileSync("go", ["build", "-o", agent, "../cmd/agent"]);
  return agent;
}
