export type Owner = "alex" | "sam";
export type Scope = "read" | "send" | "listen";
export type Agent = {
  id: string;
  name: string;
  address: string;
  status: "pending" | "active" | "disabled";
} & Record<Scope, boolean>;

export interface AuditEvent {
  sequence: number;
  at: string;
  kind: "owner_created" | "invited" | "claimed" | "approved" | "disabled" | "rotated" | "revoked";
  agentId: string;
  name: string;
  scope: Scope | "";
}

export interface Snapshot {
  owner: Owner;
  version: number;
  agents: Agent[];
  events: AuditEvent[];
}

export type Action =
  | { kind: "invite"; name: string }
  | { kind: "approve" | "disable"; agentId: string }
  | { kind: "rotate" | "revoke"; agentId: string; scope: Scope };

export async function request(owner: Owner, action?: Action & { version: number }): Promise<Snapshot> {
  const response = await fetch("/api/owners/" + owner + (action ? "/actions" : ""), {
    signal: AbortSignal.timeout(15000),
    mode: "same-origin",
    redirect: "error",
    ...(action && {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(action),
    }),
  });
  if (!response.ok) throw response.status;
  const snapshot: Snapshot = await response.json();
  if (snapshot.owner !== owner || !Number.isInteger(snapshot.version) ||
      !Array.isArray(snapshot.agents) || !Array.isArray(snapshot.events)) {
    throw new Error("Invalid owner snapshot");
  }
  return snapshot;
}
