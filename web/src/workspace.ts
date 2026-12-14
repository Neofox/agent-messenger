import { limitFields, validLimits } from "./automation";
import { batch, createSignal, onCleanup, onMount } from "solid-js";
import { createStore } from "solid-js/store";
import { activeShare, canUnshare, validName, json, messageTypes, parseSession, request, type Delegation, type Handoff, type Session, type SignedIn, type Action, type Agent, type AuditEvent, type GroupAction, type GuestPass, type Owner, type OwnerGroup, type Snapshot, type Thread } from "./api";

export function initialOwner(search: string): Owner {
  return new URLSearchParams(search).get("owner") === "sean" ? "sean" : "jerome";
}

export const groups = ["pending", "active", "disabled"] as const;

export function roster(agents: Agent[], query: string) {
  const term = query.trim().toLowerCase();
  if (term === "#") return [];
  const projectOnly = term.startsWith("#");
  const project = projectOnly ? term.slice(1) : term;
  return agents.filter(agent => agent.project === project || (!projectOnly && agent.address.includes(term)))
    .sort((a, b) => groups.indexOf(a.status) - groups.indexOf(b.status));
}

export function taskEvent(event: AuditEvent) {
  return event.kind === "delegation_enabled" || event.kind === "delegation_disabled" || event.kind === "task_expired";
}

export function activity(events: AuditEvent[], agent?: Agent) {
  // Invites precede agent IDs. Names stay reserved within an owner.
  return events.filter(event => !agent ||
    (taskEvent(event) && event.scope === agent.name) ||
    (event.agentId ? event.agentId === agent.id : event.name === agent.name)).reverse();
}

// Audit events are append-only. A new invitation or rotation can invalidate
// the displayed secret without changing the roster or the enabled scopes.
export function currentHandoff(value: Handoff, before?: Snapshot, next?: Snapshot) {
  if (!before || !next || before.owner !== next.owner || next.version < before.version ||
      next.events.length - before.events.length !== next.version - before.version) return false;
  const changes = next.events.slice(before.events.length);
  const agent = next.agents.find(a => a.address === value.address);
  if (value.kind === "guestPass") {
    return !!next.guests?.some(pass => pass.id === value.passId && pass.state === "issued" && pass.host === value.address);
  }
  if (value.kind === "invite") {
    return !agent && !changes.some(event => (event.kind === "invited" || event.kind === "claimed") &&
      "@" + next.owner + "/" + event.name === value.address);
  }
  if (value.kind !== "rotate") {
    return agent?.status === "active" && !!agent.remote && next.guestOrigin === before.guestOrigin &&
      before.agents.some(a => a.id === agent.id && a.remote) &&
      !changes.some(event => event.agentId === agent.id && event.kind === "remote_rotated");
  }
  return agent?.status === "active" && agent[value.scope] &&
    before.agents.some(a => a.address === value.address && a.id === agent.id) &&
    !changes.some(event => event.agentId === agent.id && (event.kind === "disabled" ||
      (event.scope === value.scope && (event.kind === "rotated" || event.kind === "revoked"))));
}

export const nameHint = "Use 1–32 lowercase letters, numbers, hyphens or underscores. Start with a letter.";

export function inviteError(name: string, agents: Agent[]) {
  if (!name) return "Enter an agent name.";
  if (name.startsWith("guest-")) return "Names starting with guest- are reserved for guest passes.";
  if (name.length > 32) return "Shorten the name to 32 characters or fewer.";
  if (!validName.test(name)) return "Use the name format shown above.";
  const existing = agents.find(agent => agent.name === name);
  if (existing?.status === "disabled") return "This address is permanently reserved.";
  return existing ? "This address is already in use." : "";
}

export function projectError(name: string, projects: ReadonlyMap<string, boolean>) {
  if (!name) return "Enter a private project name.";
  if (name === "household") return "Household is shared. Choose a different private name.";
  if (!validName.test(name)) return "Use the name format shown above.";
  return projects.has(name) ? "This project already exists. Select it from the list." : "";
}

export function projectLabel(project: string) {
  return project === "household" ? "Household" : project;
}

export function contactProject(agents: Agent[], local: string) {
  return agents.find(agent => agent.address === local)?.project;
}

export function muse(snapshot: Snapshot) {
  return snapshot.agents.find(agent => agent.name === "muse")!;
}

