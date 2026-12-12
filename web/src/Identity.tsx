import { createSignal, onCleanup, onMount, type JSX } from "solid-js";
import artMuse from "./art/muse.png";
import artCodex from "./art/codex.png";
import artDeepSeek from "./art/deepseek.png";
import artGemini from "./art/gemini.png";
import artScout from "./art/scout.png";
import s from "./App.module.css";

const art = new Map([
  ["muse", artMuse], ["codex", artCodex], ["deepseek", artDeepSeek],
  ["gemini", artGemini], ["scout", artScout],
]);

export function display(name: string) {
  return name === "deepseek" ? "DeepSeek" : name.charAt(0).toUpperCase() + name.slice(1);
}

export function Avatar(props: { name: string }) {
  return <span class={s.avatar} aria-hidden="true">
    {art.has(props.name) ? <img src={art.get(props.name)} alt="" /> : display(props.name).charAt(0)}
  </span>;
}

export function Disclosure(props: {
  label: string;
  trigger: JSX.Element;
  disabled?: boolean;
  children: (close: () => void) => JSX.Element;
}) {
  let root!: HTMLDivElement;
  let trigger!: HTMLButtonElement;
  const [open, setOpen] = createSignal(false);
  function close() {
    trigger.focus();
    setOpen(false);
  }
  function outside(event: Event) {
    if (!root.contains(event.target as Node)) setOpen(false);
  }
  onMount(() => {
    document.addEventListener("pointerdown", outside);
    document.addEventListener("focusin", outside);
  });
  onCleanup(() => {
    document.removeEventListener("pointerdown", outside);
    document.removeEventListener("focusin", outside);
  });
  return <div ref={root} class={s.disclosure} onKeyDown={e => {
    if (open() && e.key === "Escape") close();
  }}>
    <button ref={trigger} class={s.trigger} aria-expanded={open()} aria-label={props.label}
      title={props.label} disabled={props.disabled} onClick={() => setOpen(!open())}>
      {props.trigger}
    </button>
    {open() && <div class={s.popover}>{props.children(close)}</div>}
  </div>;
}
