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
  ownerUnread: number;
  agentUnread: number;
}

export interface ClientConversation {
  local: string;
  peer: string;
  thread: Thread;
}

export type Handoff = { address: string; secret: string } & (
  | { kind: "invite"; scope: "" }
  | { kind: "rotate"; scope: Scope }
);

// HTML pattern uses Unicode sets, where a literal hyphen must be escaped.
export const namePattern = String.raw`[a-z][a-z0-9_\-]{0,31}`;

export function clientPattern(owner: Owner) {
  return (owner === "alex" ? "@sam/" : "@alex/") + "(?!muse$)" + namePattern;
}

export function comparisonCode(agent: Agent) {
  return /^cli_[0-9a-f]{64}$/.test(agent.id) ? agent.id.slice(4, 20) : "";
}

export interface Snapshot {
  clients?: ClientConversation[];
  thread: Thread;
  owner: Owner;
  version: number;
  agents: Agent[];
  events: AuditEvent[];
}

export type ConversationAction =
  | { kind: "request"; peer?: string; agentId: string; key: string; body: string }
  | { kind: "accept" | "decline" | "withdraw"; threadId: string }
  | { kind: "markRead"; threadId: string; messageId: string }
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

function validThread(thread: Thread) {
  return Array.isArray(thread?.messages) && typeof thread.id === "string" &&
    [thread.ownerUnread, thread.agentUnread].every(count => Number.isInteger(count) && count >= 0 &&
      count <= (thread.state === "active" ? thread.messages.length : 0)) &&
    ["idle", "incoming", "outgoing", "active", "unavailable"].includes(thread.state);
}

function validClient(owner: Owner, link: ClientConversation) {
  const peer = owner === "alex" ? "sam" : "alex";
  return link?.local?.startsWith("@" + owner + "/") && link.peer?.startsWith("@" + peer + "/") &&
    (link.local === "@" + owner + "/muse") !== (link.peer === "@" + peer + "/muse") &&
    validThread(link.thread) && link.thread.id && ["incoming", "outgoing", "active"].includes(link.thread.state);
}

export async function request(owner: Owner, action?: Action & { version: number }, sessionId?: string) {
  const { handoff, ...snapshot }: Snapshot & { handoff?: Handoff } =
    await json("/api/owners/" + owner + (action ? "/actions" : ""), action, { sessionId });
  if (snapshot.owner !== owner || !Number.isInteger(snapshot.version) || !validThread(snapshot.thread) ||
      !Array.isArray(snapshot.agents) || !Array.isArray(snapshot.events) ||
      (snapshot.clients !== undefined && (!sessionId || !Array.isArray(snapshot.clients) ||
        !snapshot.clients.every(link => validClient(owner, link))))) {
    throw new Error("Invalid owner snapshot");
  }

  // Only a matching persistent action can deliver a secret, never a read.
  const rotated = action?.kind === "rotate" && snapshot.agents.find(a => a.id === action.agentId);
  const address = sessionId && (action?.kind === "invite" ? "@" + owner + "/" + action.name :
    rotated && comparisonCode(rotated) && rotated.address);
  if (address || handoff) {
    if (!address || !new RegExp("^@" + owner + "/" + namePattern + "$").test(address) ||
        handoff?.kind !== action?.kind || handoff?.address !== address ||
        handoff.scope !== (action?.kind === "rotate" ? action.scope : "") ||
        typeof handoff.secret !== "string" || !/^[a-zA-Z0-9_-]{43}$/.test(handoff.secret)) {
      throw new Error("Invalid handoff");
    }
  }
  return { snapshot, handoff };
}