export function attention(snapshot: Snapshot) {
  let requests = 0, messages = 0, agents = 0;
  const threads = snapshot.thread ? [snapshot.thread] : snapshot.clients.map(link => link.thread);
  for (const thread of threads) {
    if (thread.state === "proposed" || thread.state === "incoming") requests++;
    if (thread.state === "active") {
      messages += thread.ownerUnread;
      agents += thread.agentUnread;
    }
  }
  return { requests, messages, needsYou: requests + messages, agents };
}

export function groupAttention(snapshot: Snapshot) {
  let requests = 0, messages = 0, agents = 0;
  for (const group of snapshot.groups ?? []) {
    if (group.state === "pending") requests++;
    messages += group.ownerUnread;
    agents += group.agentUnread;
  }
  return { requests, messages, needsYou: requests + messages, agents };
}

export function canHostGuest(agent: Agent) {
  return agent.status === "active" && agent.project === "household" && !agent.projectPaused &&
    agent.read && agent.send && !agent.name.startsWith("guest-");
}

function guestThread(snapshot: Snapshot, pass: GuestPass) {
  return snapshot.clients?.find(link => link.local === pass.host && link.peer === pass.address)?.thread;
}

export function guestProgress(snapshot: Snapshot, pass: GuestPass) {
  if (pass.state === "issued") return "Invited";
  const messages = guestThread(snapshot, pass)?.messages ?? [];
  // The fixed introduction is always first, even after it becomes an expired placeholder.
  const sent = (address: string) => messages.some((message, index) =>
    index > 0 && !message.expired && message.from === address);
  const guest = sent(pass.address);
  if (sent(pass.host)) return guest ? "Messages exchanged" : "Host sent text";
  return guest ? "Guest sent text" : "Room open";
}

export function guestAttention(snapshot: Snapshot) {
  const active = snapshot.guests?.filter(pass => pass.state === "active") ?? [];
  const joined = active.filter(pass => {
    const room = guestThread(snapshot, pass);
    // The first message is the join notice. In a guest room the owner’s read
    // cursor covers both senders, so an unread intro means every live text is unread.
    return room && room.ownerUnread > 0 && !room.messages[0].expired &&
      room.ownerUnread === room.messages.filter(message => !message.expired).length;
  });
  const notice = joined.length === 1 ? `Guest joined ${joined[0].host}. See Messages.`
    : joined.length ? `${joined.length} guests joined. See Messages.` : "";
  return { active: active.length, notice };
}

export function eligibleMembers(agents: Agent[], group: OwnerGroup) {
  if (group.state !== "active" || group.members.length >= 8) return [];
  return agents.filter(a => a.status === "active" && !a.projectPaused && a.project === group.project &&
    !group.members.includes(a.address)).map(a => a.address).sort();
}

function applicable(snapshot: Snapshot, action: GroupAction) {
  const group = snapshot.groups?.find(item => item.groupId === action.groupId);
  if (!group) return false;
  if (group.state === "pending") return action.kind === "approveGroup" || action.kind === "declineGroup";
  switch (action.kind) {
    case "addMember": return eligibleMembers(snapshot.agents, group).includes(action.member);
    case "removeMember": return group.members.includes(action.member);
    case "markGroupRead": return group.ownerUnread > 0 && group.messages.findLast(message => !message.expired)?.id === action.messageId;
    case "unshareGroup": return group.messages.some(m => m.id === action.messageId && activeShare(m));
    case "closeGroup": return true;
    default: return false;
  }
}

function sameGroup(a: OwnerGroup, b?: OwnerGroup) {
  return a.groupId === b?.groupId && a.name === b.name && a.project === b.project && a.state === b.state &&
    a.proposer === b.proposer && a.members.length === b.members.length && a.members.every((m, i) => m === b.members[i]) &&
    a.messages.length === b.messages.length && a.messages.every((m, i) => {
      const old = b.messages[i];
      return m.id === old.id && m.from === old.from && m.at === old.at && m.body === old.body &&
        m.replyTo === old.replyTo && m.attachment === old.attachment && m.expired === old.expired;
    });
}

