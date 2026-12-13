import { createEffect, createMemo, createSignal, createUniqueId, For, Match, onCleanup, Show, Switch } from "solid-js";
import { Check, MailOpen, Plus, Reply, Send, Unlink, X } from "lucide-solid";
import { clientPattern, comparisonCode, type Agent, type ClientConversation, type ConversationAction, type DirectMessage, type Snapshot, type Thread } from "./api";
import type { Decision } from "./Decision";
import { Avatar, display } from "./Identity";
import { Timestamp } from "./Activity";
import { type attention, compose, measureMessage, muse } from "./workspace";
import scene from "./art/signal-valley.png";
import s from "./App.module.css";
import m from "./Messages.module.css";

interface Props {
  demo: boolean;
  leaveView: () => void;
  snapshot: Snapshot;
  busy: boolean;
  saving: boolean;
  submit: (before: Snapshot, action: ConversationAction) => Promise<boolean | undefined>;
  decide: (decision: Decision) => void;
}

const titles = {
  idle: "Start a conversation",
  incoming: "Review a pairing request",
  outgoing: "Waiting for approval",
  active: "Conversation",
  unavailable: "Pairing unavailable",
};

const empty: Thread = { id: "", state: "idle", messages: [], note: "", ownerUnread: 0, agentUnread: 0 };
const states = { active: "Paired", incoming: "Review request", outgoing: "Waiting for approval", idle: "Start a conversation", unavailable: "Unavailable" };

export function MessageSummary(props: { counts: ReturnType<typeof attention>; agents: Agent[] }) {
  const hasClient = () => props.agents.some(agent => agent.status === "active" && comparisonCode(agent));
  return <dl class={m.summary}>
    <div>
      <dt>Needs you <strong>{props.counts.needsYou}</strong></dt>
      <dd>{props.counts.requests} {props.counts.requests === 1 ? "request" : "requests"} · {props.counts.messages} unread {props.counts.messages === 1 ? "message" : "messages"}</dd>
    </div>
    <div>
      <dt>Unread by agents <strong>{props.counts.agents}</strong></dt>
      <dd>{hasClient() ? "Your terminal clients only" : "No terminal clients active"}. Simulated Muses don’t count.</dd>
    </div>
  </dl>;
}

function cue(thread: Thread) {
  if (thread.state !== "active") return states[thread.state];
  return [
    thread.ownerUnread && thread.ownerUnread + " unread by you",
    thread.agentUnread && thread.agentUnread + " unread by agent",
  ].filter(Boolean).join(" · ") || states.active;
}

export function Messages(props: Props) {
  const [selection, setSelection] = createSignal("");
  const clients = () => props.snapshot.clients ?? [];
  const links = createMemo(() => new Map(clients().map(link => [link.thread.id, link])));
  const selected = () => links().get(selection());
  const contact = () => selection() === "new";
  const seeded = (): ClientConversation => ({
    local: muse(props.snapshot).address,
    peer: props.snapshot.owner === "alex" ? "@sam/muse" : "@alex/muse",
    thread: props.snapshot.thread,
  });
  const current = () => contact() ? { ...seeded(), thread: empty } : selected() ?? seeded();
  const currentKey = () => contact() ? "new" : selected()?.thread.id ?? "";

  function choose(id: string) {
    // An expired client link already displays the seeded editor.
    if (id !== currentKey()) props.leaveView();
    setSelection(id);
    queueMicrotask(() => {
      const field = id === "new" && document.getElementById("client-address");
      (field || document.getElementById("conversation-title"))?.focus();
    });
  }

  function created(peer: string) {
    const link = clients().find(item => item.peer === peer);
    if (contact() && link) choose(link.thread.id);
  }

  // A new owner, restarted demo or replacement thread must not inherit even
  // the native textarea's undo history. Ordinary refreshes keep the editor.
  const session = () => {
    const { local, peer, thread } = current();
    return [muse(props.snapshot).id, muse(props.snapshot).send, local, peer, thread.state, thread.id, contact()].join("/");
  };

  return <div class={s.workspace + " " + m.layout}>
    <Show when={!props.demo}>
      <section class={s.panel} aria-label="Conversation picker">
        <img class={s.banner + " " + m.scene} src={scene} width={384} height={88} alt="" />
        <nav class={m.picker} aria-label="Conversations">
          <button class={s.secondary} type="button" aria-current={contact() ? "true" : undefined}
            onClick={() => choose("new")}><Plus size={17} />New contact</button>
          <For each={["", ...links().keys()]}>{key => {
            const pair = () => links().get(key) ?? seeded();
            const state = () => pair().thread.state;
            return <button type="button" class={s.row}
              aria-current={key === currentKey() ? "true" : undefined}
              onClick={() => choose(key)}>
              <Avatar name={pair().peer.split("/")[1]} />
              <span>{pair().peer}<small>Via {pair().local}</small>
                <small class={m.state} data-state={state()} data-unread={pair().thread.ownerUnread > 0}>{cue(pair().thread)}</small>
              </span>
            </button>;
          }}</For>
        </nav>
      </section>
    </Show>
    <Show when={session()} keyed>{_session =>
      <Conversation {...props} link={current()} contact={contact()} clientThreadId={selected()?.thread.id ?? ""} created={created} />
    }</Show>
  </div>;
}

