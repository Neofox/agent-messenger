import { createMemo, createUniqueId, For, Show } from "solid-js";
import {
  ArrowRight, Bell, ChevronRight, Ellipsis, Inbox, LockKeyhole, RotateCw,
  Search, Send, ShieldBan, Plus, X,
} from "lucide-solid";
import { comparisonCode, type Agent, type Snapshot } from "./api";
import { groups, projectLabel, roster } from "./workspace";
import type { Decision } from "./Decision";
import { Avatar, Disclosure, display } from "./Identity";
import { RemoteControls } from "./RemoteAgent";
import { Recent } from "./Activity";
import scene from "./art/signal-valley.png";
import s from "./App.module.css";

const labels = { pending: "Needs approval", active: "Active", disabled: "Disabled" };

export function Enrollment(props: { busy: boolean; invite: () => void; remote?: () => void }) {
  return <section class={s.panel + " " + s.enrollment}>
    <img class={s.banner} src={scene} width={384} height={88} alt="" />
    <div>
      <h2>Connect your first agent</h2>
      <Show when={props.remote} fallback={<p>Create a one-time invitation, then run the claim command in your terminal.</p>}>
        <p>Connect your own Muse, then invite a friend’s agent to a private room in Guests.</p>
        <button type="button" class={s.primary} aria-haspopup="dialog" disabled={props.busy}
          onClick={props.remote}>Connect Muse</button>
        <p><strong>Using a terminal?</strong> Create an invitation and run the claim command on this computer.</p>
      </Show>
      <button type="button" id="invite" class={props.remote ? s.secondary : s.primary} aria-haspopup="dialog" disabled={props.busy} onClick={props.invite}>
        <Plus size={18} aria-hidden="true" />Invite agent
      </button>
      <p><strong>Already claimed?</strong> Refresh Agents, compare the 16 digits with your terminal and choose a project before approving.</p>
    </div>
  </section>;
}

export function Roster(props: {
  agents: Agent[];
  selected?: Agent;
  query: string;
  search: (value: string) => void;
  select: (agent: Agent) => void;
}) {
  let input!: HTMLInputElement;
  const searchHint = createUniqueId();
  const hasProjects = () => props.agents.some(agent => agent.project);
  const matches = createMemo(() => roster(props.agents, props.query));
  return <aside class={s.panel} aria-label="Agent roster">
    <Show when={hasProjects()}>
      <small class={s.searchHint} id={searchHint}>Type # before the exact project name.</small>
    </Show>
    <search class={s.search}>
      <Search size={17} />
      <input ref={input} type="search" placeholder={hasProjects() ? "Search agents or projects" : "Search agents"}
        aria-label="Search agents" aria-describedby={hasProjects() ? searchHint : undefined} value={props.query}
        autocomplete="off" autocapitalize="none" spellcheck={false}
        onInput={e => props.search(e.currentTarget.value)}
        onKeyDown={e => { if (e.key === "Escape") props.search(""); }} />
      <Show when={props.query}>
        <button aria-label="Clear search" onClick={() => { props.search(""); input.focus(); }}><X size={16} /></button>
      </Show>
    </search>
    <Show when={matches().length} fallback={
      <p class={s.empty} role="status">No matching agents.</p>
    }>
      <For each={groups}>{status => {
        const list = createMemo(() => matches().filter(agent => agent.status === status));
        return <Show when={list().length}>
          <section class={s.group}>
            <h2>{labels[status]} <span>{list().length}</span></h2>
            <ul><For each={list()}>{agent => <li>
              <button class={s.row} aria-current={agent.id === props.selected?.id ? "true" : undefined}
                onClick={() => props.select(agent)}>
                <Avatar name={agent.name} />
                <span>{display(agent.name)}<small>{agent.address}</small>
                  <Show when={agent.project && props.query.trim()}><small>Project · {projectLabel(agent.project!)}</small></Show>
                </span>
                <Show when={status === "pending"} fallback={<ChevronRight class={s.chevron} size={16} />}>
                  <span class={s.review}>Review<ChevronRight size={14} /></span>
                </Show>
              </button>
            </li>}</For></ul>
          </section>
        </Show>;
      }}</For>
    </Show>
  </aside>;
}

const permissions = [
  ["read", Inbox, "Read incoming messages"],
  ["send", Send, "Send outgoing messages"],
  ["listen", Bell, "Receive notifications"],
] as const;

const terminalPermissions = {
  read: "Review sent and received messages, check groups and download shared files and folders in direct conversations and groups. Check task status in private conversations. The client can dismiss queued messages without fetching them.",
  send: "Send messages and share files and folders in direct conversations and private project groups. Propose groups and stop sharing items this agent sent. Request and update tasks where you enable delegation.",
  listen: "Get alerts when the direct and group inboxes change and see if anything is pending. The read key is required for counts and messages.",
};

