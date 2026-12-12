import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { test as base } from "@playwright/test";

// Build once per worker. Every test starts its own registry, shared only by its tabs.
export const test = base.extend<{ demo: string }, { binary: string }>({
  binary: [async ({}, use) => {
    const dir = mkdtempSync(join(tmpdir(), "dashboard-test-"));
    const binary = join(dir, "dashboard");
    try {
      execFileSync("go", ["build", "-tags", "dashboard", "-o", binary, "../cmd/dashboard"]);
      await use(binary);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  }, { scope: "worker" }],

  demo: async ({ binary }, use) => {
    const child = spawn(binary);
    const closed = once(child, "close");
    const lines = createInterface({ input: child.stdout });
    try {
      const [line] = await Promise.race([once(lines, "line"), closed]);
      const url = /^http:\/\/127\.0\.0\.1:\d+\b/.exec(line)?.[0];
      if (!url) throw new Error("Local dashboard failed to start");
      await use(url);
    } finally {
      lines.close();
      child.kill("SIGTERM");
      const [code] = await closed;
      if (code !== 0) throw new Error("Dashboard shutdown failed");
    }
  },
});
