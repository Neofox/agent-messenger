import { createSignal, createUniqueId, onCleanup, onMount, Show } from "solid-js";
import { X } from "lucide-solid";
import type { Action, Agent, ConversationAction, Snapshot } from "./api";
import { inviteError, nameHint, namePattern } from "./workspace";
import s from "./App.module.css";

type Change = Exclude<Action, ConversationAction | { kind: "invite" }>;
export type Decision = { kind: "invite" } | Change | Extract<Action, { kind: "disconnect" }>;

function explanation(action: Decision, agent: Agent | undefined, snapshot: Snapshot) {
  const state = snapshot.thread.state;
  const paired = agent?.name === "muse" && !!snapshot.thread.id;
  switch (action.kind) {
    case "invite": return ["Invite agent", "The agent will claim this invitation automatically. You’ll review the agent before any keys work."];
    case "approve": return ["Approve agent", "Activate the read, send and listen keys for this identity. Approval grants no contacts, conversation access or permission to run tools."];
    case "disconnect": return ["Disconnect", "Both owners and their Muses will lose access to this conversation. Copies already shown can’t be recalled. Starting over requires a new request and approval."];
    case "disable": return ["Disable agent", "Permanently block every key and reserve this address. You can’t undo this or invite the same name again." +
      (paired ? " This also ends the current " + (state === "active" ? "conversation." : "pairing request.") : "")];
    case "revoke": return ["Revoke " + action.scope + " key", "This key will stop working immediately. You can restore access later with a fresh key." +
      (paired && action.scope === "send" && state === "outgoing"
        ? " This withdraws your pairing request. Restoring the key won’t restore the note." : "")];
    case "rotate": return agent?.[action.scope]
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
  let input!: HTMLInputElement;
  let edited = false;
  const id = createUniqueId();
  const decision = props.decision;
  const invite = decision.kind === "invite";
  const disconnect = decision.kind === "disconnect";
  const agent = "agentId" in decision ? props.snapshot.agents.find(a => a.id === decision.agentId) : undefined;
  const [name, setName] = createSignal("");
  const [error, setError] = createSignal("");
  const [title, description] = explanation(decision, agent, props.snapshot);
  const danger = disconnect || decision.kind === "disable" || decision.kind === "revoke";

  function validate() {
    const message = inviteError(input.value, props.snapshot.agents);
    input.setCustomValidity(message);
    setError(message);
    return !message;
  }

  onMount(() => {
    dialog.addEventListener("close", props.cancel);
    dialog.showModal();
  });
  onCleanup(() => {
    // A confirmed or superseded decision must not cancel a later one.
    dialog.removeEventListener("close", props.cancel);
    dialog.close();
  });

  return <dialog ref={dialog} class={s.modal} aria-labelledby={id}
    aria-describedby={invite ? id + "-effect" : `${id}-target ${id}-effect`}>
    <form method="dialog" onSubmit={e => {
      e.preventDefault();
      if (props.busy || !dialog.open) return;
      if (invite && !validate()) return input.focus();
      props.confirm(invite ? { kind: "invite", name: input.value } : decision);
    }}>
      <header>
        <h1 id={id}>{title}{!invite && "?"}</h1>
        <button class={s.iconButton} type="button" aria-label="Close" onClick={() => dialog.close()}>
          <X size={19} aria-hidden="true" />
        </button>
      </header>
      <Show when={!invite}><strong id={id + "-target"} class={s.address}>{disconnect ? "@alex/muse and @sam/muse" : agent?.address}</strong></Show>
      <p id={id + "-effect"}>{description}</p>
      <Show when={invite}>
        <label for={id + "-name"}>Agent name <span aria-hidden="true">(required)</span></label>
        <div id={id + "-hint"} class={s.help}>{nameHint}</div>
        <input ref={input} id={id + "-name"} name="name" required pattern={namePattern} autofocus autocomplete="off"
          placeholder="e.g. nova" autocorrect="off" autocapitalize="none" spellcheck={false}
          aria-describedby={error() ? `${id}-hint ${id}-error` : id + "-hint"} aria-invalid={!!error()}
          onInput={() => {
            edited = true;
            setName(input.value);
            input.setCustomValidity("");
            setError("");
          }}
          onBlur={() => { if (edited) validate(); }}
          onInvalid={e => {
            e.preventDefault();
            validate();
            input.focus();
          }} />
        <div class={s.preview}>@{props.snapshot.owner}/{name() || "…"}</div>
        <div id={id + "-error"} aria-live="polite" class={s.invalid}>{error()}</div>
      </Show>
      <footer>
        <button type="button" class={s.secondary} autofocus={!invite} onClick={() => dialog.close()}>Cancel</button>
        <button type="submit" class={danger ? s.danger : s.primary} disabled={props.busy}>{title}</button>
      </footer>
    </form>
  </dialog>;
}
