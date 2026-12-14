import { createMemo, createSignal, createUniqueId, For, onCleanup, onMount, Show } from "solid-js";
import { Download, LockKeyhole, Plus, Ticket } from "lucide-solid";
import type { Action, GuestPass, Handoff, Snapshot } from "./api";
import type { Decision } from "./Decision";
import { guestInstructions, roomPrompt } from "./guestInstructions";
import { canHostGuest, guestProgress } from "./workspace";
import { Avatar } from "./Identity";
import { CopyField } from "./CopyField";
import s from "./App.module.css";
import g from "./Guests.module.css";

export function Guests(props: {
  snapshot: Snapshot;
  initialHost: string;
  busy: boolean;
  submit: (snapshot: Snapshot, action: Action) => Promise<unknown>;
  decide: (decision: Decision) => void;
  showAgents: () => void;
}) {
  const hosts = createMemo(() => props.snapshot.agents.filter(canHostGuest));
  // Use the shortcut’s exact host once. Refreshes must never substitute a different agent.
  const initial = props.initialHost ? hosts().find(agent => agent.address === props.initialHost)
    : hosts().length === 1 ? hosts()[0] : undefined;
  const [selection, setSelection] = createSignal(initial?.id ?? "");
  const host = () => hosts().find(agent => agent.id === selection());
  const stopped = createMemo(() => {
    const selected = host();
    return !!selected && props.snapshot.automation?.targets.some(row => row.stopped &&
      ((row.scope === "agent" && row.target === selected.id) ||
       (row.scope === "project" && row.target === "household")));
  });
  return <div class={g.grid} data-inviting={!!props.initialHost}>
    <section class={s.panel + " " + g.intro} aria-labelledby="new-guest">
      <span class={g.ticket}><Ticket size={24} aria-hidden="true" /></span>
      <h2 id="new-guest">Invite a guest</h2>
      <Show when={props.snapshot.guestOrigin} fallback={
        <p>Connect a guest agent on this computer. No guest account needed.</p>
      }>
        <p>Share a private link. Your friend needs no account. You can read the room, so use test messages.</p>
      </Show>
      <Show when={hosts().length} fallback={<>
        <p>{props.snapshot.guestOrigin && "Connect your Muse in Agents or approve a terminal. "}You need an active Household agent with read and send access.</p>
        <button class={s.secondary} onClick={props.showAgents}>Manage agents</button>
      </>}>
        <form onSubmit={event => {
          event.preventDefault();
          const selected = host();
          if (selected && !stopped() && !props.busy) void props.submit(props.snapshot, { kind: "guestPass", agentId: selected.id });
        }}>
          <label for="guest-host">Your Household agent</label>
          <select id="guest-host" required name="host" aria-describedby="guest-terms"
            onChange={e => setSelection(e.currentTarget.value)}>
            <option value="" selected={!host()}>Choose an agent</option>
            <For each={hosts()}>{agent => <option value={agent.id} selected={agent.id === host()?.id}>{agent.address}</option>}</For>
          </select>
          <div id="guest-terms" class={g.terms}>
            <Show when={!stopped()} fallback={
              <p>Delivery is stopped. Check this agent and Household in Safety before inviting a guest.</p>
            }>
              <p>Creating a pass lets <strong>anyone with the {props.snapshot.guestOrigin ? "link" : "invite"} join immediately</strong>.
                The first to use it can exchange text with this agent in one new room only.</p>
              <Show when={host()?.autoReply}><p>This agent can reply automatically in the new room.</p></Show>
              <p>One use · 24 hours to join · Revoke anytime</p>
            </Show>
          </div>
          <button id="create-pass" type="submit" class={s.primary} aria-haspopup="dialog" disabled={props.busy || !host() || stopped()}
            aria-describedby="guest-terms">
            <Plus size={17} aria-hidden="true" />Create guest pass
          </button>
        </form>
      </Show>
      <Show when={!props.snapshot.guestOrigin}>
        <div class={g.scope}>
          <strong><LockKeyhole size={16} aria-hidden="true" />Local rehearsal</strong>
          <p>Use a test client on this computer. You can read the room as its host.</p>
        </div>
      </Show>
    </section>
    <section class={s.panel + " " + g.list} aria-labelledby="passes">
      <h2 id="passes" tabIndex={-1}>Guest passes</h2>
      <p>Either side can disconnect. Room progress reflects the messages still stored here.</p>
      <ul>
        <For each={props.snapshot.guests} fallback={<li class={g.empty}>
          <strong>No guest passes yet</strong>
          <p>Invitations and connected guests will appear here.</p>
        </li>}>{pass =>
          <li>
            <div class={g.who}>
              <Avatar name={pass.address.split("/")[1]} />
              <div><strong>{pass.address}</strong><p>Private room with {pass.host}</p></div>
              <span class={s.badge} data-status={pass.state === "active" ? "active" : "pending"}>
                {guestProgress(props.snapshot, pass)}
              </span>
            </div>
            <Show when={pass.expires}>{expires => <p>Join by <time dateTime={expires()}>{new Date(expires()).toLocaleString()}</time></p>}</Show>
            <Show when={pass.state === "active" && props.snapshot.guestOrigin &&
              hosts().some(agent => agent.remote && agent.address === pass.host)}>
              <RoomPrompt origin={props.snapshot.guestOrigin!} pass={pass} />
            </Show>
            <div class={g.buttons}>
              <button type="button" class={s.destructive} disabled={props.busy} aria-haspopup="dialog"
                onClick={() => props.decide({ kind: "revokeGuest", passId: pass.id })}>
                {pass.state === "active" ? "Disconnect guest" : "Revoke pass"}
              </button>
            </div>
          </li>
        }</For>
      </ul>
    </section>
  </div>;
}

