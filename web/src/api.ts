export type Owner = "alex" | "sam";
export type Scope = "read" | "send" | "listen";
export type Agent = {
  id: string;
  name: string;
  address: string;
  project?: string;
  projectPaused?: boolean;
  status: "pending" | "active" | "disabled";
} & Record<Scope, boolean>;

export interface AuditEvent {
  sequence: number;
  at: string;
  kind: "owner_created" | "invited" | "claimed" | "approved" | "disabled" | "rotated" | "revoked"
    | "project_paused" | "project_resumed"
    | "pair_proposed" | "pair_allowed" | "pair_requested" | "pair_received" | "pair_withdrawn" | "pair_declined" | "pair_accepted"
    | "pair_disconnected" | "message_sent" | "message_received";
  agentId: string;
  name: string;
  scope: string; // A key permission, a project name, or empty.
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
  state: "idle" | "proposed" | "incoming" | "outgoing" | "active" | "unavailable";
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

export type LinkDecision = { kind: "allow" | "accept" | "decline" | "withdraw" | "disconnect"; threadId: string };

export type ConversationAction =
  | { kind: "request"; agentId: string; key: string; body: string }
  | LinkDecision
  | { kind: "markRead"; threadId: string; messageId: string }
  | { kind: "send"; threadId: string; key: string; body: string; replyTo?: string };

export type Action =
  | ConversationAction
  | { kind: "invite"; name: string }
  | { kind: "approve"; agentId: string; project?: string }
  | { kind: "pauseProject" | "resumeProject"; project: string }
  | { kind: "disable"; agentId: string }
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

function validThread(thread: Thread, local: string, peer: string) {
  if (!Array.isArray(thread?.messages) || typeof thread.id !== "string" || typeof thread.note !== "string") return false;
  const { messages, state, note, id } = thread;
  const active = state === "active";
  if (![thread.ownerUnread, thread.agentUnread].every(count =>
    Number.isInteger(count) && count >= 0 && count <= (active ? messages.length : 0))) return false;
  if (active) return !!id && !note && messages.length > 0 && messages.length <= 50 &&
    messages.every(message => message.from === local || message.from === peer);
  if (messages.length) return false;
  if (state === "idle" || state === "unavailable") return !id && !note;
  return !!id && !!note && ["proposed", "incoming", "outgoing"].includes(state);
}

const agentAddress = new RegExp("^@(alex|sam)/" + namePattern + "$");

export function sharedOwner(link: ClientConversation) {
  return link.local.split("/")[0] === link.peer.split("/")[0];
}

function validConversations(snapshot: Snapshot) {
  const { owner, thread, clients, agents } = snapshot;
  const localMuse = "@" + owner + "/muse";
  const otherMuse = owner === "alex" ? "@sam/muse" : "@alex/muse";
  if (thread?.state === "proposed" || !validThread(thread, localMuse, otherMuse)) return false;
  if (clients === undefined) return true;
  const ids = new Set([thread.id]);
  const terminals = new Set(agents.filter(a => a.status === "active" && comparisonCode(a)).map(a => a.address));
  return Array.isArray(clients) && clients.every(link => {
    const { local, peer, thread } = link;
    if (!agentAddress.test(local) || !agentAddress.test(peer) || local === peer || !local.startsWith("@" + owner + "/") ||
        (local !== localMuse && !terminals.has(local)) || !validThread(thread, local, peer) || !thread.id || ids.has(thread.id)) return false;
    ids.add(thread.id);
    // A legacy link can have one simulated Muse, always across owners.
    if (sharedOwner(link)) return terminals.has(peer) && local !== localMuse &&
      (thread.state === "proposed" || thread.state === "active");
    if (local === localMuse || peer === otherMuse) return thread.state !== "proposed" && !(local === localMuse && peer === otherMuse);
    return true;
  });
}

export async function request(owner: Owner, action?: Action & { version: number }, sessionId?: string) {
  const { handoff, ...snapshot }: Snapshot & { handoff?: Handoff } =
    await json("/api/owners/" + owner + (action ? "/actions" : ""), action, { sessionId });
  if (snapshot.owner !== owner || !Number.isInteger(snapshot.version) ||
      !Array.isArray(snapshot.agents) || !Array.isArray(snapshot.events) ||
      (!sessionId && snapshot.clients !== undefined) || !validConversations(snapshot)) {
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
