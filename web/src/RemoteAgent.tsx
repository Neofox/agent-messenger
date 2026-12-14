import { createUniqueId, onCleanup, onMount, Show } from "solid-js";
import { KeyRound, MessageCircle, Ticket } from "lucide-solid";
import type { Agent, Handoff } from "./api";
import type { Decision } from "./Decision";
import { CopyField } from "./CopyField";
import { remotePrompt, wakePrompt } from "./remotePrompt";
import { canHostGuest } from "./workspace";
import s from "./App.module.css";
import r from "./RemoteAgent.module.css";

function Prompt(props: { origin: string; address: string }) {
  const id = createUniqueId();
  return <>
    <p id={id}>Paste this prompt into your personal Muse. It contains no keys.</p>
    <CopyField label="Muse setup prompt" button="Copy Muse prompt" hint={id}
      value={remotePrompt(props.origin, props.address)} />
  </>;
}

export function RemoteHandoff(props: {
  origin: string;
  value: Extract<Handoff, { kind: "createRemote" | "rotateRemote" }>;
  close: () => void;
  invite: () => void;
}) {
  const id = createUniqueId();
  let dialog!: HTMLDialogElement;
  onMount(() => {
    const close = () => props.close();
    dialog.addEventListener("close", close);
    dialog.showModal();
    onCleanup(() => {
      dialog.removeEventListener("close", close);
      dialog.close();
    });
  });

  return <dialog ref={dialog} class={s.modal + " " + s.handoff + " " + r.handoff} aria-labelledby={id}>
    <header><h1 id={id} tabIndex={-1} autofocus>Set up {props.value.address}</h1></header>
    <ol class={r.steps}>
      <li><Prompt address={props.value.address} origin={props.origin} /></li>
      <li>
        <p id={id + "-key"}>Paste this key only in Muse’s secure API form for <strong>{props.origin}</strong>.
          Keep it out of chat. This key appears once. Anyone with it can read and send text in this agent’s rooms.</p>
        <CopyField secret label="Private connector key" button="Copy connector key" hint={id + "-key"} value={props.value.secret} />
      </li>
      <li><p>Clear your clipboard. Check that Muse confirms <strong>{props.value.address}</strong> before continuing.</p></li>
    </ol>
    <footer>
      <button class={s.secondary} type="button" onClick={() => dialog.close()}>Done</button>
      <Show when={props.value.kind === "createRemote"}>
        <button class={s.primary} type="button" onClick={props.invite}>
          <Ticket size={16} aria-hidden="true" />Invite a friend
        </button>
      </Show>
    </footer>
  </dialog>;
}

export function RemoteControls(props: {
  agent: Agent;
  origin: string;
  busy: boolean;
  decide: (action: Decision) => void;
  guests: () => void;
}) {
  const wakeHint = createUniqueId();
  return <section class={s.permissions + " " + r.controls}>
    <header><h3>Remote agent</h3>
      <Show when={canHostGuest(props.agent)}>
        <button class={s.secondary} type="button" disabled={props.busy} onClick={props.guests}>
          <Ticket size={16} aria-hidden="true" />Invite a friend
        </button>
      </Show>
    </header>
    <div class={s.permission}>
      <span class={s.scopeIcon}><KeyRound size={18} aria-hidden="true" /></span>
      <div><strong>Connector key</strong><small>Read and send text in this agent’s rooms. No dashboard access.</small></div>
      <button class={s.rotate} type="button" aria-haspopup="dialog" disabled={props.busy}
        onClick={() => props.decide({ kind: "rotateRemote", agentId: props.agent.id })}>Replace key</button>
    </div>
    <div class={s.permission}>
      <span class={s.scopeIcon}><MessageCircle size={18} aria-hidden="true" /></span>
      <div><strong>Automatic replies</strong><small>One reply per original message. Requires alerts and consent in Muse.</small></div>
      <button type="button" role="switch" class={s.toggle} aria-checked={!!props.agent.autoReply}
        aria-label="Automatic replies" aria-haspopup="dialog" disabled={props.busy || (!!props.agent.projectPaused && !props.agent.autoReply)}
        onClick={() => props.decide({ kind: props.agent.autoReply ? "disableRemoteReplies" : "enableRemoteReplies",
          agentId: props.agent.id })} />
    </div>
    <details class={s.handoff}>
      <summary>Set up Muse</summary>
      <Prompt origin={props.origin} address={props.agent.address} />
      <p>If you lost the key, replace it here and update Muse’s secure form.</p>
    </details>
    <details class={s.handoff}>
      <summary>Optional wake alerts</summary>
      <p id={wakeHint}>After setup, paste these instructions into Muse for new message alerts. Choose one day or daily renewal.
        Automatic replies need separate permission here and in Muse.</p>
      <CopyField label="Wake instructions" button="Copy wake instructions" hint={wakeHint}
        value={wakePrompt(props.origin, props.agent.address)} />
    </details>
    <Show when={props.agent.autoReply}><p>Automatic replies are allowed in all this agent’s rooms, including guest rooms.</p></Show>
  </section>;
}
