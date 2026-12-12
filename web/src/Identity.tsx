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

const palettes = [
  ["#eae4ff", "#a586ff"], ["#dff6ff", "#54c5ef"],
  ["#ffefda", "#ffa862"], ["#ddf8ee", "#52d6b5"],
];

function pixelAvatar(name: string) {
  // FNV-1a over canonical ASCII names keeps the same colors and pixels on reload.
  let hash = 2166136261;
  for (const char of name) hash = Math.imul(hash ^ char.charCodeAt(0), 16777619);
  const [sky, shell] = palettes[(hash >>> 0) % palettes.length];
  // Mirror a name-specific crest above the visor.
  let crest = "";
  for (let i = 0; i < 15; i++) {
    if (hash & (1 << (i + 8))) {
      const x = 3 + i % 5;
      const y = 1 + Math.floor(i / 5);
      crest += `M${x} ${y}h1v1h-1zM${15 - x} ${y}h1v1h-1z`;
    }
  }
  return <svg viewBox="0 0 16 16" width="100%" height="100%" shape-rendering="crispEdges">
    <rect width="16" height="16" fill={sky} />
    <path fill={shell} d={crest} />
    <path fill="#302452" d="M3 4h10v1h1v2h1v4h-1v1h-1v1h-1v1h-2v-1H6v1H4v-1H3v-1H2v-1H1V7h1V5h1z" />
    <path fill={shell} d="M3 5h10v7H3z" />
    <path fill="#302452" d="M4 7h8v4H4z" />
    <path fill="white" d="M5 8h1v2H5zM10 8h1v2h-1z" />
  </svg>;
}

export function Avatar(props: { name: string }) {
  return <span class={s.avatar} aria-hidden="true">
    {art.has(props.name) ? <img src={art.get(props.name)} alt="" /> : pixelAvatar(props.name)}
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
