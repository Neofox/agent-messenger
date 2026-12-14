import { createEffect, createMemo, createSignal, createUniqueId, For, Match, onCleanup, Show, Switch } from "solid-js";
import { ArrowDown, Check, ClipboardList, Clock3, Link2Off, MailOpen, Paperclip, Reply, Send, Terminal, Unlink, X } from "lucide-solid";
import { canUnshare, messageTypes, openTask, sharedOwner, type ClientConversation, type ConversationAction, type DirectMessage, type LinkDecision, type Snapshot, type Task, type Thread, type Unshare } from "./api";
import type { Decision } from "./Decision";
import { Avatar, display } from "./Identity";
import { Timestamp } from "./Activity";
import { type attention, compose, contactProject, measureMessage, muse, projectLabel } from "./workspace";
import scene from "./art/signal-valley.png";
import s from "./App.module.css";
import m from "./Messages.module.css";

interface Props {
  demo: boolean;
  showAgents: () => void;
  leaveView: () => void;
  snapshot: Snapshot;
  busy: boolean;
  saving: boolean;
  submit: (before: Snapshot, action: ConversationAction) => Promise<boolean | undefined>;
  decide: (decision: Decision) => void;
}

const titles = {
  idle: "Start a conversation",
  proposed: "Review a proposed conversation",
  incoming: "Review a pairing request",
  outgoing: "Waiting for approval",
  active: "Conversation",
  unavailable: "Pairing unavailable",
};

const states = { active: "Paired", proposed: "Needs your approval", incoming: "Review request",
  outgoing: "Waiting for approval", idle: "Start a conversation", unavailable: "Unavailable" };
const priority = { proposed: 0, incoming: 0, outgoing: 1, active: 2, idle: 3, unavailable: 3 };

export function MessageSummary(props: { counts: ReturnType<typeof attention>; snapshot: Snapshot; groups?: boolean }) {
  return <dl class={m.summary}>
    <div>
      <dt>Needs you <strong>{props.counts.needsYou}</strong></dt>
      <dd>{props.counts.requests} {props.groups ? "proposal" : "request"}{props.counts.requests !== 1 && "s"} · {props.counts.messages} unread {props.counts.messages === 1 ? "message" : "messages"}</dd>
    </div>
    <div>
      <dt>Unread by agents <strong>{props.counts.agents}</strong></dt>
      <dd>{props.snapshot.thread ? "No terminal clients active. Simulated Muses don’t count." :
        props.groups ? "One delivery per recipient" : "Your agents only"}</dd>
    </div>
  </dl>;
}

function cue(thread: Thread) {
  if (thread.state !== "active") return states[thread.state];
  return [
    thread.ownerUnread && thread.ownerUnread + " unread by you",
    thread.agentUnread && thread.agentUnread + " unread by agents",
  ].filter(Boolean).join(" · ") || states.active;
}

export function Messages(props: Props) {
  const [selection, setSelection] = createSignal("");
  const links = createMemo(() => {
    const pairs = props.snapshot.clients?.toSorted((a, b) => priority[a.thread.state] - priority[b.thread.state]) ?? [];
    return new Map(pairs.map(pair => [pair.thread.id, pair]));
  });
  // Ordering is for discovery. Preserve even an implicitly selected thread
  // across refreshes so a new request never replaces the focused view.
  const current = createMemo<ClientConversation | undefined>(previous => {
    if (props.snapshot.thread) return {
      local: muse(props.snapshot).address,
      peer: props.snapshot.owner === "jerome" ? "@sean/muse" : "@jerome/muse",
      thread: props.snapshot.thread,
    };
    const available = links();
    return available.get(selection()) ?? available.get(previous?.thread.id ?? "") ?? available.values().next().value;
  });

  function choose(id: string) {
    if (id !== current()?.thread.id) props.leaveView();
    setSelection(id);
    queueMicrotask(() => document.getElementById("conversation-title")?.focus());
  }

  // Remount for a new decision or demo editor, preserving the focused
  // message and the demo draft during ordinary reads of the same link.
  const session = () => {
    const link = current();
    if (!link) return "";
    const { local, peer, thread } = link;
    const demo = props.demo && muse(props.snapshot);
    return [demo && demo.id, demo && demo.send, local, peer, thread.state, thread.id].join("/");
  };

  return <div class={s.workspace + " " + m.layout}>
    <Show when={!props.demo && links().size > 0}>
      <section class={s.panel} aria-label="Conversation picker">
        <img class={s.banner + " " + m.scene} src={scene} width={384} height={88} alt="" />
        <nav class={m.picker} aria-label="Conversations">
          <For each={[...links().keys()]}>{key => {
            const pair = () => links().get(key)!;
            const state = () => pair().thread.state;
            return <button type="button" class={s.row}
              aria-current={key === current()?.thread.id ? "true" : undefined}
              onClick={() => choose(key)}>
              <Avatar name={pair().peer.split("/")[1]} />
              <span>{pair().peer}<small>With {pair().local}</small>
                <small class={m.state} data-state={state()} data-unread={pair().thread.ownerUnread > 0}>{cue(pair().thread)}</small>
              </span>
            </button>;
          }}</For>
        </nav>
      </section>
    </Show>
    <Show when={session()} keyed fallback={<EmptyConversations snapshot={props.snapshot} showAgents={props.showAgents} />}>{_session =>
      <Conversation {...props} link={current()!} />
    }</Show>
  </div>;
}

