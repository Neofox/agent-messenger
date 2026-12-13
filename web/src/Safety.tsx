import { createMemo, createSignal, createUniqueId, For, Show } from "solid-js";
import { CirclePlay, Gauge, OctagonPause } from "lucide-solid";
import { limitFields, type AutomationAction, type AutomationLimits, type ResumeAutomation } from "./automation";
import type { Snapshot } from "./api";
import s from "./App.module.css";
import c from "./Safety.module.css";

const scopes = [
  ["project", "Projects", "executions", "simulations"],
  ["agent", "Agents", "messages", "messages"],
  ["thread", "Conversations", "turns", "turns"],
  ["group", "Groups", "turns", "turns"],
] as const;

export function Safety(props: {
  snapshot: Snapshot;
  busy: boolean;
  submit: (before: Snapshot, action: AutomationAction) => void;
  decide: (decision: ResumeAutomation) => void;
}) {
  const policy = () => props.snapshot.automation!;
  const limits = createMemo(() => policy().limits, undefined, {
    equals: (a, b) => !!a && limitFields.every(([key]) => a[key] === b[key]),
  });

  return <div class={c.layout}>
    <section class={s.panel + " " + c.panel}>
      <h2><OctagonPause size={21} aria-hidden="true" />Emergency stops</h2>
      <p>Stop new delivery in both directions immediately. Stopping an agent also blocks groups they belong to.
        Affected tasks and pending approvals end permanently. History and existing files stay available.</p>
      <Show when={policy().targets.length} fallback={<p>Approve an agent to see controls for its project and conversations here.</p>}>
        <For each={scopes}>{([scope, heading, limit, unit]) => {
          // Keep each button and its focus across a poll or stop. Never reuse it for another ID.
          const rows = createMemo(() => new Map(policy().targets.filter(t => t.scope === scope).map(t => [t.target, t])));
          return <Show when={rows().size}>
            <h3>{heading}</h3>
            <ul>
              <For each={Array.from(rows().keys())}>{target => {
                const row = () => rows().get(target)!;
                const stopped = () => row().stopped;
                return <li>
                  <div>
                    <strong>{row().label}</strong>
                    <small>{row().used} of {limits()[limit]} {unit} in the last hour</small>
                    <Show when={stopped() || row().blocked}>
                      <small class={c.stopped}>{stopped() ? "Stopped" : "Blocked by another stop"}</small>
                    </Show>
                  </div>
                  <button type="button" class={stopped() ? s.secondary : c.stop}
                    aria-label={(stopped() ? "Resume " : "Stop ") + row().label}
                    aria-haspopup={stopped() ? "dialog" : undefined}
                    aria-disabled={props.busy || undefined} onClick={() => {
                      if (props.busy) return;
                      if (stopped()) props.decide({ kind: "resumeAutomation", scope, target });
                      else props.submit(props.snapshot, { kind: "stopAutomation", scope, target });
                    }}>
                    <Show when={stopped()} fallback={<><OctagonPause size={16} aria-hidden="true" />Stop</>}>
                      <CirclePlay size={16} aria-hidden="true" />Resume
                    </Show>
                  </button>
                </li>;
              }}</For>
            </ul>
          </Show>;
        }}</For>
      </Show>
    </section>
    <Show when={limits()} keyed>{current =>
      <LimitForm current={current} busy={props.busy}
        save={limits => props.submit(props.snapshot, { kind: "setAutomationLimits", limits })} />
    }</Show>
  </div>;
}

function LimitForm(props: { current: AutomationLimits; busy: boolean; save: (limits: AutomationLimits) => void }) {
  const id = createUniqueId();
  const [draft, setDraft] = createSignal(props.current);
  const changed = () => limitFields.some(([key]) => draft()[key] !== props.current[key]);

  return <section class={s.panel + " " + c.panel}>
    <h2 id={id}><Gauge size={21} aria-hidden="true" />Automation limits</h2>
    <p>These rolling limits apply across your projects. Shared conversations use the lower turn and speaker change limits.</p>
    <form method="post" aria-labelledby={id} onSubmit={event => {
      event.preventDefault();
      if (props.busy || !changed()) return;
      props.save(draft());
    }}>
      <For each={limitFields}>{([key, label, hint, max]) => {
        const [invalid, setInvalid] = createSignal(false);
        const field = id + key;
        return <div class={c.field}>
          <div>
            <label for={field}>{label}</label>
            <small id={field + "-hint"}>{hint}</small>
          </div>
          <input type="number" inputmode="numeric" id={field} name={key} value={props.current[key]}
            min={1} max={max} step={1} required aria-invalid={invalid()}
            aria-describedby={field + "-hint" + (invalid() ? " " + field + "-error" : "")}
            onInvalid={() => setInvalid(true)}
            onBlur={e => setInvalid(!e.currentTarget.validity.valid)}
            onInput={e => {
              if (e.currentTarget.validity.valid) setInvalid(false);
              setDraft({ ...draft(), [key]: e.currentTarget.valueAsNumber });
            }} />
          <Show when={invalid()}>
            <small id={field + "-error"} class={s.invalid}>Enter a whole number from 1 to {max}.</small>
          </Show>
        </div>;
      }}</For>
      <button type="submit" class={s.primary} disabled={!changed()} aria-disabled={props.busy || undefined}>Save limits</button>
    </form>
    <p>Each retry key permits up to eight identical retries. A retry reuses the original result without spending another slot.</p>
  </section>;
}