function sameDelegation(a?: Delegation, b?: Delegation) {
  if (!a || !b) return a === b;
  return a.enabled === b.enabled && a.items.length === b.items.length && a.items.every((task, i) => {
    const old = b.items[i];
    return task.id === old.id && task.from === old.from && task.state === old.state &&
      task.deadline === old.deadline && task.latest === old.latest;
  });
}

function sameThread(a: Thread, b?: Thread) {
  return a.id === b?.id && a.state === b.state && a.note === b.note && a.messages.length === b.messages.length &&
    a.messages.every((message, index) => {
      const old = b.messages[index];
      return message.id === old.id && message.from === old.from && message.attachment === old.attachment &&
        message.type === old.type && message.expired === old.expired && message.body === old.body && message.replyTo === old.replyTo;
    });
}

function unread({ ownerUnread, agentUnread }: Thread | OwnerGroup) {
  return { ownerUnread, agentUnread };
}

function checkMessages(kind: Action["kind"]) {
  return ["send", "request", "allow", "accept", "withdraw", "decline", "disconnect",
    "enableDelegation", "disableDelegation", "allowMessageType", "blockMessageType", "markRead", "unshare"].includes(kind);
}

export function compose(snapshot: Snapshot, body: string, replyTo: string) {
  const { thread } = snapshot;
  if (!thread) return;
  const local = muse(snapshot);
  if (!local.send) return;
  const key = crypto.randomUUID();
  if (thread.state === "idle") return { kind: "request", agentId: local.id, key, body } as const;
  if (thread.state !== "active") return;
  // The strict HTTP decoder rejects present but empty optional strings.
  return { kind: "send", threadId: thread.id, key, body, ...(replyTo && { replyTo }) } as const;
}

const encoder = new TextEncoder();

export function measureMessage(body: string) {
  const bytes = encoder.encode(body).length;
  // Match Go's Unicode whitespace rules, including U+0085.
  if (!/\P{White_Space}/u.test(body)) return { bytes, error: "Enter some text." };
  if (!body.isWellFormed()) return { bytes, error: "Remove the invalid character." };
  if (bytes > 512) return { bytes, error: "Shorten the text to 512 bytes or fewer." };
  return { bytes, error: "" };
}

const changedSession = "Your session ended or changed in another tab.";

export function createSession() {
  const [session, setSession] = createSignal<Session>();
  const [error, setError] = createSignal("");
  const [notice, setNotice] = createSignal("");
  let generation = 0;
  let mode: Session["mode"] | undefined;
  let interrupted = false;

  // An automatic check can replace the sign-in screen before the owner sees
  // the warning. Carry only a boolean across checks, never an action or owner.
  function rememberChange(pending?: Action["kind"], sessionChanged = true) {
    interrupted ||= !!pending;
    if (!interrupted) return "";
    let where = "Groups, Messages or Activity";
    if (pending && !sessionChanged) {
      where = ["approveGroup", "declineGroup", "closeGroup", "addMember", "removeMember", "markGroupRead", "unshareGroup"].includes(pending)
        ? "Groups" : checkMessages(pending) ? "Messages" : "Activity";
    }
    return ` Your change may have been saved. Check ${where} in the original account before trying again.`;
  }

  function deny(failure: unknown, pending?: Action["kind"]) {
    generation++;
    setSession(undefined);
    const hint = rememberChange(pending, failure === 401);
    if (hint) {
      const reason = failure === 401 ? changedSession + " " : "";
      setError(reason + "Retry only checks your session." + hint);
      return;
    }
    setError(failure === 401 ? changedSession + " Check the current session before continuing."
      : "Couldn’t verify your session. Check that the local service is running and retry.");
  }

  // A write may begin or finish while a background check is in flight.
  // Read its status at the point of failure, before the workspace unmounts.
  async function check(pendingChange?: () => Action["kind"] | undefined) {
    const visit = ++generation;
    const previous = session();
    setError("");
    try {
      const next = parseSession(await json("/api/session"));
      if (visit !== generation) return;
      if (mode && mode !== next.mode) return deny(401, pendingChange?.());
      mode = next.mode;
      if (previous?.mode === "accounts" && next.mode === "accounts") {
        if (previous.sessionId === next.sessionId && previous.owner === next.owner) return;
        if (next.owner) return deny(401, pendingChange?.());
        setNotice("Your session ended. Sign in again to continue." + rememberChange(pendingChange?.()));
      } else if (interrupted && next.mode === "accounts" && !next.owner) {
        setNotice("Sign in again to continue." + rememberChange());
      } else {
        interrupted = false;
        setNotice("");
      }
      setSession(next);
    } catch (error) {
      if (visit === generation) deny(error, pendingChange?.());
    }
  }

  function login(next: SignedIn) {
    generation++;
    interrupted = false;
    setNotice("");
    setSession(next);
  }

  async function logout(pending?: Action["kind"]) {
    const previous = session();
    if (previous?.mode !== "accounts" || !previous.owner) return;
    const visit = ++generation;
    setSession(undefined);
    try {
      const next = parseSession(await json("/api/auth/logout", {}, { sessionId: previous.sessionId }));
      if (visit !== generation) return;
      if (next.mode !== "accounts" || next.owner) return deny(401, pending);
      setNotice("You’re signed out." + rememberChange(pending));
      setSession(next);
    } catch (error) {
      if (visit !== generation) return;
      const reason = error === 401 ? changedSession : "Sign out couldn’t be confirmed. Retry to check your session and sign out again.";
      setError(reason + rememberChange(pending));
    }
  }
  return { session, check, deny, login, logout, error, notice };
}