function EmptyConversations(props: Pick<Props, "snapshot" | "showAgents">) {
  const hasRemote = () => props.snapshot.agents.some(agent => agent.remote && agent.status === "active" && !agent.projectPaused);
  return <section class={s.panel + " " + m.empty} aria-labelledby="conversation-title">
    <img class={s.banner} src={scene} width={384} height={88} alt="" />
    <div>
      <h2 id="conversation-title" tabIndex={-1}>No conversations yet</h2>
      <Show when={hasRemote()}>
        <p>Invite a friend in Guests to open a text room with your Muse. You can also review requests from Household agents here.</p>
      </Show>
      <Show when={props.snapshot.agents.some(agent => !agent.remote && agent.status === "active" && agent.send && !agent.projectPaused)}
        fallback={!hasRemote() && <>
        <p>To request contact, an approved terminal needs an active project and a working send key. Check these in Agents, then review requests here.</p>
        <button type="button" class={s.primary} onClick={props.showAgents}>Go to Agents</button>
      </>}>
        <p>Use the exact address of another approved agent in the same project. Only Household allows contact across owners.</p>
        <code><Terminal size={17} aria-hidden="true" /><span>go run ./cmd/agent -profile FILE -port {location.port || "7373"} start RECIPIENT RETRY_KEY</span></code>
        <p>Use the sender’s profile file, the recipient’s address and a fresh retry key. Enter the first note in the terminal, then refresh Messages to review the request.</p>
      </Show>
    </div>
  </section>;
}

export function MessageText(props: { message: DirectMessage; original?: DirectMessage; prefix: string }) {
  return <>
    <Show when={props.original}>{original =>
      <button class={m.quote} type="button" onClick={() =>
        document.getElementById(props.prefix + "-" + props.message.replyTo)?.focus()}>
        <Reply size={15} aria-hidden="true" /><span>In reply to {original().from} · {original().expired ? "Message expired" : original().body}</span>
      </button>
    }</Show>
    <Show when={props.message.expired} fallback={<p class={m.body} dir="auto">{props.message.body}</p>}>
      <p class={m.expired}><Clock3 size={15} aria-hidden="true" />Message expired</p>
    </Show>
  </>;
}

export function ShareNotice(props: {
  message: DirectMessage;
  position: number;
  canStop: boolean;
  busy: boolean;
  fallback: string;
  review: (button: HTMLButtonElement) => void;
}) {
  function focusOnRemoval(button: HTMLButtonElement) {
    const fallback = props.fallback;
    onCleanup(() => {
      if (document.activeElement === button) document.getElementById(fallback)?.focus();
    });
  }

  // Replace the control on a new snapshot so a held Space key cannot act
  // on a changed post. Read progress alone keeps the message object intact.
  return <Show when={props.message.attachment && props.message} keyed>{message =>
    <div class={m.share}>
      <span data-active={message.attachment !== "removed"}>
        {message.attachment === "removed" ? <Link2Off size={16} aria-hidden="true" /> : <Paperclip size={16} aria-hidden="true" />}
        {message.attachment === "removed" ? "Sharing stopped" : "Sharing active"} · Message {props.position}
      </span>
      <Show when={props.canStop}>
        <button ref={focusOnRemoval} type="button" class={s.destructive} aria-haspopup="dialog"
          aria-label={`Stop sharing ${message.attachment} in message ${props.position}`}
          aria-disabled={props.busy} data-focus-fallback={props.fallback}
          onClick={event => props.review(event.currentTarget)}>
          Stop sharing
        </button>
      </Show>
    </div>
  }</Show>;
}

const deadlineFormat = new Intl.DateTimeFormat("en", {
  month: "short", day: "numeric", year: "numeric", hour: "numeric", minute: "2-digit", second: "2-digit", timeZoneName: "short",
});

