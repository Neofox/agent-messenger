import { For, Show } from "solid-js";
import { BadgeCheck, ChevronRight, KeyRound, MailPlus, ShieldBan, UserPlus, UserRoundCheck } from "lucide-solid";
import type { Agent, AuditEvent, Snapshot } from "./api";
import { activity } from "./workspace";
import { Avatar, display } from "./Identity";
import s from "./App.module.css";

const events = {
  owner_created: ["Demo owner created", UserPlus],
  invited: ["Invitation created", MailPlus],
  claimed: ["Invitation claimed", UserRoundCheck],
  approved: ["Agent approved", BadgeCheck],
  disabled: ["Agent disabled", ShieldBan],
  rotated: ["key rotated", KeyRound],
  revoked: ["key revoked", KeyRound],
} as const;

function describe(event: AuditEvent) {
  const title = events[event.kind][0];
  return event.scope ? display(event.scope) + " " + title : title;
}

const format = new Intl.DateTimeFormat("en", {
  month: "short", day: "numeric", hour: "numeric", minute: "2-digit",
});

function Timestamp(props: { event: AuditEvent }) {
  const date = new Date(props.event.at);
  return <time dateTime={props.event.at} title={date.toLocaleString()}>{format.format(date)}</time>;
}

export function Recent(props: { snapshot: Snapshot; agent: Agent }) {
  return <ol class={s.recent}>
    <For each={activity(props.snapshot.events, props.agent).slice(0, 3)}>
      {event => {
        const Icon = events[event.kind][1];
        return <li><Icon size={17} />{describe(event)}<Timestamp event={event} /></li>;
      }}
    </For>
  </ol>;
}

export function Activity(props: {
  snapshot: Snapshot;
  filter: string;
  setFilter: (id: string) => void;
  select: (agent: Agent) => void;
}) {
  const agents = () => props.snapshot.agents;
  const selected = () => agents().find(agent => agent.id === props.filter);
  return <section class={s.panel}>
    <div class={s.filter}>
      <h2>{display(props.snapshot.owner)}’s activity</h2>
      <select aria-label="Filter activity by agent" onChange={e => props.setFilter(e.currentTarget.value)}>
        <option value="" selected={!selected()}>All agents</option>
        <For each={agents()}>{agent =>
          <option value={agent.id} selected={agent.id === props.filter}>{display(agent.name)}</option>
        }</For>
      </select>
    </div>
    <ol class={s.history}>
      <For each={activity(props.snapshot.events, selected())} fallback={<li class={s.empty}>No activity yet.</li>}>
        {event => {
          const agent = agents().find(a => event.agentId ? a.id === event.agentId : a.name === event.name);
          const Icon = events[event.kind][1];
          return <li>
            <Show when={agent} fallback={
              <div class={s.record}>
                <Icon />
                <span>{describe(event)}{event.name && <small>@{props.snapshot.owner}/{event.name}</small>}</span>
                <Timestamp event={event} />
              </div>
            }>{target =>
              <button class={s.record} onClick={() => props.select(target())}>
                <Avatar name={target().name} />
                <span>{describe(event)}<small>{target().address}</small></span>
                <Timestamp event={event} /><ChevronRight size={17} />
              </button>
            }</Show>
          </li>;
        }}
      </For>
    </ol>
  </section>;
}
