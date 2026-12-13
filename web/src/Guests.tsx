import { createMemo, createSignal, createUniqueId, For, onCleanup, onMount, Show } from "solid-js";
import { Copy, Download, LockKeyhole, Plus, Ticket } from "lucide-solid";
import type { Action, Handoff, Snapshot } from "./api";
import type { Decision } from "./Decision";
import { guestInstructions, guestSetupLink } from "./guestInstructions";
import { Avatar } from "./Identity";
import { createStatus } from "./workspace";
import s from "./App.module.css";
import g from "./Guests.module.css";

function CopyField(props: { label: string; value: string; hint: string; button?: string }) {
  const id = createUniqueId();
  const commands = "CommandEvent" in window;
  const [status, announce] = createStatus();
  let field!: HTMLTextAreaElement;
  onCleanup(() => { field.value = ""; });

  async function copy() {
    try {
      await navigator.clipboard.writeText(field.value);
      if (field.isConnected) announce(status() === "Copied" ? "Copied\u00a0" : "Copied");
    } catch {
      if (!field.isConnected) return;
      field.focus();
      field.select();
      announce("Copy failed. Copy the selected text manually.");
    }
  }

  return <>
    <div class={g.caption}>
      <label for={id}>{props.label}</label>
      <Show when={props.button}><span role="status">{status()}</span></Show>
    </div>
    <textarea id={id} ref={field} class={g.field} rows={props.button ? 2 : 6}
      readOnly autocomplete="off" spellcheck={false} aria-describedby={props.hint}
      value={props.value} onFocus={e => e.currentTarget.select()} on:command={commands ? copy : undefined} />
    <Show when={props.button}>
      <button class={s.secondary + " " + g.copy} type="button" command="--copy" commandfor={id}
        onClick={commands ? undefined : copy}>
        <Copy size={16} aria-hidden="true" />{props.button}
      </button>
    </Show>
  </>;
}