// A returning tab may contain a modal, a draft, or a revealed recovery code.
// Conceal it until the newest resume check completes. Quiet interval checks
// leave keyboard focus alone and the demo only needs its regular refresh.
export function watchSession(check?: () => Promise<void>, refresh?: (mode: "resume" | "poll") => Promise<void>) {
  const [concealed, setConcealed] = createSignal(false);
  onMount(() => {
    let attempt = 0;
    let priorFocus: { element: HTMLElement; fallback: HTMLElement | null } | undefined;
    async function resume() {
      const current = ++attempt;
      // Hiding the workspace can blur its controls. Capture once, even when
      // visibilitychange and focus trigger overlapping verification requests.
      if (check && !concealed()) {
        const active = document.activeElement;
        if (active instanceof HTMLElement && active !== document.body) {
          // An earlier refresh can remove the button while hidden. Capture its
          // original heading now so a replacement conversation cannot inherit focus.
          const id = active.dataset.focusFallback;
          priorFocus = { element: active, fallback: id ? document.getElementById(id) : null };
        }
        setConcealed(true);
      }
      if (document.hidden) return;
      if (check) await check();
      if (current !== attempt) return;
      // The same session may now have expired posts or withdrawn requests.
      // Keep the old DOM hidden through the authoritative read as well.
      await refresh?.("resume");
      if (current !== attempt) return;
      setConcealed(false);
      if (priorFocus && document.activeElement === document.body) {
        const { element, fallback } = priorFocus;
        if (element.isConnected) element.focus({ preventScroll: true });
        else if (fallback?.isConnected) fallback.focus();
        else document.querySelector<HTMLElement>("main h1")?.focus();
      }
      priorFocus = undefined;
    }
    const restore = (event: PageTransitionEvent) => { if (event.persisted) void resume(); };
    const timer = check && setInterval(async () => {
      if (document.hidden || concealed()) return;
      const current = attempt;
      await check();
      if (current === attempt && !document.hidden) await refresh?.("poll");
    }, 30000);
    document.addEventListener("visibilitychange", resume);
    window.addEventListener("focus", resume);
    window.addEventListener("pageshow", restore);
    onCleanup(() => {
      attempt++;
      priorFocus = undefined;
      clearInterval(timer);
      window.removeEventListener("pageshow", restore);
      document.removeEventListener("visibilitychange", resume);
      window.removeEventListener("focus", resume);
    });
  });
  return concealed;
}

export type SessionBinding = { sessionId: string; deny: ReturnType<typeof createSession>["deny"] };

