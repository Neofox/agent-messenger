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
  kind: "owner_created" | "invited" | "claimed" | "approved" | "disabled" | "rotated" | "revoked"
    | "pair_requested" | "pair_received" | "pair_withdrawn" | "pair_declined" | "pair_accepted"
    | "pair_disconnected" | "message_sent" | "message_received";
  agentId: string;
  name: string;
  scope: Scope | "";
}

export interface DirectMessage {
  id: string;
  from: string;
  body: string;
  replyTo: string;
  at: string;
}

export interface Thread {
  id: string;
  state: "idle" | "incoming" | "outgoing" | "active" | "unavailable";
  note: string;
  messages: DirectMessage[];
}

export interface Snapshot {
  thread: Thread;
  owner: Owner;
  version: number;
  agents: Agent[];
  events: AuditEvent[];
}

export type ConversationAction =
  | { kind: "request"; agentId: string; key: string; body: string }
  | { kind: "accept" | "decline" | "withdraw"; threadId: string }
  | { kind: "disconnect"; threadId: string }
  | { kind: "send"; threadId: string; key: string; body: string; replyTo?: string };

export type Action =
  | ConversationAction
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
      !Array.isArray(snapshot.thread?.messages) ||
      !["idle", "incoming", "outgoing", "active", "unavailable"].includes(snapshot.thread.state) ||
      !Array.isArray(snapshot.agents) || !Array.isArray(snapshot.events)) {
    throw new Error("Invalid owner snapshot");
  }
  return snapshot;
}
