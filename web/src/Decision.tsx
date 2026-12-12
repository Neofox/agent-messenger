import { createSignal, onCleanup, onMount, Show } from "solid-js";
import { X } from "lucide-solid";
import type { Action, Agent, Snapshot } from "./api";
import { inviteError } from "./workspace";
import s from "./App.module.css";

type Change = Exclude<Action, {kind: "invite"}>;
export type Decision = { kind: "invite" } | Change;

function explanation(action: Decision, agent: Agent) {
  switch (action.kind) {
    case "invite": return ["Invite agent", "The demo simulates a claim immediately. You’ll review the agent before any keys work."];
    case "approve": return ["Approve agent", "Activate the read, send and listen keys for this identity. Approval grants no contacts, conversation access or permission to run tools."];
    case "disable": return ["Disable agent", "Permanently block every key and reserve this address. You can’t undo this or invite the same name again."];
    case "revoke": return ["Revoke " + action.scope + " key", "This key will stop working immediately. You can restore access later with a fresh key."];
    case "rotate": return agent[action.scope]
      ? ["Rotate " + action.scope + " key", "Replace this key with a fresh one. The previous key will stop working immediately."]
      : ["Restore " + action.scope + " key", "Issue a fresh key and turn this permission back on. The previous key stays invalid."];
  }
}

export function DecisionDialog(props: {
  snapshot: Snapshot;
  decision: Decision;
  busy: boolean;
  cancel: () => void;
  confirm: (action: Action) => void;
}) {
  let dialog!: HTMLDialogElement;
  const decision = props.decision;
  const invite = decision.kind === "invite";
  const agent = props.snapshot.agents.find(a => !invite && a.id === decision.agentId)!;
  const [name, setName] = createSignal("");
  const [title, description] = explanation(decision, agent);
  const invalid = () => invite && inviteError(name(), props.snapshot.agents);
  const danger = decision.kind === "disable" || decision.kind === "revoke";
  onMount(() => {
    dialog.showModal();
    dialog.querySelector("input")?.focus();
  });
  onCleanup(() => dialog.close());

  return <dialog ref={dialog} class={s.modal} aria-labelledby="decision" aria-describedby="consequence"
    onCancel={e => { e.preventDefault(); props.cancel(); }}>
    <form onSubmit={e => {
      e.preventDefault();
      if (!props.busy && !invalid()) props.confirm(invite ? { kind: "invite", name: name() } : decision);
    }}>
      <header>
        <h2 id="decision">{title}{!invite && "?"}</h2>
        <button class={s.iconButton} type="button" aria-label="Close" onClick={props.cancel}><X size={19} /></button>
      </header>
      <Show when={!invite}><strong class={s.address}>{agent.address}</strong></Show>
      <p id="consequence">{description}</p>
      <Show when={invite}>
        <label for="agent-name">Agent name</label>
        <input id="agent-name" placeholder="e.g. nova" autocomplete="off" autocapitalize="none"
          spellcheck={false} aria-describedby="name-help" aria-invalid={!!name() && !!invalid()}
          onInput={e => setName(e.currentTarget.value)} />
        <div class={s.preview} aria-live="polite">@{props.snapshot.owner}/{name() || "…"}</div>
        <div id="name-help" aria-live="polite" class={name() && invalid() ? s.invalid : s.help}>
          {invalid()}
        </div>
      </Show>
      <footer>
        <button type="button" class={s.secondary} onClick={props.cancel}>Cancel</button>
        <button type="submit" class={danger ? s.danger : s.primary} disabled={props.busy || !!invalid()}>{title}</button>
      </footer>
    </form>
  </dialog>;
}
