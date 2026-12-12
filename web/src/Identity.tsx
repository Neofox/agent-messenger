import { createEffect, createSignal, createUniqueId, onCleanup, type JSX } from "solid-js";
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
    {art.has(props.name) ? <img src={art.get(props.name)} alt="" width={24} height={24} /> : pixelAvatar(props.name)}
  </span>;
}

export function Disclosure(props: {
  label: string;
  trigger: JSX.Element;
  disabled?: boolean;
  children: (close: () => void) => JSX.Element;
}) {
  const id = createUniqueId();
  const native = Object.hasOwn(HTMLElement.prototype, "popover");
  let trigger!: HTMLButtonElement;
  let panel!: HTMLDivElement;
  const [open, setOpen] = createSignal(false);
  function dismiss() {
    if (native && panel.matches(":popover-open")) panel.hidePopover();
    setOpen(false);
  }
  function close() {
    dismiss();
    trigger.focus();
  }
  createEffect(() => {
    if (props.disabled) dismiss();
  });
  createEffect(() => {
    if (native || !open()) return;
    function outside(event: PointerEvent) {
      const target = event.target as Node;
      if (!trigger.contains(target) && !panel.contains(target)) dismiss();
    }
    function escape(event: KeyboardEvent) {
      if (event.key === "Escape") close();
    }
    document.addEventListener("pointerdown", outside);
    document.addEventListener("keydown", escape);
    onCleanup(() => {
      document.removeEventListener("pointerdown", outside);
      document.removeEventListener("keydown", escape);
    });
  });
  return <div class={s.disclosure} onFocusOut={e => {
    if (e.relatedTarget instanceof Node && !e.currentTarget.contains(e.relatedTarget)) dismiss();
  }}>
    <button ref={trigger} class={s.trigger} type="button" aria-controls={id} aria-expanded={open()}
      aria-label={props.label} title={props.label} disabled={props.disabled}
      popovertarget={native ? id : undefined} onClick={native ? undefined : () => setOpen(value => !value)}>
      {props.trigger}
    </button>
    <div ref={panel} class={s.popover} id={id} popover={native ? "auto" : undefined}
      hidden={!native && !open()} onToggle={e => setOpen(e.newState === "open")}>
      {props.children(close)}
    </div>
  </div>;
}
