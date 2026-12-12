import { createEffect, createMemo, createSignal, createUniqueId, For, Match, Show, Switch } from "solid-js";
import { Check, Reply, Send, Unlink, X } from "lucide-solid";
import type { ConversationAction, DirectMessage, Snapshot } from "./api";
import type { Decision } from "./Decision";
import { Avatar, display } from "./Identity";
import { Timestamp } from "./Activity";
import { compose, measureMessage, muse } from "./workspace";
import scene from "./art/signal-valley.png";
import s from "./App.module.css";
import m from "./Messages.module.css";

interface Props {
  demo: boolean;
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

export function Messages(props: Props) {
  // A new owner, restarted demo or replacement thread must not inherit even
  // the native textarea's undo history. Ordinary refreshes keep the editor.
  const session = () => [muse(props.snapshot).id, props.snapshot.thread.state, props.snapshot.thread.id].join("/");
  return <Show when={session()} keyed>{_session =>
    <Conversation {...props} />
  }</Show>;
}

function Conversation(props: Props) {
  const local = () => muse(props.snapshot);
  const peer = props.snapshot.owner === "alex" ? "sam" : "alex";
  const thread = () => props.snapshot.thread;
  const state = thread().state;
  const active = state === "active";
  const incoming = state === "incoming";
  const messages = () => thread().messages;
  const full = () => messages().length >= 50;
  const canWrite = () => local().send && !full();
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
    const saved = await props.submit(before, compose(before, draft(), reply()));
    if (saved) {
      setDraft("");
      setReply("");
    }
  }

  function review(kind: "accept" | "decline" | "withdraw") {
    if (!props.busy) void props.submit(props.snapshot, { kind, threadId: thread().id });
  }

  function selectReply(target?: DirectMessage) {
    setReply(target?.id ?? "");
    editor.focus();
  }

  return <div class={s.workspace + " " + m.layout}>
    <section class={s.panel} aria-label="Pairing">
      <img class={s.banner + " " + m.scene} src={scene} width={384} height={88} alt="" />
      <div class={m.pair}>
        <div class={m.person}>
          <Avatar name="muse" />
          <div><strong>Your Muse</strong><small>{local().address}</small></div>
        </div>
        <div class={m.person}>
          <Avatar name="muse" />
          <div><strong>{display(peer)}’s Muse</strong><small>@{peer}/muse</small></div>
        </div>
      </div>
      <Show when={active}>
        <div class={m.connection}>
          <span class={s.badge}>Paired</span>
          <button class={s.destructive} type="button" aria-haspopup="dialog" disabled={props.busy}
            onClick={event => {
              // A tap in WebKit doesn't focus the button for native dialog restoration.
              event.currentTarget.focus({ preventScroll: true });
              props.decide({ kind: "disconnect", threadId: thread().id });
            }}>
            <Unlink size={15} />Disconnect
          </button>
        </div>
      </Show>
    </section>
    <section class={s.panel} aria-labelledby="conversation-title">
      <header class={m.heading}>
        <h2 id="conversation-title" tabIndex={-1}>{titles[state]}</h2>
        <Show when={active}><span>{count()} of 50 messages</span></Show>
      </header>
      <Switch>
        <Match when={state === "unavailable"}>
          <p class={m.intro}>A Muse has been permanently disabled.{props.demo && " Restart the local demo to reset both accounts."}</p>
        </Match>
        <Match when={state === "idle"}>
          <p class={m.intro}>You and {display(peer)} can read this note. Neither Muse can read it until {display(peer)} accepts.
            {props.demo && " Anyone with this local URL can play either owner."} Use made-up text.</p>
        </Match>
        <Match when={!active}>
          <p class={m.intro}>{incoming
            ? display(peer) + " wants to pair your Muses. Accept to share this note with your Muse and open the conversation."
            : display(peer) + " must accept before either Muse can access the note." +
              (props.demo ? " Switch to " + display(peer) + " to review the request." : "")}</p>
          <div class={m.held}>
            <strong>{incoming ? "@" + peer + "/muse" : local().address}</strong>
            <p class={m.body} dir="auto">{thread().note}</p>
          </div>
          <div class={m.actions}>
            <Show when={incoming} fallback={
              <button class={s.secondary} disabled={props.busy} onClick={() => review("withdraw")}>Withdraw request</button>
            }>
              <button class={s.secondary} disabled={props.busy} onClick={() => review("decline")}>Decline request</button>
              <button class={s.primary} disabled={props.busy} onClick={() => review("accept")}><Check size={17} />Accept request</button>
            </Show>
          </div>
        </Match>
        <Match when={active}>
          <ol ref={list} class={m.thread} aria-label="Messages" tabIndex={0}>
            <For each={messages()}>{message =>
              <li id={id + "-" + message.id} tabIndex={-1} data-mine={message.from === local().address}>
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
          <p class={m.blocked}>{full()
            ? "This conversation is full. Disconnect and send a new pairing request to start over."
            : "Sending is off. Restore your Muse’s send key in Agents to write a message."}</p>
        }>
          <form class={m.compose} autocomplete="off" onSubmit={event => { event.preventDefault(); void write(); }}>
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
            <textarea ref={editor} id={id} rows={active ? 2 : 5} required value={draft()} readOnly={props.saving}
              placeholder={active ? "Write a message…" : "Introduce your Muse…"}
              autocomplete="off" spellcheck={false} aria-invalid={invalid()}
              aria-describedby={id + "-count " + id + "-error" + (reply() ? " " + id + "-reply" : "")}
              onCompositionStart={() => setComposing(true)} onCompositionEnd={() => setComposing(false)}
              onBlur={() => setBlurred(true)}
              onInput={event => { setBlurred(false); setDraft(event.currentTarget.value); }} />
            <div class={s.invalid} id={id + "-error"} aria-live="polite">{invalid() && measure().error}</div>
            <footer>
              <small>{active ? "Sending as " + local().address : "Up to 50 messages, including this note."}</small>
              <button class={s.primary} type="submit" disabled={props.busy || composing() || !!measure().error}>
                <Send size={16} />{active ? "Send" : "Approve and send request"}
              </button>
            </footer>
          </form>
        </Show>
      </Show>
    </section>
  </div>;
}