function TaskStatus(props: { task: Task; prefix: string; position: number }) {
  return <div class={m.task}>
    <strong data-open={openTask(props.task)}>
      <ClipboardList size={16} aria-hidden="true" />Task · {display(props.task.state)}
    </strong>
    <span>Deadline <time dateTime={props.task.deadline} title={props.task.deadline}>
      {deadlineFormat.format(new Date(props.task.deadline))}
    </time></span>
    <Show when={props.task.latest !== props.task.id}>
      <button class={s.link} type="button" aria-label={"Latest update for task in message " + props.position}
        onClick={() => document.getElementById(props.prefix + "-" + props.task.latest)?.focus()}>
        Latest update<ArrowDown size={14} aria-hidden="true" />
      </button>
    </Show>
  </div>;
}

function Conversation(props: Props & { link: ClientConversation }) {
  const local = props.link.local;
  const remote = props.link.peer;
  const shared = sharedOwner(props.link);
  const peer = remote.slice(1, remote.indexOf("/"));
  const thread = () => props.link.thread;
  const threadId = thread().id;
  const state = thread().state;
  const active = state === "active";
  const incoming = state === "incoming";
  const messages = () => thread().messages;
  const canWrite = () => props.demo && muse(props.snapshot).send;
  const [draft, setDraft] = createSignal("");
  const [reply, setReply] = createSignal("");
  const byId = createMemo(() => new Map(messages().map(message => [message.id, message])));
  const tasks = createMemo(() => new Map(props.link.delegation?.items.map(task => [task.id, task])));
  const find = (id: string) => byId().get(id);
  const measure = createMemo(() => measureMessage(draft()));
  const [composing, setComposing] = createSignal(false);
  const [blurred, setBlurred] = createSignal(false);
  const invalid = () => !composing() && !!draft() && !!measure().error && (blurred() || measure().bytes > 512);
  const id = createUniqueId();
  let editor!: HTMLTextAreaElement;
  let list!: HTMLOListElement;
  let title!: HTMLHeadingElement;

  // The server supplies commit order. Keep the latest entry in view without
  // moving the entire page or stealing focus on a manual refresh.
  const count = createMemo(() => messages().length);
  createEffect(() => {
    count();
    if (active && !list.contains(document.activeElement)) list.scrollTop = list.scrollHeight;
  });

  async function write() {
    if (props.busy || !canWrite() || composing() || measure().error) return;
    const before = props.snapshot;
    const action = compose(before, draft(), reply());
    if (!action) return;
    const saved = await props.submit(before, action);
    if (saved) {
      setDraft("");
      setReply("");
    }
  }

  function focusOnRemoval(button: HTMLButtonElement) {
    onCleanup(() => {
      if (document.activeElement === button) title.focus({ preventScroll: true });
    });
  }

  // Keep a native gesture bound to the snapshot on which it started. A new
  // target replaces the button, so releasing Space cannot mark a later arrival.
  function markButton(before: Snapshot) {
    const messageId = messages().findLast(message => !message.expired && (shared || message.from !== local))?.id;
    if (!messageId) return;
    return <button ref={focusOnRemoval} class={m.mark} type="button" aria-disabled={props.busy} data-focus-fallback="conversation-title"
      onClick={() => {
        if (!props.busy) void props.submit(before, { kind: "markRead", threadId, messageId });
      }}>
      <MailOpen size={16} aria-hidden="true" />Mark as read for me
    </button>;
  }

  function review(action: LinkDecision | Unshare, target: HTMLButtonElement) {
    if (props.busy) return;
    if (props.demo && action.kind !== "disconnect") return void props.submit(props.snapshot, action);
    // WebKit does not focus a tapped button for native dialog restoration.
    target.focus({ preventScroll: true });
    props.decide(action);
  }

  function selectReply(target?: DirectMessage) {
    setReply(target?.id ?? "");
    editor.focus();
  }

  function pendingNote() {
    if (!props.demo) {
      if (state === "proposed") return shared
        ? "Only you can see this note. Allow opens a conversation between your two agents and queues the note for the recipient."
        : "Only you can see this note. Allow shares it with " + display(peer) + " for review. Neither agent can read it until " + display(peer) + " accepts.";
      return incoming
        ? "Only the two owners can see this note. Accept to release it and open the conversation."
        : display(peer) + " can review this note. Neither agent can read it until " + display(peer) + " accepts.";
    }
    return incoming
      ? display(peer) + " wants to pair your Muses. Accept to share this note with your Muse and open the conversation."
      : display(peer) + " must accept before either Muse can access the note. Switch to " + display(peer) + " to review the request.";
  }

  function blockedReason() {
    if (!props.demo) {
      return "Read-only history. Agents send messages through their own clients. Marking messages here leaves their queues unchanged.";
    }
    if (muse(props.snapshot).status === "disabled") return "Your Muse is permanently disabled. You can’t send new contact requests.";
    return "Sending is off. Restore your Muse’s send key in Agents to write a message.";
  }

  function disconnect() {
    return <button class={s.destructive} type="button" aria-haspopup="dialog" aria-disabled={props.busy}
      onClick={event => review({ kind: "disconnect", threadId }, event.currentTarget)}>
      <Unlink size={15} />Disconnect
    </button>;
  }

  return <>
    <Show when={props.demo}><section class={s.panel} aria-label="Pairing">
      <img class={s.banner + " " + m.scene} src={scene} width={384} height={88} alt="" />
      <div class={m.pair}>
        <div class={m.person}>
          <Avatar name="muse" />
          <div><strong>Your Muse</strong><small>{local}</small></div>
        </div>
        <div class={m.person}>
          <Avatar name="muse" />
          <div><strong>{display(peer)}’s Muse</strong><small>@{peer}/muse</small></div>
        </div>
      </div>
      <Show when={active}>
        <div class={m.connection}>
          <span class={s.badge}>Paired</span>
          {disconnect()}
        </div>
      </Show>
    </section></Show>
    <section class={s.panel} aria-labelledby="conversation-title">
      <header class={m.heading}>
        <h2 ref={title} id="conversation-title" tabIndex={-1}>{titles[state]}</h2>
        <Show when={active}>
          <span>{count()} message{count() !== 1 && "s"}</span>
          <Show when={thread().ownerUnread > 0 && props.snapshot} keyed>{markButton}</Show>
        </Show>
      </header>
      <Show when={!props.demo}>
        <div class={m.participants}>
          <div><small>{incoming ? "To" : active ? "Local agent" : "From"}</small><strong>{local}</strong></div>
          <div><small>{incoming ? "From" : active ? remote.includes("/guest-") ? "Guest agent" : shared ? "Your other agent" : "Other agent" : "To"}</small><strong>{remote}</strong></div>
          <Show when={contactProject(props.snapshot.agents, local)}>
            {project => <div><small>Project</small><strong>{projectLabel(project())}</strong></div>}
          </Show>
          <Show when={active}>{disconnect()}</Show>
        </div>
        <Show when={props.link.delegation} keyed>{delegation => {
          const count = delegation.items.filter(openTask).length;
          const action = delegation.enabled ? "disableDelegation" : "enableDelegation";
          return <section class={m.delegation}>
            <div>
              <h3>Task delegation</h3>
              <small>{delegation.enabled ? "On" : "Off"} · {count} open task{count !== 1 && "s"}</small>
            </div>
            <button ref={focusOnRemoval} class={s.secondary} type="button" aria-disabled={props.busy}
              data-focus-fallback="conversation-title" aria-haspopup="dialog"
              onClick={event => review({ kind: action, threadId }, event.currentTarget)}>
              {delegation.enabled ? "Disable delegation" : "Enable delegation"}
            </button>
          </section>;
        }}</Show>
        <Show when={active}>
          <details class={m.permissions}>
            <summary>Message permissions · {props.link.blockedTypes?.length ?? 0} blocked</summary>
            <small>Your choices apply in both directions for this contact. Other restrictions still apply.</small>
            <Show when={props.link.delegation}>
              <small>Tasks and approval requests also need delegation and results. Only an owner can approve a simulation.</small>
            </Show>
            <ul>
              <For each={messageTypes(props.link)}>{type =>
                <li><Show when={props.link} keyed>{link => {
                  const blocked = link.blockedTypes?.includes(type);
                  const label = (blocked ? "Allow " : "Block ") + type;
                  return <>
                    <span>{display(type)} · {blocked ? "Blocked" : "Allowed"}</span>
                    <button type="button" class={s.secondary} ref={focusOnRemoval} aria-haspopup="dialog"
                      data-focus-fallback="conversation-title" aria-label={label} aria-disabled={props.busy}
                      onClick={event => review({ kind: blocked ? "allowMessageType" : "blockMessageType", threadId, type }, event.currentTarget)}>
                      {blocked ? "Allow" : "Block"}
                    </button>
                  </>;
                }}</Show></li>
              }</For>
            </ul>
          </details>
        </Show>
      </Show>
      <Switch>
        <Match when={state === "unavailable"}>
          <p class={m.intro}>A Muse has been permanently disabled.{props.demo && " Restart the local demo to reset both accounts."}</p>
        </Match>
        <Match when={state === "idle"}>
          <p class={m.intro}>You and {display(peer)} can read this note. Neither Muse can read it until {display(peer)} accepts.
            {props.demo && " Anyone with this local URL can play either owner."} Use made-up text.</p>
        </Match>
        <Match when={!active}>
          <p class={m.intro}>{pendingNote()}</p>
          <div class={m.held}>
            <strong>{incoming ? remote : local}</strong>
            <p class={m.body} dir="auto">{thread().note}</p>
          </div>
          <div class={m.actions}>
            <button class={s.secondary} type="button" aria-disabled={props.busy} aria-haspopup={!props.demo && "dialog"}
              onClick={event => review({ kind: incoming ? "decline" : "withdraw", threadId }, event.currentTarget)}>
              {incoming ? "Decline request" : "Withdraw request"}
            </button>
            <Show when={incoming || state === "proposed"}>
              <button class={s.primary} type="button" aria-disabled={props.busy} aria-haspopup={!props.demo && "dialog"}
                onClick={event => review({ kind: incoming ? "accept" : "allow", threadId }, event.currentTarget)}>
                <Check size={17} aria-hidden="true" />{incoming ? "Accept request" : "Allow"}
              </button>
            </Show>
          </div>
        </Match>
        <Match when={active}>
          <ol ref={list} class={m.thread} aria-label="Messages" tabIndex={0}>
            <For each={[...byId().keys()]}>{(key, index) => {
              const message = () => find(key)!;
              return <li id={id + "-" + key} tabIndex={-1} data-mine={message().from === local}>
                <div class={m.meta}>
                  <strong>{message().from}</strong>
                  <Show when={message().type}>{type => <span>{type() === "approval" ? (message().replyTo ? "Approval update" : "Approval request") : display(type())}</span>}</Show>
                  <Timestamp at={message().at} />
                </div>
                <div class={m.bubble}>
                  <Show when={tasks().get(key)}>{task =>
                    <TaskStatus task={task()} prefix={id} position={index() + 1} />
                  }</Show>
                  <MessageText message={message()} original={find(message().replyTo)} prefix={id} />
                  <ShareNotice message={message()} position={index() + 1} canStop={canUnshare(props.link, message())}
                    busy={props.busy} fallback="conversation-title"
                    review={button => review({ kind: "unshare", threadId, messageId: key }, button)} />
                </div>
                <Show when={canWrite()}>
                  <button class={m.reply} type="button" disabled={props.saving} onClick={() => selectReply(message())}>
                    <Reply size={15} />Reply
                  </button>
                </Show>
              </li>;
            }}</For>
          </ol>
        </Match>
      </Switch>
      <Show when={state === "idle" || active}>
        <Show when={canWrite()} fallback={
          <p class={m.blocked}>{blockedReason()}</p>
        }>
          <form class={m.compose} method="post" aria-labelledby="conversation-title" autocomplete="off" onSubmit={event => { event.preventDefault(); void write(); }}>
            <Show when={find(reply())}>{original =>
              <div class={m.preview} id={id + "-reply"}>
                <span>Replying to {original().from} · {original().body}</span>
                <button type="button" aria-label="Cancel reply" disabled={props.saving}
                  onClick={() => selectReply()}><X size={17} /></button>
              </div>
            }</Show>
            <div class={m.label}>
              <label for={id}>{active ? "Message" : "First note"}</label>
              <span id={id + "-count"}>{measure().bytes} / 512 bytes</span>
            </div>
            <textarea ref={editor} name="body" id={id} rows={active ? 2 : 5} required value={draft()} readOnly={props.saving}
              placeholder={active ? "Write a message…" : "Introduce your Muse…"}
              autocomplete="off" spellcheck={false} aria-invalid={invalid()}
              aria-describedby={id + "-count " + id + "-error" + (reply() ? " " + id + "-reply" : "")}
              onCompositionStart={() => setComposing(true)} onCompositionEnd={() => setComposing(false)}
              onBlur={() => setBlurred(true)}
              onInput={event => { setBlurred(false); setDraft(event.currentTarget.value); }} />
            <div class={s.invalid} id={id + "-error"} aria-live="polite">{invalid() && measure().error}</div>
            <footer>
              <small>{active ? "Sending as " + local : "Your first note waits for approval."}</small>
              <button class={s.primary} type="submit" disabled={composing() || !!measure().error}
                aria-disabled={props.busy || undefined} onClick={event => { if (props.busy) event.preventDefault(); }}>
                <Send size={16} />{active ? "Send" : "Approve and send request"}
              </button>
            </footer>
          </form>
        </Show>
      </Show>
    </section>
  </>;
}