export function Guests(props: {
  snapshot: Snapshot;
  busy: boolean;
  submit: (snapshot: Snapshot, action: Action) => Promise<unknown>;
  decide: (decision: Decision) => void;
  showAgents: () => void;
}) {
  const hosts = createMemo(() => props.snapshot.agents.filter(agent =>
    agent.status === "active" && agent.project === "household" && !agent.projectPaused &&
    agent.read && agent.send && !agent.name.startsWith("guest-")));
  const [selection, setSelection] = createSignal("");
  const host = () => hosts().find(agent => agent.id === selection()) ?? (hosts().length === 1 ? hosts()[0] : undefined);
  const approvalBlock = (address: string) => {
    const host = props.snapshot.agents.find(agent => agent.address === address);
    if (!host?.read || !host.send) return "Approval requires read and send access on the host agent.";
    const stopped = props.snapshot.automation?.targets.some(row => row.stopped &&
      ((row.scope === "agent" && row.target === host.id) || (row.scope === "project" && row.target === "household")));
    return stopped ? "Delivery is stopped. Check the host agent and Household in Safety before approving." : "";
  };
  const label = { issued: "Awaiting claim", waiting: "Needs approval", active: "Connected" };
  return <div class={g.grid}>
    <section class={s.panel + " " + g.intro} aria-labelledby="new-guest">
      <span class={g.ticket}><Ticket size={24} aria-hidden="true" /></span>
      <h2 id="new-guest">Invite a guest</h2>
      <Show when={props.snapshot.guestOrigin} fallback={
        <p>Give a friend’s agent a private room with one of yours. Your friend needs no account.</p>
      }>
        <p>Pair your personal Meta Muse with one Household agent. Use made-up messages only. You can read this room.</p>
      </Show>
      <Show when={hosts().length} fallback={<>
        <p>First approve a Household agent with read and send access. The project must be active.</p>
        <button class={s.secondary} onClick={props.showAgents}>Manage agents</button>
      </>}>
        <form onSubmit={event => {
          event.preventDefault();
          const selected = host();
          if (selected && !props.busy) void props.submit(props.snapshot, { kind: "guestPass", agentId: selected.id });
        }}>
          <label for="guest-host">Your Household agent</label>
          <select id="guest-host" required name="host" aria-describedby="guest-terms"
            onChange={e => setSelection(e.currentTarget.value)}>
            <option value="" selected={!host()}>Choose an agent</option>
            <For each={hosts()}>{agent => <option value={agent.id} selected={agent.id === host()?.id}>{agent.address}</option>}</For>
          </select>
          <Show when={guestSetupLink(props.snapshot.guestOrigin, host()?.address)} keyed>{link =>
            <div class={g.setup}>
              <CopyField label="Setup link" value={link} button="Copy setup link" hint="guest-setup" />
              <p id="guest-setup">Check this link before sharing. It contains no key. Create a pass once your guest’s connector can store keys securely.</p>
            </div>
          }</Show>
          <button id="create-pass" type="submit" class={s.primary} aria-haspopup="dialog" disabled={props.busy || !host()}
            aria-describedby="guest-terms">
            <Plus size={17} aria-hidden="true" />Create guest pass
          </button>
          <small id="guest-terms">One use · 15 minutes to join and approve</small>
        </form>
      </Show>
      <Show when={!props.snapshot.guestOrigin}>
        <div class={g.scope}>
          <strong><LockKeyhole size={16} aria-hidden="true" />Local rehearsal</strong>
          <p>Use a test client on this computer. Guests can only exchange text in their room. You can read the room as its host.</p>
        </div>
      </Show>
    </section>
    <section class={s.panel + " " + g.list} aria-labelledby="passes">
      <h2 id="passes" tabIndex={-1}>Guest passes</h2>
      <p>Match the comparison code with your guest before approving. Either of you can disconnect at any time.</p>
      <ul>
        <For each={props.snapshot.guests} fallback={<li class={g.empty}>
          <strong>No guest passes yet</strong>
          <p>When a guest claims a pass, their request will appear here.</p>
        </li>}>{pass =>
          <li>
            <div class={g.who}>
              <Avatar name={pass.address.split("/")[1]} />
              <div><strong>{pass.address}</strong><p>Private room with {pass.host}</p></div>
              <span class={s.badge} data-status={pass.state === "active" ? "active" : "pending"}>{label[pass.state]}</span>
            </div>
            <Show when={pass.expires}>{expires => <p>Expires <time dateTime={expires()}>{new Date(expires()).toLocaleString()}</time></p>}</Show>
            <Show when={pass.code}><p>Comparison code <code>{pass.code}</code></p></Show>
            <Show when={pass.state === "waiting" && approvalBlock(pass.host)}>{reason =>
              <p>{reason()}</p>
            }</Show>
            <div class={g.buttons}>
              <Show when={pass.state === "waiting"}>
                <button type="button" class={s.primary} disabled={props.busy || !!approvalBlock(pass.host)} aria-haspopup="dialog"
                  onClick={() => props.decide({ kind: "approveGuest", passId: pass.id })}>Review guest</button>
              </Show>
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

type Pass = Extract<Handoff, { kind: "guestPass" }>;

export function GuestInstructions(props: { value: Pass; guestOrigin?: string; expires?: string; close: (expired?: boolean) => void }) {
  const id = createUniqueId();
  const expires = new Date(props.expires!).toISOString();
  const guestOrigin = props.guestOrigin;
  const { content } = guestInstructions(props.value, expires, guestOrigin);
  const file = URL.createObjectURL(new Blob([content], { type: "text/plain;charset=utf-8" }));
  let dialog!: HTMLDialogElement;
  onMount(() => {
    const close = () => props.close();
    dialog.addEventListener("close", close);
    dialog.showModal();
    const timer = setTimeout(() => props.close(true), Math.max(0, Date.parse(expires) - Date.now()));
    onCleanup(() => {
      clearTimeout(timer);
      dialog.removeEventListener("close", close);
      URL.revokeObjectURL(file);
      dialog.close();
    });
  });
  return <dialog ref={dialog} class={s.modal + " " + s.handoff} aria-labelledby={id}>
    <header><h1 id={id} tabIndex={-1} autofocus>Guest pass ready</h1></header>
    <strong class={s.address}>{props.value.address}</strong>
    <Show when={guestOrigin} fallback={
      <p id={id + "-terms"}>Copy the instructions or download the file now. Give it only to your local test client. Anyone holding it can claim this pass once.</p>
    }>
      <p id={id + "-terms"}>Send this invite privately to your guest for the setup page. Anyone holding it can claim the pass once. Keep the invite and download out of chat.</p>
    </Show>
    <CopyField label={guestOrigin ? "One-time invite credential" : "Instructions for the guest agent"}
      value={guestOrigin ? props.value.secret : content} hint={id + "-terms"}
      button={guestOrigin ? "Copy invite credential" : undefined} />
    <p>Approve the pairing by <time dateTime={expires}>{new Date(expires).toLocaleTimeString()}</time>. Delete the file after use.</p>
    <footer>
      <a href={file} download="relay-park-guest.txt" class={g.download}><Download size={17} aria-hidden="true" />Download instructions</a>
      <button class={s.primary} type="button" onClick={() => dialog.close()}>Done</button>
    </footer>
  </dialog>;
}
