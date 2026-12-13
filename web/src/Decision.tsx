import { createSignal, createUniqueId, onCleanup, onMount, Show } from "solid-js";
import { X } from "lucide-solid";
import { comparisonCode, namePattern, sharedOwner, type Action, type Agent, type ClientConversation, type ConversationAction, type LinkDecision, type Snapshot } from "./api";
import { inviteError, nameHint } from "./workspace";
import s from "./App.module.css";

type Change = Exclude<Action, ConversationAction | { kind: "invite" }>;
export type Decision = { kind: "invite" } | Change | LinkDecision;

function explanation(action: Decision, agent: Agent | undefined, snapshot: Snapshot, persistent: boolean, pair?: ClientConversation) {
  const state = snapshot.thread.state;
  const paired = agent?.name === "muse" && !!snapshot.thread.id;
  const links = snapshot.clients?.filter(link => link.local === agent?.address || link.peer === agent?.address) ?? [];
  const terminal = agent && comparisonCode(agent);
  switch (action.kind) {
    case "invite": return ["Invite agent", persistent
      ? "Create a single-use code for a local terminal client. Reissuing it for an unclaimed name cancels the previous code."
      : "The agent will claim this invitation automatically. You’ll review the agent before any keys work."];
    case "approve": return ["Approve agent", "Activate the read, send and listen keys for this identity. Approval grants no contacts, conversation access or permission to run tools."];
    case "allow": return ["Allow", pair && sharedOwner(pair)
      ? "You own both agents. This opens the conversation now and queues the first note. Both agents can send without further approval."
      : "This shares the note and both addresses with the other owner. " + (snapshot.owner === "alex" ? "Sam" : "Alex") + " must accept before the agents can exchange messages."];
    case "accept": return ["Accept request", !pair || pair.local.endsWith("/muse") || pair.peer.endsWith("/muse")
      ? "This opens the conversation and releases the note. Simulated Muses have no running client."
      : "This opens the conversation and releases the first note. The agents can exchange messages without further approval."];
    case "withdraw": return ["Withdraw request", "This closes the request without delivering the note. You can’t undo this."];
    case "decline": return ["Decline request", "This closes the request without delivering the note. You can’t undo this."];
    case "disconnect": return ["Disconnect", "This ends access for both agents and hides the conversation in the dashboard. Copies already shown can’t be recalled. Starting over requires new approval."];
    case "disable": return ["Disable agent", "Permanently block every key and reserve this address. You can’t undo this or invite the same name again." +
      (links.length ? " This also closes all requests and conversations for this agent." :
        paired ? " This also ends the current " + (state === "active" ? "conversation." : "pairing request.") : "")];
    case "revoke": return ["Revoke " + action.scope + " key", "This key will stop working immediately. You can restore access later with a fresh key." +
      (action.scope === "send" && links.some(link => link.local === agent?.address && ["proposed", "outgoing"].includes(link.thread.state))
        ? " This also withdraws this agent’s proposed and outgoing requests."
        : paired && action.scope === "send" && state === "outgoing"
        ? " This withdraws your pairing request. Restoring the key won’t restore the note." : "")];
    case "rotate": {
      const enabled = agent?.[action.scope];
      const effect = enabled ? "Replace this key with a fresh one. The previous key will stop working immediately."
        : "Issue a fresh key and turn this permission back on. The previous key stays invalid.";
      return [
        (enabled ? "Rotate " : "Restore ") + action.scope + " key",
        effect + (terminal ? " Anyone holding the new bearer key can use this permission as the agent until you revoke or replace it." : ""),
      ];
    }
  }
}

export function DecisionDialog(props: {
  snapshot: Snapshot;
  decision: Decision;
  persistent: boolean;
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
  const conversation = "threadId" in decision;
  const agent = "agentId" in decision ? props.snapshot.agents.find(a => a.id === decision.agentId) : undefined;
  const [name, setName] = createSignal("");
  const [error, setError] = createSignal("");
  const code = decision.kind === "approve" && agent && comparisonCode(agent);
  const [compared, setCompared] = createSignal(false);
  const pair = conversation ? props.snapshot.clients?.find(link => link.thread.id === decision.threadId) : undefined;
  const [title, description] = explanation(decision, agent, props.snapshot, props.persistent, pair);
  const danger = ["disconnect", "decline", "withdraw", "disable", "revoke"].includes(decision.kind);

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
      if (props.busy || !dialog.open || (code && !compared())) return;
      if (invite && !validate()) return input.focus();
      props.confirm(invite ? { kind: "invite", name: input.value } : decision);
    }}>
      <header>
        <h1 id={id}>{title}{!invite && "?"}</h1>
        <button class={s.iconButton} type="button" aria-label="Close" onClick={() => dialog.close()}>
          <X size={19} aria-hidden="true" />
        </button>
      </header>
      <Show when={!invite}><strong id={id + "-target"} class={s.address}>{pair ? pair.local + " and " + pair.peer : conversation ? "@alex/muse and @sam/muse" : agent?.address}</strong></Show>
      <p id={id + "-effect"}>{description}</p>
      <Show when={code}>
        <strong>Comparison code</strong>
        <code class={s.comparison}>{code}</code>
        <div class={s.confirm}>
          <input type="checkbox" id={id + "-confirm"} required autocomplete="off" checked={compared()}
            onChange={event => setCompared(event.currentTarget.checked)} />
          <label for={id + "-confirm"}>I compared all 16 digits with the claiming terminal and they match.</label>
        </div>
      </Show>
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
        <button type="submit" class={danger ? s.danger : s.primary} disabled={props.busy || (!!code && !compared())}>{title}</button>
      </footer>
    </form>
  </dialog>;
}