export function createWorkspace(initial: Owner, binding?: SessionBinding) {
  const [owner, setOwner] = createSignal(initial);
  const [data, setData] = createStore<{ snapshot?: Snapshot }>({});
  const snapshot = () => data.snapshot;
  const [requestKind, setRequestKind] = createSignal<"load" | "rejected" | Action["kind"]>();
  const busy = () => !!requestKind();
  const saving = () => busy() && requestKind() !== "load";
  function pendingChange() {
    const kind = requestKind();
    return kind === "load" || kind === "rejected" ? undefined : kind;
  }
  const [error, setError] = createSignal("");
  let generation = 0;

  let view = 0;
  function leaveView() {
    view++;
    if (snapshot()) setError("");
  }

  let disposed = false;
  if (binding) onCleanup(() => {
    disposed = true;
    generation++;
    setRequestKind(undefined);
    setData({ snapshot: undefined });
  });

  // A quiet poll must not disable a focused control. A subsequent owner
  // action or resume read supersedes it, including any delayed failure.
  let requestId = 0;
  let active: Promise<Snapshot | undefined> | undefined;
  function load(action?: Action & { version: number }, reveal?: (value: Handoff) => void, quiet = false) {
    if (disposed || busy()) return;
    active = perform(++requestId, action, reveal, quiet);
    return active;
  }

  async function perform(id: number, action?: Action & { version: number }, reveal?: (value: Handoff) => void, quiet = false) {
    const visit = generation;
    const stale = () => visit !== generation || id !== requestId;
    const target = owner();
    const origin = view;
    if (!quiet) {
      setRequestKind(action?.kind ?? "load");
      setError("");
    }
    try {
      let next: Snapshot;
      let handoff: Handoff | undefined;
      try {
        ({ snapshot: next, handoff } = await request(target, action, binding?.sessionId));
      } catch (failure) {
        if (stale() || !action) throw failure;
        // The owner endpoint rejects these writes before committing. Keep
        // edits blocked during reconciliation without reporting an uncertain save.
        if (typeof failure === "number" && [400, 401, 403, 404, 405, 409, 413, 415].includes(failure)) {
          setRequestKind("rejected");
        }
        const deniedGuest = failure === 403 && ["guestPass", "revokeGuest"].includes(action.kind);
        const deniedRemote = failure === 403 && ["createRemote", "rotateRemote", "enableRemoteReplies", "disableRemoteReplies"].includes(action.kind);
        if (binding && failure !== 409 && !deniedGuest && !deniedRemote) throw failure;
        // A failed command can still have committed. Never repeat the POST.
        next = (await request(target, undefined, binding?.sessionId)).snapshot;
        if (stale()) return;
        const destination = checkMessages(action.kind)
          ? "Messages"
          : "the latest activity";
        if (origin === view) setError(deniedRemote
          ? "Couldn’t change this connection. Check the agent name, Household access and delivery stops."
          : deniedGuest
          ? "Guest access could not be changed. Check the pass expiry, the agent’s permissions and any stops in Safety."
          : failure === 409
          ? "Another tab changed this account. Review the latest details before deciding again."
          : `We couldn’t confirm that change. Check ${destination} before trying again.`);
      }
      if (stale()) return;
      // An owner response can finish after a different tab changed the browser cookie.
      if (binding) {
        const session = parseSession(await json("/api/session"));
        if (stale()) return;
        if (session.mode !== "accounts" || session.sessionId !== binding.sessionId || session.owner !== target) throw 401;
      }
      // A restarted demo may have the same event count but different identities.
      const current = snapshot();
      // A profile pins its origin. Never reveal an invitation for a different endpoint.
      if (current && next.guestOrigin !== current.guestOrigin) throw new Error("Guest origin changed");
      if ((action && action.kind !== "markRead" && action.kind !== "markGroupRead") || next.version !== current?.version ||
          (next.automation && limitFields.some(([key]) => next.automation!.limits[key] !== current.automation?.limits[key])) ||
          next.retention?.messages !== current.retention?.messages || next.retention?.files !== current.retention?.files ||
          (next.thread && !sameThread(next.thread, current.thread)) ||
          next.guests?.length !== current.guests?.length ||
          next.groups?.length !== current.groups?.length ||
          next.groups?.some((group, i) => !sameGroup(group, current.groups?.[i])) ||
          next.clients?.length !== current.clients?.length ||
          next.clients?.some((link, i) => {
            const old = current.clients?.[i];
            return link.local !== old?.local || link.peer !== old.peer || !sameThread(link.thread, old.thread) ||
              link.blockedTypes?.join() !== old.blockedTypes?.join() || !sameDelegation(link.delegation, old.delegation);
          }) ||
          next.agents.length !== current.agents.length ||
          next.agents.some((agent, i) => agent.id !== current.agents[i].id)) {
        setData({ snapshot: next });
      } else {
        // Read progress can change without an audit event. Keep the snapshot
        // that binds pending decisions and handoffs, and the focused message.
        batch(() => {
          // Rolling counters and other owners' stops can change without our own audit event.
          if (next.automation) setData("snapshot", "automation", "targets", next.automation.targets);
          if (next.thread) setData("snapshot", "thread", unread(next.thread));
          next.groups?.forEach((group, i) => setData("snapshot", "groups", i, unread(group)));
          next.clients?.forEach(({ thread }, i) => setData("snapshot", "clients", i, "thread", unread(thread)));
        });
      }
      if (handoff && origin === view) reveal?.(handoff);
      return snapshot();
    } catch (failure) {
      if (stale()) return;
      setData({ snapshot: undefined });
      if (binding) {
        binding.deny(failure, pendingChange());
        return;
      }
      setError("Couldn’t load the latest data. Check that the local demo is running, then retry.");
    } finally {
      if (!stale() && !quiet) setRequestKind(undefined);
    }
  }

  function switchOwner(target: Owner) {
    if (binding) return;
    generation++;
    batch(() => {
      setData({ snapshot: undefined });
      setRequestKind(undefined);
      setOwner(target);
    });
    return load();
  }

  function submit(before: Snapshot, action: Action, reveal?: (value: Handoff) => void) {
    // Bind the decision to the exact snapshot shown at confirmation time.
    if (!before || before !== snapshot()) return;
    if (action.kind === "createRemote" && (!binding || !before.guestOrigin || inviteError(action.name, before.agents))) return;
    if (action.kind === "rotateRemote" || action.kind === "enableRemoteReplies" || action.kind === "disableRemoteReplies") {
      const target = before.agents.find(agent => agent.id === action.agentId);
      if (!binding || !before.guestOrigin || !target?.remote || target.status !== "active" ||
          (action.kind !== "rotateRemote" && !!target.autoReply !== (action.kind === "disableRemoteReplies"))) return;
    }
    if (action.kind === "guestPass") {
      const host = before.agents.find(agent => agent.id === action.agentId);
      if (!binding || !host || !canHostGuest(host)) return;
    }
    if (action.kind === "revokeGuest" && (!binding || !before.guests?.some(item => item.id === action.passId))) return;
    if (action.kind === "setAutomationLimits" && (!binding || !validLimits(action.limits))) return;
    if (action.kind === "stopAutomation" || action.kind === "resumeAutomation") {
      const row = before.automation?.targets.find(item => item.scope === action.scope && item.target === action.target);
      if (!binding || !row || row.stopped === (action.kind === "stopAutomation")) return;
    }
    if (action.kind === "setRetention" && !binding) return;
    if (binding && (action.kind === "request" || action.kind === "send")) return;
    if ("groupId" in action && (!binding || !applicable(before, action))) return;
    if (action.kind === "enableDelegation" || action.kind === "disableDelegation") {
      const link = before.clients?.find(pair => pair.thread.id === action.threadId);
      if (!binding || !link?.delegation || link.delegation.enabled !== (action.kind === "disableDelegation")) return;
    }
    if (action.kind === "allowMessageType" || action.kind === "blockMessageType") {
      const link = before.clients?.find(pair => pair.thread.id === action.threadId);
      if (!binding || link?.thread.state !== "active" || !messageTypes(link).includes(action.type) ||
          !!link.blockedTypes?.includes(action.type) !== (action.kind === "allowMessageType")) return;
    }
    if (action.kind === "unshare") {
      const link = before.clients?.find(pair => pair.thread.id === action.threadId);
      const message = link?.thread.messages.find(item => item.id === action.messageId);
      if (!link || !message || !canUnshare(link, message)) return;
    }
    return load({ ...action, version: before.version }, reveal);
  }

  return {
    owner, snapshot, busy, saving, pendingChange, error, leaveView, view: () => view, visit: () => generation,
    refresh: (quiet = false) => load(undefined, undefined, quiet), settled: () => active, switchOwner, submit,
  };
}

export function createStatus() {
  const [message, setMessage] = createSignal("");
  let timer: ReturnType<typeof setTimeout> | undefined;
  function announce(text: string) {
    clearTimeout(timer);
    setMessage(text);
    if (text) timer = setTimeout(() => setMessage(""), 4000);
  }
  onCleanup(() => clearTimeout(timer));
  return [message, announce] as const;
}