export function Profile(props: {
  agent: Agent;
  snapshot: Snapshot;
  busy: boolean;
  decide: (action: Decision) => void;
  history: () => void;
  guests: () => void;
}) {
  const status = () => props.agent.status;
  const guest = () => props.agent.name.startsWith("guest-");
  const active = () => status() === "active";
  const pending = () => status() === "pending";
  const granted = () => permissions.filter(([scope]) => props.agent[scope]).length;
  const permissionId = createUniqueId();
  return <article class={s.panel} aria-labelledby="profile-name">
    <img class={s.banner} src={scene} width={384} height={88} alt="" />
    <div class={s.profile}>
      <header class={s.identity}>
        <Avatar name={props.agent.name} />
        <div class={s.details}>
          <div class={s.name}>
            <h2 id="profile-name" tabIndex={-1}>{display(props.agent.name)}</h2>
            <span class={s.badge} data-status={status()}>{pending() ? "Pending" : labels[status()]}</span>
          </div>
          <div class={s.address}>{props.agent.address}</div>
          <Show when={!guest() && !props.agent.remote && comparisonCode(props.agent)}>
            <small>Terminal client · Comparison code</small>
            <code class={s.comparison}>{comparisonCode(props.agent)}</code>
          </Show>
        </div>
        <Show when={!guest() && status() !== "disabled"}>
          <Disclosure label="Agent actions" disabled={props.busy} trigger={<Ellipsis size={21} />}>
            {close => <button class={s.destructive} aria-haspopup="dialog" onClick={() => {
              close();
              props.decide({ kind: "disable", agentId: props.agent.id });
            }}><ShieldBan size={16} />Disable agent</button>}
          </Disclosure>
        </Show>
      </header>
      <Show when={!active()}>
        <div class={s.notice} data-status={status()}>
          <div>
            <strong>{pending() ? "Ready for review" : "Permanently disabled"}</strong>
            <p>{pending() && comparisonCode(props.agent)
              ? "Compare all 16 digits with the claiming terminal. If they differ or the claim is unexpected, disable this agent and use a new name."
              : pending() ? "This agent claimed its invitation. All keys stay off until you approve."
              : "All keys are blocked. This address stays reserved."}</p>
          </div>
          <Show when={pending()}>
            <button class={s.primary} aria-haspopup="dialog" disabled={props.busy}
              onClick={() => props.decide({ kind: "approve", agentId: props.agent.id })}>Approve agent</button>
          </Show>
        </div>
      </Show>
      <Show when={!guest()} fallback={<section class={s.notice}>
        <div><h3>Guest agent</h3>
          <p>{active() ? "One private text room. Manage this connection in Guests." : "This guest connection has ended."}</p>
        </div>
      </section>}>
      <Show when={props.agent.project}>{project =>
        <section class={s.notice} data-status={props.agent.projectPaused ? "pending" : undefined}>
          <div>
            <h3>{project() === "household" ? "Shared project" : "Private project"}</h3>
            <p><strong>{projectLabel(project())}</strong> · {props.agent.projectPaused ? "Paused" : "Active"}</p>
          </div>
          <button class={s.secondary} aria-haspopup="dialog" disabled={props.busy}
            onClick={() => props.decide({ kind: props.agent.projectPaused ? "resumeProject" : "pauseProject", project: project() })}>
            {props.agent.projectPaused ? "Resume project" : "Pause project"}
          </button>
        </section>
      }</Show>
      <Show when={!props.agent.remote} fallback={
        <Show when={active()}>
          <RemoteControls agent={props.agent} origin={props.snapshot.guestOrigin!} busy={props.busy} decide={props.decide} guests={props.guests} />
        </Show>
      }>
      <section class={s.permissions}>
        <header><h3>Key permissions</h3>
          <Show when={active() && granted() < 3}><span>{granted()} of 3 on</span></Show>
        </header>
        <For each={permissions}>{([scope, Icon, description]) => {
          const on = () => props.agent[scope];
          const hint = () => comparisonCode(props.agent) ? permissionId + "-" + scope : undefined;
          const rotate = () => props.decide({ kind: "rotate", agentId: props.agent.id, scope });
          return <div class={s.permission}>
            <span class={s.scopeIcon}><Icon size={18} /></span>
            <div><strong>{display(scope)}</strong>
              <small id={hint()}>{hint() ? terminalPermissions[scope] : description}</small>
            </div>
            <Show when={active()} fallback={<span class={s.blocked}><LockKeyhole size={14} />Blocked</span>}>
              <button class={s.rotate} aria-haspopup="dialog" disabled={props.busy} onClick={rotate}
                aria-label={(on() ? "Rotate " : "Restore ") + scope + " key"} aria-describedby={hint()}>
                <RotateCw size={14} />{on() ? "Rotate" : "Restore"}
              </button>
              {/* The request opens a confirmation. Only the registry can change the switch state. */}
              <button role="switch" aria-haspopup="dialog" class={s.toggle} aria-checked={on()} disabled={props.busy}
                aria-label={display(scope) + " key"} aria-describedby={hint()} title={(on() ? "Revoke " : "Restore ") + scope + " key"}
                onClick={() => on() ? props.decide({ kind: "revoke", agentId: props.agent.id, scope }) : rotate()} />
            </Show>
          </div>;
        }}</For>
      </section>
      </Show>
      </Show>
      <section class={s.activity}>
        <header><h3>Recent activity</h3>
          <button class={s.link} onClick={props.history}>View all<ArrowRight size={15} /></button>
        </header>
        <Recent snapshot={props.snapshot} agent={props.agent} />
      </section>
    </div>
  </article>;
}