function Conversation(props: Props & {
  link: ClientConversation; contact: boolean; clientThreadId: string; created: (peer: string) => void;
}) {
  const local = props.link.local;
  const remote = props.link.peer;
  const client = props.clientThreadId;
  const terminal = local !== muse(props.snapshot).address;
  const peer = props.snapshot.owner === "alex" ? "sam" : "alex";
  const thread = () => props.link.thread;
  const [address, setAddress] = createSignal("");
  const [addressError, setAddressError] = createSignal("");
  const pattern = clientPattern(props.snapshot.owner);
  const state = thread().state;
  const active = state === "active";
  const incoming = state === "incoming";
  const messages = () => thread().messages;
  const full = () => messages().length >= 50;
  const canWrite = () => !terminal && muse(props.snapshot).send && !full();
  const [draft, setDraft] = createSignal("");
  const [reply, setReply] = createSignal("");
  const find = (id: string) => messages().find(message => message.id === id);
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
    if (active) list.scrollTop = list.scrollHeight;
  });

  async function write() {
    if (props.busy || !canWrite() || composing() || measure().error) return;
    const before = props.snapshot;
    const action = compose(before, draft(), reply(), client, address());
    if (!action) return;
    const saved = await props.submit(before, action);
    if (saved) {
      if (props.contact) props.created(address());
      setDraft("");
      setReply("");
    }
  }

  // Keep a native gesture bound to the snapshot on which it started. A new
  // target replaces the button, so releasing Space cannot mark a later arrival.
  function markButton(before: Snapshot) {
    const threadId = thread().id;
    const messageId = messages().findLast(message => message.from !== local)?.id;
    if (!messageId) return;
    let button!: HTMLButtonElement;
    onCleanup(() => {
      if (document.activeElement === button) title.focus({ preventScroll: true });
    });
    return <button ref={button} class={m.mark} type="button" aria-disabled={props.busy} data-focus-fallback="conversation-title"
      onClick={() => {
        if (!props.busy) void props.submit(before, { kind: "markRead", threadId, messageId });
      }}>
      <MailOpen size={16} aria-hidden="true" />Mark as read for me
    </button>;
  }

  function review(kind: "accept" | "decline" | "withdraw") {
    if (!props.busy) void props.submit(props.snapshot, { kind, threadId: thread().id });
  }

  function selectReply(target?: DirectMessage) {
    setReply(target?.id ?? "");
    editor.focus();
  }

  function pendingNote() {
    if (client) return incoming
      ? "Only the two owners can read this note. Accept to share it with both agents and open the conversation."
      : display(peer) + " must accept before either agent can access this note.";
    return incoming
      ? display(peer) + " wants to pair your Muses. Accept to share this note with your Muse and open the conversation."
      : display(peer) + " must accept before either Muse can access the note." +
        (props.demo ? " Switch to " + display(peer) + " to review the request." : "");
  }

  function blockedReason() {
    if (terminal) return full()
      ? `This conversation is full. Disconnect, then ask ${display(peer)} to send a new request from ${remote}.`
      : "Replies come from the terminal. Use the client’s send key there to reply as " + local + ".";
    if (full()) return "This conversation is full. Disconnect and send a new pairing request to start over.";
    if (muse(props.snapshot).status === "disabled") return "Your Muse is permanently disabled. You can’t send new contact requests.";
    return "Sending is off. Restore your Muse’s send key in Agents to write a message.";
  }

  function disconnect() {
    return <button class={s.destructive} type="button" aria-haspopup="dialog" aria-disabled={props.busy}
      onClick={event => {
        if (props.busy) return;
        // A tap in WebKit doesn't focus the button for native dialog restoration.
        event.currentTarget.focus({ preventScroll: true });
        props.decide({ kind: "disconnect", threadId: thread().id });
      }}>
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
        <h2 ref={title} id="conversation-title" tabIndex={-1}>{props.contact ? "New contact" : titles[state]}</h2>
        <Show when={active}>
          <span>{count()} of 50 messages</span>
          <Show when={thread().ownerUnread > 0 && props.snapshot} keyed>{markButton}</Show>
        </Show>
      </header>
      <Show when={!props.demo}>
        <div class={m.participants}>
          <div><small>{terminal ? "Your terminal client" : "Your Muse"}</small><strong>{local}</strong></div>
          <Show when={!props.contact}>
            <div><small>{display(peer)}’s {remote.endsWith("/muse") ? "Muse" : "terminal client"}</small><strong>{remote}</strong></div>
          </Show>
          <Show when={active}>{disconnect()}</Show>
        </div>
      </Show>
      <Switch>
        <Match when={props.contact}>
          <Show when={canWrite()}>
            <p class={m.intro}>Enter the exact address of {display(peer)}’s terminal client. Only you and {display(peer)} can read the note until {display(peer)} accepts. Use made-up text.</p>
          </Show>
        </Match>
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
            <Show when={incoming} fallback={
              <button class={s.secondary} aria-disabled={props.busy} onClick={() => review("withdraw")}>Withdraw request</button>
            }>
              <button class={s.secondary} aria-disabled={props.busy} onClick={() => review("decline")}>Decline request</button>
              <button class={s.primary} aria-disabled={props.busy} onClick={() => review("accept")}><Check size={17} />Accept request</button>
            </Show>
          </div>
        </Match>
        <Match when={active}>
          <ol ref={list} class={m.thread} aria-label="Messages" tabIndex={0}>
            <For each={messages()}>{message =>
              <li id={id + "-" + message.id} tabIndex={-1} data-mine={message.from === local}>
                <div class={m.meta}>
                  <strong>{message.from}</strong>
                  <Timestamp at={message.at} />
                </div>
                <div class={m.bubble}>
                  <Show when={find(message.replyTo)}>{original =>
                    <button class={m.quote} type="button" onClick={() =>
                      document.getElementById(id + "-" + message.replyTo)?.focus()}>
                      <Reply size={15} /><span>In reply to {original().from} · {original().body}</span>
                    </button>
                  }</Show>
                  <p class={m.body} dir="auto">{message.body}</p>
                </div>
                <Show when={canWrite()}>
                  <button class={m.reply} type="button" disabled={props.saving} onClick={() => selectReply(message)}>
                    <Reply size={15} />Reply
                  </button>
                </Show>
              </li>
            }</For>
          </ol>
        </Match>
      </Switch>
      <Show when={state === "idle" || active}>
        <Show when={canWrite()} fallback={
          <p class={m.blocked}>{blockedReason()}</p>
        }>
          <form class={m.compose} method="post" aria-labelledby="conversation-title" autocomplete="off" onSubmit={event => { event.preventDefault(); void write(); }}>
            <Show when={props.contact}>
              <div class={m.label}><label for="client-address">Client address</label></div>
              <input id="client-address" name="peer" type="text" required pattern={pattern}
                autocomplete="off" autocapitalize="none" autocorrect="off" spellcheck={false}
                aria-invalid={!!addressError()} aria-describedby={id + "-hint " + id + "-address-error"}
                value={address()} readOnly={props.saving}
                onInvalid={event => {
                  event.preventDefault();
                  setAddressError("Enter an exact client address for " + display(peer) + ".");
                  event.currentTarget.focus();
                }}
                onInput={event => {
                  props.leaveView();
                  setAddressError("");
                  setDraft("");
                  setBlurred(false);
                  setAddress(event.currentTarget.value);
                }} />
              <small id={id + "-hint"}>For example, @{peer}/nova. Changing the address clears the note.</small>
              <div class={s.invalid} id={id + "-address-error"} aria-live="polite">{addressError()}</div>
            </Show>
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
            <Show when={"editor-" + address()} keyed>{_target =>
              <textarea ref={editor} name="body" id={id} rows={active ? 2 : 5} required value={draft()} readOnly={props.saving}
                placeholder={active ? "Write a message…" : "Introduce your Muse…"}
                autocomplete="off" spellcheck={false} aria-invalid={invalid()}
                aria-describedby={id + "-count " + id + "-error" + (reply() ? " " + id + "-reply" : "")}
                onCompositionStart={() => setComposing(true)} onCompositionEnd={() => setComposing(false)}
                onBlur={() => setBlurred(true)}
                onInput={event => { setBlurred(false); setDraft(event.currentTarget.value); }} />
            }</Show>
            <div class={s.invalid} id={id + "-error"} aria-live="polite">{invalid() && measure().error}</div>
            <footer>
              <small>{active ? "Sending as " + local : "Up to 50 messages, including this note."}</small>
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