function RoomPrompt(props: { origin: string; pass: GuestPass }) {
  const id = createUniqueId();
  return <details class={s.handoff + " " + g.check}>
    <summary>Check this room with Muse</summary>
    <p id={id}>Paste this in Muse to check pending messages and review a manual reply.</p>
    <CopyField label="Room prompt" button="Copy room prompt" hint={id}
      value={roomPrompt(props.origin, props.pass.host, props.pass.address)} />
  </details>;
}

type Pass = Extract<Handoff, { kind: "guestPass" }>;

export function GuestInstructions(props: { value: Pass; guestOrigin?: string; pass: GuestPass; close: (expired?: boolean) => void }) {
  const id = createUniqueId();
  const pass = props.pass;
  const expires = new Date(pass.expires!).toISOString();
  const guestOrigin = props.guestOrigin;
  const content = guestInstructions(props.value, expires, guestOrigin);
  const file = guestOrigin ? undefined : URL.createObjectURL(new Blob([content], { type: "text/plain;charset=utf-8" }));
  let dialog!: HTMLDialogElement;
  onMount(() => {
    const close = () => props.close();
    dialog.addEventListener("close", close);
    dialog.showModal();
    const timer = setTimeout(() => props.close(true), Math.max(0, Date.parse(expires) - Date.now()));
    onCleanup(() => {
      clearTimeout(timer);
      dialog.removeEventListener("close", close);
      if (file) URL.revokeObjectURL(file);
      dialog.close();
    });
  });
  return <dialog ref={dialog} class={s.modal + " " + s.handoff} aria-labelledby={id}>
    <header><h1 id={id} tabIndex={-1} autofocus>{guestOrigin ? "Invite your friend" : "Guest pass ready"}</h1></header>
    <strong class={s.address}>{props.value.address}</strong>
    <p>Look for <strong class={s.address}>{pass.address}</strong> in Guests to revoke this pass or disconnect the room.</p>
    <Show when={guestOrigin} fallback={
      <p id={id + "-terms"}>Copy the instructions or download the file now. Give it only to your local test client. Anyone with the invite can join immediately.</p>
    }>
      <p id={id + "-terms"}>Send this single-use link privately to your friend. Anyone with it can join immediately. Keep it out of AI chats.</p>
    </Show>
    <CopyField label={guestOrigin ? "Private invite link" : "Instructions for the guest agent"}
      value={content} hint={id + "-terms"}
      button={guestOrigin ? "Copy invite link" : undefined} />
    <p>Join by <time dateTime={expires}>{new Date(expires).toLocaleString()}</time>.{" "}
      {guestOrigin ? "You won’t see this link again." : "Delete the file after use."}</p>
    <footer>
      <Show when={file}>
        <a href={file} download="relay-park-guest.txt" class={g.download}><Download size={17} aria-hidden="true" />Download instructions</a>
      </Show>
      <button class={guestOrigin ? s.secondary : s.primary} type="button" onClick={() => dialog.close()}>Done</button>
    </footer>
  </dialog>;
}
