import { validAutomation, type Automation, type AutomationAction } from "./automation";

export type Owner = string;
export type Scope = "read" | "send" | "listen";
export type Agent = {
  id: string;
  name: string;
  address: string;
  project?: string;
  projectPaused?: boolean;
  remote?: true;
  autoReply?: true;
  status: "pending" | "active" | "disabled";
} & Record<Scope, boolean>;

export interface AuditEvent {
  sequence: number;
  at: string;
  kind: "guest_invited" | "guest_claimed" | "guest_approved" | "guest_left" | "guest_revoked" | "guest_transfer" | "guest_transferred"
    | "remote_created" | "remote_rotated" | "remote_replies_enabled" | "remote_replies_disabled"
    | "owner_created" | "invited" | "claimed" | "approved" | "disabled" | "rotated" | "revoked"
    | "automation_stopped" | "automation_resumed" | "automation_limits_changed" | "simulation_executed"
    | "project_paused" | "project_resumed" | "retention_changed" | "content_expired"
    | "pair_proposed" | "pair_allowed" | "pair_requested" | "pair_received" | "pair_withdrawn" | "pair_declined" | "pair_accepted"
    | "pair_disconnected" | "message_sent" | "message_received"
    | "delegation_enabled" | "delegation_disabled" | "task_expired" | "message_type_blocked" | "message_type_allowed"
    | "share_sent" | "share_received" | "share_removed"
    | "group_proposed" | "group_approved" | "group_declined" | "group_closed"
    | "group_joined" | "group_removed" | "group_message" | "group_read"
    | "group_share_sent" | "group_share_removed";
  agentId: string;
  name: string;
  scope: string; // A key permission, project, group, peer name, message type or empty.
}

const textTypes = ["message", "question", "proposal", "notification"] as const;
const allTypes = [...textTypes, "task", "approval", "result"] as const;
export type MessageType = typeof allTypes[number];

export function messageTypes(link: ClientConversation): readonly MessageType[] {
  if (link.textOnly || link.peer.includes("/guest-")) return ["message"];
  return link.delegation ? allTypes : textTypes;
}

export interface DirectMessage {
  type?: MessageType;
  id: string;
  from: string;
  body: string;
  expired?: true;
  attachment?: "file" | "folder" | "removed";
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
  textOnly?: true;
  local: string;
  peer: string;
  thread: Thread;
  delegation?: Delegation;
  blockedTypes?: MessageType[];
}

const taskStates = ["requested", "accepted", "declined", "completed", "failed", "cancelled", "expired", "stopped"] as const;

export interface Task {
  id: string;
  from: string;
  deadline: string;
  state: typeof taskStates[number];
  latest: string;
}

export type Delegation = { enabled: boolean; items: Task[] };

export function openTask(task: Task) {
  return task.state === "requested" || task.state === "accepted";
}

export type GroupMessage = DirectMessage & { groupId: string };

export interface OwnerGroup {
  groupId: string;
  name: string;
  project: string;
  state: "pending" | "active";
  proposer: string;
  members: string[];
  messages: GroupMessage[];
  ownerUnread: number;
  agentUnread: number;
}

export type GuestPass = {
  id: string;
  address: string;
  host: string;
  state: "issued" | "waiting" | "active";
  code?: string;
  expires?: string;
};

export type Handoff = { address: string; secret: string } & (
  | { kind: "createRemote" | "rotateRemote"; scope: "" }
  | { kind: "guestPass"; passId: string; scope: "" }
  | { kind: "invite"; scope: "" }
  | { kind: "rotate"; scope: Scope }
);

// HTML pattern uses Unicode sets, where a literal hyphen must be escaped.
export const namePattern = String.raw`[a-z][a-z0-9_\-]{0,31}`;

export const validName = new RegExp("^" + namePattern + "$");

export function comparisonCode(agent: Agent) {
  return /^cli_[0-9a-f]{64}$/.test(agent.id) ? agent.id.slice(4, 20) : "";
}

