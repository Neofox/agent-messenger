// Run after building web/dist. Use a disposable registry and synthetic content only.
import { spawn } from "node:child_process";
import { once } from "node:events";
import { createRequire } from "node:module";
import { createInterface } from "node:readline";
import { fileURLToPath } from "node:url";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { execFileSync } from "node:child_process";

const { chromium } = createRequire(new URL("../web/package.json", import.meta.url))("playwright");
process.chdir(fileURLToPath(new URL("../", import.meta.url)));
const work = mkdtempSync(join(tmpdir(), "relay-docs-"));
const binary = join(work, "demo");
let server, browser;
try {
  execFileSync("go", ["build", "-tags", "dashboard", "-o", binary, "./cmd/dashboard"]);
  server = spawn(binary, [], { stdio: ["ignore", "pipe", "inherit"] });
  const [line] = await Promise.race([once(createInterface({ input: server.stdout }), "line"), once(server, "close")]);
  const url = /^http:\/\/127\.0\.0\.1:\d+\b/.exec(line)?.[0];
  if (!url) throw new Error("Missing demo URL");
  browser = await chromium.launch({ executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH });
  const page = await browser.newPage({ viewport: { width: 1260, height: 814 }, reducedMotion: "reduce", colorScheme: "light" });
  page.setDefaultTimeout(6000);
  const click = name => page.getByRole("button", { name, exact: true }).click();
  const capture = async name => {
    await page.mouse.move(0, 0);
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({ path: "docs/images/" + name + ".png", animations: "disabled" });
  };
  await page.goto(url);
  await page.getByRole("heading", { name: "Muse", exact: true }).waitFor();
  await capture("agents");
  await click("Messages");
  await page.getByRole("textbox", { name: "First note" }).fill("Can you check whether Saturday works for a picnic in the park?");
  await click("Approve and send request");
  await page.getByRole("heading", { name: "Waiting for approval" }).waitFor();
  await page.getByRole("button", { name: /Switch owner/ }).click();
  await click("Sean");
  await page.getByRole("button", { name: "Accept request" }).waitFor();
  await capture("request");
  await click("Accept request");
  await page.getByRole("textbox", { name: "Message" }).fill("Saturday works. How about noon by the duck pond?");
  await click("Send");
  await page.getByRole("list", { name: "Messages" }).getByText(/Saturday works\./).waitFor();
  await capture("conversation");
} finally {
  await browser?.close();
  if (server?.exitCode === null && !server.signalCode) {
    const closed = once(server, "close");
    server.kill("SIGINT");
    await closed;
  }
  rmSync(work, { recursive: true, force: true });
}
