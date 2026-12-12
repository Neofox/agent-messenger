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

export type SignedIn = { mode: "accounts"; owner: Owner; sessionId: string };
export type Session = SignedIn | { mode: "accounts"; owner: ""; sessionId: "" } | { mode: "demo" };

export function parseSession(value: Session): Session {
  if (value?.mode === "demo" && Object.keys(value).length === 1) return value;
  if (value?.mode === "accounts" &&
      ((value.owner === "" && value.sessionId === "") ||
      ((value.owner === "alex" || value.owner === "sam") && typeof value.sessionId === "string" && value.sessionId.trim()))) {
    return value;
  }
  throw new Error("Invalid session");
}

type RequestOptions = { sessionId?: string; flowId?: string; signal?: AbortSignal };

export async function json(path: string, body?: object, { sessionId, flowId, signal }: RequestOptions = {}) {
  const timeout = AbortSignal.timeout(15000);
  const headers = new Headers();
  if (sessionId) headers.set("X-Owner-Session", sessionId);
  if (flowId) headers.set("X-Owner-Flow", flowId);
  if (body) headers.set("Content-Type", "application/json");
  const response = await fetch(path, {
    signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
    mode: "same-origin",
    redirect: "error",
    cache: "no-store",
    headers,
    ...(body && { method: "POST", body: JSON.stringify(body) }),
  });
  if (!response.ok) throw response.status;
  return response.json();
}

export async function request(owner: Owner, action?: Action & { version: number }, sessionId?: string): Promise<Snapshot> {
  const snapshot: Snapshot = await json("/api/owners/" + owner + (action ? "/actions" : ""), action, { sessionId });
  if (snapshot.owner !== owner || !Number.isInteger(snapshot.version) ||
      !Array.isArray(snapshot.thread?.messages) ||
      !["idle", "incoming", "outgoing", "active", "unavailable"].includes(snapshot.thread.state) ||
      !Array.isArray(snapshot.agents) || !Array.isArray(snapshot.events)) {
    throw new Error("Invalid owner snapshot");
  }
  return snapshot;
}
