import { batch, createSignal, onCleanup } from "solid-js";
import { request, type Action, type Agent, type AuditEvent, type Owner, type Snapshot } from "./api";

export function initialOwner(search: string): Owner {
  return new URLSearchParams(search).get("owner") === "sam" ? "sam" : "alex";
}

export const groups = ["pending", "active", "disabled"] as const;

export function roster(agents: Agent[], query: string) {
  const term = query.trim().toLowerCase();
  return agents.filter(agent => agent.address.includes(term))
    .sort((a, b) => groups.indexOf(a.status) - groups.indexOf(b.status));
}

export function activity(events: AuditEvent[], agent?: Agent) {
  // Invites precede agent IDs. Names stay reserved within an owner.
  return events.filter(event => !agent ||
    (event.agentId ? event.agentId === agent.id : event.name === agent.name)).reverse();
}

// HTML pattern uses Unicode sets, where a literal hyphen must be escaped.
export const namePattern = String.raw`[a-z][a-z0-9_\-]{0,31}`;
export const nameHint = "Use 1–32 lowercase letters, numbers, hyphens or underscores. Start with a letter.";
const validName = new RegExp(`^${namePattern}$`);

export function inviteError(name: string, agents: Agent[]) {
  if (!name) return "Enter an agent name.";
  if (name.length > 32) return "Shorten the name to 32 characters or fewer.";
  if (!validName.test(name)) return "Use the name format shown above.";
  const existing = agents.find(agent => agent.name === name);
  if (existing?.status === "disabled") return "This address is permanently reserved.";
  return existing ? "This address is already in use." : "";
}

export function muse(snapshot: Snapshot) {
  return snapshot.agents.find(agent => agent.name === "muse")!;
}

export function compose(snapshot: Snapshot, body: string, replyTo: string) {
  const key = crypto.randomUUID();
  if (snapshot.thread.state === "idle") {
    return { kind: "request", agentId: muse(snapshot).id, key, body } as const;
  }
  // The strict HTTP decoder rejects present but empty optional strings.
  return { kind: "send", threadId: snapshot.thread.id, key, body, ...(replyTo && { replyTo }) } as const;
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

export function createWorkspace(initial: Owner) {
  const [owner, setOwner] = createSignal(initial);
  const [snapshot, setSnapshot] = createSignal<Snapshot>();
  const [requestKind, setRequestKind] = createSignal<"load" | "save">();
  const busy = () => !!requestKind();
  const saving = () => requestKind() === "save";
  const [error, setError] = createSignal("");
  let generation = 0;

  // Serialize requests within a visit. A switch always starts a fresh visit,
  // even if the user returns to the same owner before an old response arrives.
  async function load(action?: Action & { version: number }) {
    if (busy()) return;
    const visit = generation;
    const target = owner();
    setRequestKind(action ? "save" : "load");
    setError("");
    try {
      let next: Snapshot;
      try {
        next = await request(target, action);
      } catch (failure) {
        if (visit !== generation || !action) throw failure;
        // A failed command can still have committed. Never repeat the POST.
        next = await request(target);
        if (visit !== generation) return;
        const destination = action.kind === "send" || action.kind === "request"
          ? "Messages"
          : "the latest activity";
        setError(failure === 409
          ? "Another tab changed this account. Review the latest details before deciding again."
          : `We couldn’t confirm that change. Check ${destination} before trying again.`);
      }
      if (visit !== generation) return;
      // A restarted demo may have the same event count but different identities.
      const current = snapshot();
      // Disabling an idle peer changes availability without a local audit event.
      if (action || next.version !== current?.version || next.thread.state !== current.thread.state ||
          next.thread.id !== current.thread.id || next.agents.length !== current.agents.length ||
          next.agents.some((agent, i) => agent.id !== current.agents[i].id)) {
        setSnapshot(next);
      }
      return next;
    } catch {
      if (visit !== generation) return;
      setSnapshot(undefined);
      setError("Couldn’t load the latest data. Check that the local demo is running, then retry.");
    } finally {
      if (visit === generation) setRequestKind(undefined);
    }
  }

  function switchOwner(target: Owner) {
    generation++;
    batch(() => {
      setSnapshot(undefined);
      setRequestKind(undefined);
      setOwner(target);
    });
    return load();
  }

  function submit(before: Snapshot, action: Action) {
    // Bind the decision to the exact snapshot shown at confirmation time.
    if (!before || before !== snapshot()) return;
    return load({ ...action, version: before.version });
  }

  return { owner, snapshot, busy, saving, error, visit: () => generation, refresh: () => load(), switchOwner, submit };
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