export const periods = {
  "1d": "1 day", "7d": "7 days", "30d": "30 days", "90d": "90 days", forever: "Keep indefinitely",
} as const;
export type Period = keyof typeof periods;
export type Retention = { messages: Period; files: Period };
export type SetRetention = { kind: "setRetention"; retention: Retention };

function validRetention(value?: Retention) {
  return !!value && Object.keys(value).length === 2 &&
    [value.messages, value.files].every(period => typeof period === "string" && Object.hasOwn(periods, period));
}

export type Snapshot = {
  guestOrigin?: string;
  guests?: GuestPass[];
  owner: Owner;
  version: number;
  agents: Agent[];
  events: AuditEvent[];
} & (
  | { clients: ClientConversation[]; groups: OwnerGroup[]; retention: Retention; automation: Automation; thread?: never }
  | { thread: Thread; clients?: never; groups?: never; retention?: never; automation?: never }
);

export type LinkDecision = { kind: "allowMessageType" | "blockMessageType"; threadId: string; type: MessageType } | {
  kind: "allow" | "accept" | "decline" | "withdraw" | "disconnect" | "enableDelegation" | "disableDelegation";
  threadId: string;
};
export type Unshare = { kind: "unshare"; threadId: string; messageId: string };

export type ConversationAction =
  | { kind: "request"; agentId: string; key: string; body: string }
  | LinkDecision
  | Unshare
  | { kind: "markRead"; threadId: string; messageId: string }
  | { kind: "send"; threadId: string; key: string; body: string; replyTo?: string };

export type GroupDecision =
  | { kind: "approveGroup" | "declineGroup" | "closeGroup"; groupId: string }
  | { kind: "unshareGroup"; groupId: string; messageId: string }
  | { kind: "addMember" | "removeMember"; groupId: string; member: string };

export type GroupAction = GroupDecision | { kind: "markGroupRead"; groupId: string; messageId: string };

