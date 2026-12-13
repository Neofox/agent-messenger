import { createUniqueId, onCleanup, onMount, Show } from "solid-js";
import { Terminal } from "lucide-solid";
import type { Handoff } from "./api";
import s from "./App.module.css";

export function HandoffDialog(props: {
  value: Handoff;
  issuedAt: string;
  close: (expired?: boolean) => void;
}) {
  const value = props.value;
  const invite = value.kind === "invite";
  const label = invite ? "Invitation code" : "Replacement " + value.scope + " key";
  const dir = '"$HOME/.agent-messenger-clients"';
  // Use an unambiguous separator where an owner already contains a hyphen.
  const [owner, agent] = value.address.slice(1).split("/");
  const file = dir + "/" + owner + (owner.includes("-") ? "." : "-") + agent + ".age";
  const command = (invite ? "mkdir -p -m 700 " + dir + " && " : "") +
    "go run ./cmd/agent -profile " + file + " -port " + (location.port || "80") +
    (invite ? " claim " + value.address : " install " + value.scope);
  const id = createUniqueId();
  let dialog!: HTMLDialogElement;
  let field!: HTMLTextAreaElement;

  onMount(() => {
    const close = () => props.close();
    dialog.addEventListener("close", close);
    dialog.showModal();
    const expires = Date.parse(props.issuedAt) + 10 * 60 * 1000;
    const timer = invite && Number.isFinite(expires)
      ? setTimeout(() => props.close(true), Math.max(0, expires - Date.now())) : undefined;
    onCleanup(() => {
      clearTimeout(timer);
      field.value = "";
      dialog.removeEventListener("close", close);
      dialog.close();
    });
  });

  return <dialog ref={dialog} class={s.modal + " " + s.handoff} aria-labelledby={id}>
    <header><h1 id={id} tabIndex={-1} autofocus>{invite ? "Claim in a terminal" : "Install the " + value.scope + " key"}</h1></header>
    <strong class={s.address}>{value.address}</strong>
    <p id={id + "-terms"}>{invite
      ? "This code appears once. It works for one claim within 10 minutes of issue. A new invitation for this name replaces it."
      : "Anyone with this bearer key can use the agent’s " + value.scope + " permission until you revoke or replace it. It appears once. If lost, rotate again."}</p>
    <Show when={invite}>
      <p>Keep any profile from an earlier attempt. Run status with that profile and refresh Agents in another tab.
        If the name is still unclaimed, use a new filename after -profile in the command below.</p>
    </Show>
    <div class={s.command}>
      <strong><Terminal size={17} aria-hidden="true" />From the repository root</strong>
      <code>{command}</code>
    </div>
    <p>{invite
      ? "Keep the private client directory outside the dashboard profile. Choose a strong passphrase of at least 12 characters. Enter the code only at the hidden prompt."
      : "Set -profile to the original encrypted profile. Enter its passphrase, then the key at the hidden prompt."}</p>
    <label for={id + "-secret"}>{label}</label>
    <textarea id={id + "-secret"} ref={field} readOnly autocomplete="off" spellcheck={false}
      aria-describedby={id + "-terms"} rows={3} value={value.secret} />
    <Show when={invite}><p>After the claim, refresh Agents and compare all 16 digits with the terminal before approving.</p></Show>
    <footer><button class={s.primary} type="button" onClick={() => dialog.close()}>Close</button></footer>
  </dialog>;
}
