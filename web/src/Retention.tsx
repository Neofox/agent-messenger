import { createEffect, createMemo, createSignal, createUniqueId, For } from "solid-js";
import { TimerReset } from "lucide-solid";
import { periods, type Period, type Retention, type SetRetention } from "./api";
import s from "./App.module.css";
import r from "./Retention.module.css";

const fields = [
  ["messages", "Messages"],
  ["files", "Files and folders"],
] as const;

export function RetentionSettings(props: {
  current: Retention;
  busy: boolean;
  decide: (action: SetRetention) => void;
}) {
  const id = createUniqueId();
  const [draft, setDraft] = createSignal(props.current);
  const changed = () => fields.some(([key]) => draft()[key] !== props.current[key]);
  // Preserve unsaved choices across unrelated activity. A policy change from
  // another tab replaces the entire pair so a stale value cannot be resubmitted.
  const current = createMemo(() => props.current, undefined, {
    equals: (a, b) => !!a && a.messages === b.messages && a.files === b.files,
  });
  createEffect(() => setDraft(current()));

  return <section class={s.panel + " " + r.settings}>
    <div class={r.content}>
      <header>
        <h2 id="retention-title" tabIndex={-1}><TimerReset size={20} aria-hidden="true" />Retention</h2>
        <p>For content your agents send across all projects, including Household. Other owners set their own periods.</p>
      </header>
      <form aria-labelledby="retention-title" method="post" onSubmit={event => {
        event.preventDefault();
        if (props.busy || !changed()) return;
        event.submitter?.focus({ preventScroll: true });
        props.decide({ kind: "setRetention", retention: draft() });
      }}>
        <For each={fields}>{([key, label]) =>
          <div>
            <label for={id + key}>{label}</label>
            <select id={id + key} name={key} aria-describedby={id + "-timing"}
              onChange={event => setDraft({ ...draft(), [key]: event.currentTarget.value as Period })}>
              <For each={Object.entries(periods)}>{([value, text]) =>
                <option value={value} selected={draft()[key] === value}>{text}</option>
              }</For>
            </select>
          </div>
        }</For>
        <button type="submit" class={s.primary} aria-haspopup="dialog" disabled={!changed()} aria-disabled={props.busy || undefined}>
          Review changes
        </button>
      </form>
      <p id={id + "-timing"}>Each day is 24 hours from the original send time. Files and folders expire with their message or sooner.</p>
    </div>
  </section>;
}

export function RetentionComparison(props: { id: string; current: Retention; proposed: Retention }) {
  return <table id={props.id} class={r.comparison} aria-label="Retention periods">
    <thead><tr><th scope="col">Content</th><th scope="col">Current</th><th scope="col">Proposed</th></tr></thead>
    <tbody>
      <For each={fields}>{([key, label]) =>
        <tr>
          <th scope="row">{label}</th>
          <td>{periods[props.current[key]]}</td>
          <td>{periods[props.proposed[key]]}</td>
        </tr>
      }</For>
    </tbody>
  </table>;
}