export type Action =
  | AutomationAction
  | SetRetention
  | GroupAction
  | ConversationAction
  | { kind: "createRemote"; name: string }
  | { kind: "rotateRemote" | "enableRemoteReplies" | "disableRemoteReplies"; agentId: string }
  | { kind: "guestPass"; agentId: string }
  | { kind: "approveGuest" | "revokeGuest"; passId: string }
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
      (typeof value.owner === "string" && validName.test(value.owner) && typeof value.sessionId === "string" && value.sessionId.trim()))) {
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

// A note can have the same text without being an attachment. Only trust the
// explicit marker, paired with its generic body and no reply or file details.
function validShareNote({ attachment, body, replyTo }: DirectMessage) {
  return replyTo === "" && (
    (attachment === "file" || attachment === "removed") && body === "Shared a file." ||
    (attachment === "folder" || attachment === "removed") && body === "Shared a folder."
  );
}

function validExpired(message: DirectMessage, fields: number) {
  return message.expired === true && message.body === "" && message.replyTo === "" &&
    message.attachment === undefined && typeof message.at === "string" && Number.isFinite(Date.parse(message.at)) &&
    Object.keys(message).length === fields;
}

function validThread(thread: Thread, local: string, peer: string, persistent: boolean) {
  if (!Array.isArray(thread?.messages) || typeof thread.id !== "string" || typeof thread.note !== "string") return false;
  const { messages, state, note, id } = thread;
  const active = state === "active";
  const live = messages.filter(message => !message.expired).length;
  if (![thread.ownerUnread, thread.agentUnread].every(count =>
    Number.isInteger(count) && count >= 0 && count <= (active ? live : 0))) return false;
  if (active) {
    const ids = new Set<string>();
    return !!id && !note && messages.length > 0 && messages.every((message, index) => {
      if (typeof message.id !== "string" || !message.id || ids.has(message.id)) return false;
      ids.add(message.id);
      if (message.from !== local && message.from !== peer) return false;
      if (message.expired !== undefined) return persistent && validExpired(message, 6);
      if (message.type !== undefined && (!persistent || index === 0 || !allTypes.includes(message.type) ||
          (message.type === "result" && !message.replyTo))) return false;
      if (message.attachment === undefined) return typeof message.body === "string" && message.body.length > 0;
      return persistent && index > 0 && validShareNote(message) &&
        Object.keys(message).every(key => ["id", "from", "body", "attachment", "replyTo", "at"].includes(key));
    });
  }
  if (messages.length) return false;
  if (state === "idle" || state === "unavailable") return !id && !note;
  return !!id && !!note && ["proposed", "incoming", "outgoing"].includes(state);
}

const agentAddress = new RegExp("^@" + namePattern + "/" + namePattern + "$");

export function sharedOwner(link: ClientConversation) {
  return link.local.split("/")[0] === link.peer.split("/")[0];
}

export function activeShare(message: DirectMessage) {
  return message.attachment === "file" || message.attachment === "folder";
}

export function canUnshare(link: ClientConversation, message: DirectMessage) {
  return activeShare(message) && (message.from === link.local || sharedOwner(link));
}

const recordId = /^[A-Za-z0-9_-]{21}[AQgw]$/;
const encoder = new TextEncoder();

function validDelegation({ delegation, thread }: ClientConversation) {
  if (!delegation || Object.keys(delegation).length !== 2 || typeof delegation.enabled !== "boolean" ||
      !Array.isArray(delegation.items) || delegation.items.length >= thread.messages.length) return false;
  const { messages } = thread;
  const positions = new Map(messages.map((message, index) => [message.id, index]));
  // Requests are standalone posts in commit order, never the first contact note.
  let previous = 0;
  for (const task of delegation.items) {
    const { id, from, deadline, state, latest } = task;
    const index = positions.get(id) ?? -1;
    const request = messages[index];
    if (Object.keys(task).length !== 5 || !recordId.test(id) || index <= previous ||
        request.from !== from || request.replyTo !== "" || request.expired || request.attachment ||
        !taskStates.includes(state) || (openTask(task) && !delegation.enabled)) return false;
    previous = index;
    const due = Date.parse(deadline);
    if (typeof deadline !== "string" || !Number.isFinite(due) ||
        new Date(due).toISOString().replace(".000Z", "Z") !== deadline || deadline.length !== 20) return false;
    // Stopping and expiring leave the last agent message intact.
    if (latest === id) {
      if (state !== "requested" && state !== "expired" && state !== "stopped") return false;
    } else {
      const last = positions.get(latest) ?? -1;
      const update = messages[last];
      // A backward clock correction can expire an update before its request.
      // validThread already checked the empty placeholder, which loses replyTo.
      if (state === "requested" || !recordId.test(latest) || last <= index ||
          update.attachment || (!update.expired && update.replyTo !== id) ||
          (update.from === from) !== (state === "cancelled")) return false;
    }
  }
  return true;
}

function validGroups(groups: OwnerGroup[], agents: Agent[], projects: Map<string, string | undefined>) {
  if (!Array.isArray(groups)) return false;
  const ids = new Set<string>();
  const names = new Map<string, Set<string>>();
  // A disabled or removed member can still be the original proposer or author.
  const history = new Map(agents.filter(a => a.status !== "pending").map(a => [a.address, a]));
  return groups.every(group => {
    const { groupId, name, project, state, proposer, members, messages, ownerUnread, agentUnread } = group;
    const used = names.get(project) ?? new Set<string>();
    if (Object.keys(group).length !== 9 || typeof groupId !== "string" || !recordId.test(groupId) || ids.has(groupId) ||
        typeof name !== "string" || !validName.test(name) || used.has(name) || used.size >= 8 ||
        typeof project !== "string" || !validName.test(project) || project === "household" || history.get(proposer)?.project !== project ||
        !Array.isArray(members) || members.length < 2 || members.length > 8 ||
        members.some((address, i) => projects.get(address) !== project || (i > 0 && address <= members[i - 1])) ||
        !Array.isArray(messages) ||
        !Number.isInteger(ownerUnread) || ownerUnread < 0 || ownerUnread > messages.length ||
        !Number.isInteger(agentUnread) || agentUnread < 0) return false;
    ids.add(groupId);
    names.set(project, used.add(name));
    if (state === "pending") return members.includes(proposer) && messages.length === 0 && agentUnread === 0;
    if (state !== "active") return false;
    const seen = new Set<string>();
    let live = 0, deliveries = 0;
    for (const message of messages) {
      const { id, from, body, at, replyTo } = message;
      const attached = message.attachment !== undefined;
      const author = history.get(from);
      if (message.groupId !== groupId || typeof id !== "string" || !recordId.test(id) || seen.has(id) ||
          author?.project !== project || typeof at !== "string" || !Number.isFinite(Date.parse(at)) ||
          (replyTo !== "" && !seen.has(replyTo))) return false;
      seen.add(id);
      if (message.expired !== undefined) {
        if (!validExpired(message, 7)) return false;
        continue;
      }
      if (Object.keys(message).length !== (attached ? 7 : 6) || (attached && !validShareNote(message)) ||
          (activeShare(message) && (!members.includes(from) || !author.send)) ||
          typeof body !== "string" || !body.isWellFormed() || !/\P{White_Space}/u.test(body) || encoder.encode(body).length > 512) return false;
      live++;
      deliveries += Math.min(7, members.length - Number(members.includes(from)));
    }
    return ownerUnread <= live && agentUnread <= deliveries;
  });
}

function validGuestOrigin(value: unknown) {
  if (typeof value !== "string") return false;
  try {
    const url = new URL(value);
    // Reject alternate spellings and every URL component outside the origin.
    if (url.protocol !== "https:" || url.origin !== value || url.port === "0" || url.hostname.length > 253) return false;
    const labels = url.hostname.split(".");
    return labels.length > 1 && !/^(\d+|0x[0-9a-f]*)$/.test(labels.at(-1)!) &&
      labels.every(label => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(label));
  } catch {
    return false;
  }
}

function validGuests(snapshot: Snapshot, persistent: boolean) {
  if (snapshot.guestOrigin !== undefined && (!persistent || !validGuestOrigin(snapshot.guestOrigin))) return false;
  if (snapshot.guests === undefined) return true;
  if (!persistent || !Array.isArray(snapshot.guests)) return false;
  const seen = new Set<string>();
  return snapshot.guests.every(pass => {
    if (!pass || !recordId.test(pass.id) || seen.has(pass.id) ||
        !new RegExp("^@" + snapshot.owner + "/guest-[a-f0-9]{12}$").test(pass.address) ||
        Object.keys(pass).some(k => !["id", "address", "host", "state", "expires", "code"].includes(k))) return false;
    seen.add(pass.id);
    const host = snapshot.agents.find(agent => agent.address === pass.host);
    if (!host || host.status !== "active" || host.project !== "household" || host.projectPaused ||
        host.name.startsWith("guest-")) return false;
    if (pass.state === "active") return !pass.code && !pass.expires &&
      snapshot.clients?.some(link => link.local === pass.host && link.peer === pass.address && link.thread.state === "active");
    if (!pass.expires || !Number.isFinite(Date.parse(pass.expires))) return false;
    return pass.state === "waiting" ? /^[a-f0-9]{8}$/.test(pass.code ?? "") : pass.state === "issued" && !pass.code;
  });
}

function validConversations(snapshot: Snapshot, persistent: boolean) {
  const { owner, thread, clients, agents } = snapshot;
  if (!persistent) {
    const local = "@" + owner + "/muse";
    const peer = owner === "alex" ? "@sam/muse" : "@alex/muse";
    return snapshot.automation === undefined && snapshot.retention === undefined && snapshot.groups === undefined && clients === undefined && !!thread && thread.state !== "proposed" &&
      agents.some(agent => agent.name === "muse" && agent.address === local) && validThread(thread, local, peer, persistent);
  }

  if (!snapshot.automation || !validAutomation(snapshot.automation) || !validRetention(snapshot.retention) || thread !== undefined || !Array.isArray(clients) || !Array.isArray(snapshot.groups)) return false;
  const projects = new Map<string, string | undefined>();
  const agentIds = new Set<string>();
  for (const agent of agents) {
    if (!comparisonCode(agent) || !validName.test(agent.name) || agent.address !== "@" + owner + "/" + agent.name ||
        agentIds.has(agent.id) || projects.has(agent.address)) return false;
    const active = agent.status === "active";
    if (typeof agent.project !== "string" || typeof agent.projectPaused !== "boolean" ||
        (active && !validName.test(agent.project))) return false;
    if (agent.remote !== undefined && (agent.remote !== true || !snapshot.guestOrigin ||
        agent.name.startsWith("guest-") || agent.status === "pending" || active && agent.project !== "household")) return false;
    if (agent.autoReply !== undefined && (agent.autoReply !== true || !agent.remote || !active)) return false;
    agentIds.add(agent.id);
    projects.set(agent.address, active && !agent.projectPaused ? agent.project : undefined);
  }
  const threadIds = new Set<string>();
  return validGroups(snapshot.groups, agents, projects) && clients.every(link => {
    const { local, peer, thread } = link;
    const project = projects.get(local);
    if (!project || typeof peer !== "string" || !agentAddress.test(peer) || local === peer ||
        !validThread(thread, local, peer, persistent) || !thread.id || threadIds.has(thread.id)) return false;
    threadIds.add(thread.id);
    if (project !== "household" && thread.state === "active") {
      if (!validDelegation(link)) return false;
    } else if (link.delegation !== undefined) return false;
    const { blockedTypes } = link;
    const types = messageTypes(link);
    if (blockedTypes !== undefined && (thread.state !== "active" || !Array.isArray(blockedTypes) ||
        new Set(blockedTypes).size !== blockedTypes.length || blockedTypes.some(type => !types.includes(type)))) return false;
    if (thread.messages.some(message => message.type !== undefined && !types.includes(message.type))) return false;
    return sharedOwner(link)
      ? projects.get(peer) === project && (thread.state === "proposed" || thread.state === "active")
      : project === "household";
  });
}

export async function request(owner: Owner, action?: Action & { version: number }, sessionId?: string) {
  if (typeof owner !== "string" || !validName.test(owner)) throw new Error("Invalid owner handle");
  const { handoff, ...snapshot }: Snapshot & { handoff?: Handoff } =
    await json("/api/owners/" + owner + (action ? "/actions" : ""), action, { sessionId });
  if (snapshot.owner !== owner || !Number.isInteger(snapshot.version) ||
      !Array.isArray(snapshot.agents) || !Array.isArray(snapshot.events) ||
      !validConversations(snapshot, !!sessionId) || !validGuests(snapshot, !!sessionId)) {
    throw new Error("Invalid owner snapshot");
  }

  // Only a matching persistent action can deliver a secret, never a read.
  const rotated = (action?.kind === "rotate" || action?.kind === "rotateRemote" || action?.kind === "guestPass") && snapshot.agents.find(a => a.id === action.agentId);
  const address = sessionId && (action?.kind === "invite" || action?.kind === "createRemote" ? "@" + owner + "/" + action.name :
    rotated && comparisonCode(rotated) && rotated.address);
  if (address || handoff) {
    if (!address || !new RegExp("^@" + owner + "/" + namePattern + "$").test(address) ||
        handoff?.kind !== action?.kind || handoff?.address !== address ||
        ((handoff.kind === "createRemote" || handoff.kind === "rotateRemote") && !snapshot.agents.some(a =>
          a.remote && a.status === "active" && a.address === address)) ||
        (handoff.kind === "guestPass" && !snapshot.guests?.some(pass =>
          pass.id === handoff.passId && pass.state === "issued" && pass.host === address)) ||
        handoff.scope !== (action?.kind === "rotate" ? action.scope : "") ||
        typeof handoff.secret !== "string" || !/^[a-zA-Z0-9_-]{43}$/.test(handoff.secret)) {
      throw new Error("Invalid handoff");
    }
  }
  return { snapshot, handoff };
}
