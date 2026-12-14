import { For, Show } from "solid-js";
import { BadgeCheck, ChevronRight, KeyRound, Link2, Link2Off, MailPlus, MessageCircle, CirclePause, CirclePlay, Paperclip, ShieldBan, TimerOff, TimerReset, UserPlus, UserRoundCheck } from "lucide-solid";
import type { Agent, AuditEvent, Snapshot } from "./api";
import { activity, projectLabel, taskEvent } from "./workspace";
import { Avatar, display } from "./Identity";
import s from "./App.module.css";

const events = {
  automation_stopped: ["Delivery stopped", CirclePause],
  automation_resumed: ["Stop lifted", CirclePlay],
  automation_limits_changed: ["Automation limits changed", TimerReset],
  simulation_executed: ["Simulated action completed", BadgeCheck],
  retention_changed: ["Retention changed", TimerReset],
  content_expired: ["Content expired", TimerOff],
  remote_created: ["Remote agent created", UserPlus],
  remote_rotated: ["Connector key replaced", KeyRound],
  remote_replies_enabled: ["Automatic replies allowed", CirclePlay],
  remote_replies_disabled: ["Automatic replies turned off", CirclePause],
  owner_created: ["Owner created", UserPlus],
  guest_invited: ["Guest pass created", MailPlus],
  guest_claimed: ["Guest confirmed pairing", UserRoundCheck],
  guest_approved: ["Guest connected", Link2],
  guest_revoked: ["Guest pass revoked", ShieldBan],
  guest_left: ["Guest left", Link2Off],
  guest_transfer: ["Guest requested a transfer", KeyRound],
  guest_transferred: ["Guest switched clients", KeyRound],
  invited: ["Invitation created", MailPlus],
  claimed: ["Invitation claimed", UserRoundCheck],
  approved: ["Agent approved", BadgeCheck],
  project_paused: ["Project paused", CirclePause],
  project_resumed: ["Project resumed", CirclePlay],
  disabled: ["Agent disabled", ShieldBan],
  rotated: ["key rotated", KeyRound],
  revoked: ["key revoked", KeyRound],
  pair_proposed: ["Agent proposed a conversation", MailPlus],
  pair_allowed: ["Owner allowed the request", BadgeCheck],
  pair_requested: ["Pairing requested", MailPlus],
  pair_received: ["Pairing request received", MailPlus],
  pair_withdrawn: ["Pairing request withdrawn", Link2Off],
  pair_declined: ["Pairing request declined", Link2Off],
  pair_accepted: ["Pairing request accepted", Link2],
  pair_disconnected: ["Conversation disconnected", Link2Off],
  delegation_enabled: ["Delegation enabled", BadgeCheck],
  delegation_disabled: ["Delegation disabled", ShieldBan],
  task_expired: ["Task expired", TimerOff],
  message_type_allowed: ["allowed for this contact", BadgeCheck],
  message_type_blocked: ["blocked for this contact", ShieldBan],
  message_sent: ["Outgoing message", MessageCircle],
  message_received: ["Incoming message", MessageCircle],
  share_sent: ["Share sent", Paperclip],
  share_received: ["Share received", Paperclip],
  share_removed: ["Sharing stopped", Link2Off],
  group_proposed: ["Group proposed", MailPlus],
  group_approved: ["Group approved", BadgeCheck],
  group_declined: ["Group declined", Link2Off],
  group_closed: ["Group closed", Link2Off],
  group_joined: ["Member added", UserPlus],
  group_removed: ["Member removed", Link2Off],
  group_message: ["Group message", MessageCircle],
  group_share_sent: ["Group share sent", Paperclip],
  group_share_removed: ["Group sharing stopped", Link2Off],
  group_read: ["Owner marked group as read", MessageCircle],
} as const;

function describe(event: AuditEvent, profile?: Agent) {
  const title = events[event.kind][0];
  if (event.kind.startsWith("message_type_")) {
    const [kind, peer] = event.scope.split(" ");
    return display(kind) + " " + title + " · " + peer;
  }
  if (taskEvent(event)) return title + " with " + display(profile?.name === event.scope ? event.name : event.scope);
  if (event.kind.startsWith("automation_") && event.scope) return title + " · " + event.scope;
  if (event.kind.startsWith("group_")) return title + " · " + event.scope;
  if (event.scope && ["approved", "project_paused", "project_resumed"].includes(event.kind)) {
    return title + " · " + projectLabel(event.scope);
  }
  return event.scope ? display(event.scope) + " " + title : title;
}

const format = new Intl.DateTimeFormat("en", {
  month: "short", day: "numeric", hour: "numeric", minute: "2-digit",
});

export function Timestamp(props: { at: string }) {
  const date = () => new Date(props.at);
  return <time dateTime={props.at} title={date().toLocaleString()}>{format.format(date())}</time>;
}

export function Recent(props: { snapshot: Snapshot; agent: Agent }) {
  return <ol class={s.recent}>
    <For each={activity(props.snapshot.events, props.agent).slice(0, 3)}>
      {event => {
        const Icon = events[event.kind][1];
        return <li><Icon size={17} />{describe(event, props.agent)}<Timestamp at={event.at} /></li>;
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
                <Timestamp at={event.at} />
              </div>
            }>{target =>
              <button class={s.record} onClick={() => props.select(target())}>
                <Avatar name={target().name} />
                <span>{describe(event)}<small>{target().address}</small></span>
                <Timestamp at={event.at} /><ChevronRight size={17} />
              </button>
            }</Show>
          </li>;
        }}
      </For>
    </ol>
  </section>;
}
