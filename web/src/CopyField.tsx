import { createUniqueId, onCleanup, Show } from "solid-js";
import { Copy } from "lucide-solid";
import { createStatus } from "./workspace";
import s from "./App.module.css";
import g from "./CopyField.module.css";

export function CopyField(props: { label: string; value: string; hint: string; button?: string; secret?: boolean }) {
  const id = createUniqueId();
  const commands = "CommandEvent" in window;
  const [status, announce] = createStatus();
  let field!: HTMLTextAreaElement | HTMLInputElement;
  onCleanup(() => { field.value = ""; });

  async function copy() {
    try {
      await navigator.clipboard.writeText(field.value);
      if (field.isConnected) announce(status() === "Copied" ? "Copied\u00a0" : "Copied");
    } catch {
      if (!field.isConnected) return;
      if (field instanceof HTMLInputElement) field.type = "text";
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
    {props.secret ? <input id={id} ref={el => field = el} type="password"
      readOnly autocomplete="off" spellcheck={false} aria-describedby={props.hint}
      value={props.value} onBlur={e => e.currentTarget.type = "password"} on:command={commands ? copy : undefined} /> :
    <textarea id={id} ref={el => field = el} rows={props.button ? 3 : 6}
      readOnly autocomplete="off" spellcheck={false} aria-describedby={props.hint}
      value={props.value} onFocus={e => e.currentTarget.select()} on:command={commands ? copy : undefined} />}
    <Show when={props.button}>
      <button class={s.primary + " " + g.copy} type="button" command="--copy" commandfor={id}
        onClick={commands ? undefined : copy}>
        <Copy size={16} aria-hidden="true" />{props.button}
      </button>
    </Show>
  </>;
}
