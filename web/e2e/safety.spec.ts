import AxeBuilder from "@axe-core/playwright";
import { expect } from "@playwright/test";
import { test } from "./demo";

test("Safety binds immediate stops, confirmed resumes and limits to the owner session", async ({ page, demo }) => {
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  await page.setViewportSize({ width: 320, height: 680 });
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto(demo);
  await expect(button("Activity")).toBeVisible();
  await expect(button("Safety")).toHaveCount(0);

  const limits = { messages: 500, turns: 200, burst: 12, executions: 10 };
  const project = { scope: "project", target: "kite", label: "kite", used: 0, stopped: false, blocked: false };
  const thread = { ...project, scope: "thread", target: "A".repeat(22), label: "@jerome/author ↔ @jerome/editor", used: 4 };
  const view = { owner: "jerome", version: 2, agents: [], clients: [], events: [], groups: [],
    retention: { messages: "30d", files: "7d" }, automation: { limits, targets: [project, thread] } };
  const writes: unknown[] = [];
  await page.route("**/api/session", route => route.fulfill({ json: { mode: "accounts", owner: "jerome", sessionId: "first" } }));
  await page.route("**/api/owners/jerome", route => route.fulfill({ json: view }));
  await page.route("**/api/owners/jerome/actions", route => {
    expect(route.request().headers()["x-owner-session"]).toBe("first");
    const action = route.request().postDataJSON();
    writes.push(action);
    view.version++;
    if (action.kind === "setAutomationLimits") view.automation.limits = action.limits;
    else thread.blocked = project.stopped = action.kind === "stopAutomation";
    return route.fulfill({ json: view });
  });
  await page.reload();
  await button("Safety").click();
  await expect(page.getByRole("heading", { name: "Emergency stops" })).toBeVisible();
  await expect(page.getByText("4 turns in the last hour", { exact: true })).toBeVisible();
  await expect(page.getByText(/Household.*lower limits/i)).toBeVisible();
  await button("Stop kite").press("Enter");
  await expect(page.getByText("Blocked by another stop")).toBeVisible();
  await button("Resume kite").click();
  await expect(button("Cancel")).toBeFocused();
  await page.keyboard.press("Escape");
  expect(writes).toHaveLength(1);
  await button("Resume kite").click();
  await button("Resume delivery").click();
  await expect(button("Stop kite")).toBeVisible();
  const burst = page.getByLabel("Rapid speaker changes");
  await burst.fill("0");
  await button("Save limits").click();
  await expect(burst).toBeFocused();
  await burst.fill("5");
  await button("Save limits").click();
  await expect(button("Save limits")).toBeDisabled();
  await expect(burst).toHaveValue("5");
  expect(writes).toEqual([
    { kind: "stopAutomation", scope: "project", target: "kite", version: 2 },
    { kind: "resumeAutomation", scope: "project", target: "kite", version: 3 },
    { kind: "setAutomationLimits", limits: { ...limits, burst: 5 }, version: 4 },
  ]);
  expect(await page.locator("html, header nav, main section, main form").evaluateAll(nodes =>
    nodes.filter(e => e.scrollWidth > e.clientWidth).map(e => e.tagName))).toEqual([]);
  expect((await new AxeBuilder({ page }).analyze()).violations.map(v => [v.id, v.nodes.map(n => n.target)])).toEqual([]);
});
