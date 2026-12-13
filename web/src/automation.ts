export const limitFields = [
  ["messages", "Messages per agent", "In the last hour, including proposals and shares.", 10000],
  ["turns", "Turns per conversation", "In the last hour. Each new speaker starts a turn.", 10000],
  ["burst", "Rapid speaker changes", "Per conversation in the last 30 seconds.", 100],
  ["executions", "Simulations per project", "Approved actions completed in the last hour.", 1000],
] as const;

export type AutomationLimits = Record<typeof limitFields[number][0], number>;
export type StopScope = "agent" | "thread" | "group" | "project";
export interface AutomationTarget {
  scope: StopScope;
  target: string;
  label: string;
  stopped: boolean;
  blocked: boolean;
  used: number;
}
export type Automation = { limits: AutomationLimits; targets: AutomationTarget[] };
export type ResumeAutomation = { kind: "resumeAutomation"; scope: StopScope; target: string };
export type AutomationAction =
  | ResumeAutomation
  | { kind: "setAutomationLimits"; limits: AutomationLimits }
  | { kind: "stopAutomation"; scope: StopScope; target: string };

export function validLimits(limits: AutomationLimits) {
  return !!limits && Object.keys(limits).length === limitFields.length &&
    limitFields.every(([key, , , max]) => Number.isInteger(limits[key]) && limits[key] >= 1 && limits[key] <= max);
}

export function validAutomation(value: Automation) {
  if (!value || Object.keys(value).length !== 2 || !validLimits(value.limits) || !Array.isArray(value.targets)) return false;
  const seen = new Set<string>();
  return value.targets.every(row => {
    if (!row || Object.keys(row).length !== 6 || typeof row.label !== "string" || !row.label ||
        typeof row.target !== "string" || !row.target || !["agent", "project", "thread", "group"].includes(row.scope) ||
        typeof row.stopped !== "boolean" || typeof row.blocked !== "boolean" ||
        !Number.isSafeInteger(row.used) || row.used < 0) return false;
    const key = row.scope + "/" + row.target;
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
}
