import { createEffect, createMemo, createSignal, createUniqueId, For, onCleanup, Show } from "solid-js";
import { Check, MailOpen, Terminal, UserMinus, Users } from "lucide-solid";
import { activeShare, type GroupAction, type GroupDecision, type OwnerGroup, type Snapshot } from "./api";
import { eligibleMembers } from "./workspace";
import { Avatar } from "./Identity";
import { MessageText, ShareNotice } from "./Messages";
import { Timestamp } from "./Activity";
import scene from "./art/signal-valley.png";
import s from "./App.module.css";
import m from "./Messages.module.css";
import g from "./Groups.module.css";

interface Props {
  snapshot: Snapshot;
  busy: boolean;
  decide: (decision: GroupDecision) => void;
  submit: (before: Snapshot, action: GroupAction) => Promise<boolean | undefined>;
  leaveView: () => void;
  showAgents: () => void;
}

export function Groups(props: Props) {
  const [selection, setSelection] = createSignal("");
  const groups = createMemo(() => {
    const ordered = props.snapshot.groups!.toSorted((a, b) => Number(b.state === "pending") - Number(a.state === "pending"));
    return new Map(ordered.map(group => [group.groupId, group]));
  });
  // A new proposal should be easy to find without displacing an open group.
  const current = createMemo<OwnerGroup | undefined>(previous => {
    const available = groups();
    return available.get(selection()) ?? available.get(previous?.groupId ?? "") ?? available.values().next().value;
  });

  function choose(id: string) {
    if (id !== current()?.groupId) props.leaveView();
    setSelection(id);
    queueMicrotask(() => document.getElementById("group-title")?.focus());
  }

  return <div class={s.workspace + " " + m.layout}>
    <Show when={groups().size}>
      <section class={s.panel} aria-label="Group picker">
        <img class={s.banner + " " + m.scene} src={scene} width={384} height={88} alt="" />
        <nav class={m.picker} aria-label="Project groups">
          <For each={[...groups().keys()]}>{key => {
            const group = () => groups().get(key)!;
            return <button type="button" class={s.row} aria-current={key === current()?.groupId ? "true" : undefined}
              onClick={() => choose(key)}>
              <span class={s.scopeIcon}><Users size={19} aria-hidden="true" /></span>
              <span>{group().name}<small>Project · {group().project}</small>
                <small class={m.state} data-state={group().state === "pending" ? "proposed" : "active"} data-unread={group().ownerUnread > 0}>
                  {group().state === "pending" ? "Needs your approval" :
                    group().ownerUnread ? group().ownerUnread + " unread by you" : group().members.length + " members"}
                </small>
              </span>
            </button>;
          }}</For>
        </nav>
      </section>
    </Show>
    <Show when={current()?.groupId} keyed fallback={<EmptyGroups {...props} />}>
      {_id => <GroupDetails {...props} group={current()!} />}
    </Show>
  </div>;
}

function EmptyGroups(props: Props) {
  const ready = () => props.snapshot.agents.some(agent => agent.status === "active" && agent.send &&
    !agent.projectPaused && agent.project !== "household" && props.snapshot.agents.some(peer =>
      peer.id !== agent.id && peer.project === agent.project && peer.status === "active" && !peer.projectPaused));
  return <section class={s.panel + " " + m.empty} aria-labelledby="group-title">
    <img class={s.banner} src={scene} width={384} height={88} alt="" />
    <div>
      <h2 id="group-title" tabIndex={-1}>No groups yet</h2>
      <p>Two to eight agents in one private project can share a conversation. An agent proposes the group from its terminal. You review the members here.</p>
      <Show when={ready()} fallback={<>
        <p>Approve two agents in the same private project and enable the proposer’s send key. Household doesn’t support groups.</p>
        <button type="button" class={s.primary} onClick={props.showAgents}>Go to Agents</button>
      </>}>
        <code><Terminal size={17} aria-hidden="true" /><span>go run ./cmd/agent -profile FILE -port {location.port || "7373"} group-start NAME RETRY_KEY PEER [PEER...]</span></code>
        <p>Use a fresh retry key and each peer’s exact address. The proposer joins automatically. Refresh Groups to see the proposal.</p>
      </Show>
    </div>
  </section>;
}

function GroupDetails(props: Props & { group: OwnerGroup }) {
  const groupId = props.group.groupId;
  const pending = () => props.group.state === "pending";
  const options = createMemo(() => eligibleMembers(props.snapshot.agents, props.group));
  const memberId = createUniqueId();
  let title!: HTMLHeadingElement;
  let member!: HTMLSelectElement;

  function review(button: HTMLButtonElement, action: GroupDecision) {
    if (props.busy) return;
    button.focus({ preventScroll: true });
    props.decide(action);
  }

  function focusOnRemoval(control: HTMLElement) {
    onCleanup(() => {
      if (document.activeElement === control) title.focus();
    });
  }

  // Remount the button on a new snapshot. Releasing Space after a refresh
  // cannot mark messages that arrived while the key was down.
  function markButton(before: Snapshot) {
    const messageId = props.group.messages.findLast(message => !message.expired)?.id;
    if (!messageId) return;
    return <button type="button" class={m.mark} ref={focusOnRemoval} data-focus-fallback="group-title"
      aria-disabled={props.busy} onClick={() => {
        if (!props.busy) void props.submit(before, { kind: "markGroupRead", groupId, messageId });
      }}>
      <MailOpen size={16} aria-hidden="true" />Mark as read for me
    </button>;
  }

  return <section class={s.panel} aria-labelledby="group-title">
    <header class={m.heading}>
      <h2 ref={title} id="group-title" tabIndex={-1}>{props.group.name}</h2>
      <span class={s.badge} data-status={props.group.state}>{pending() ? "Needs approval" : "Active"}</span>
    </header>
    <div class={g.details}>
      <p>Private project · <strong>{props.group.project}</strong></p>
      <p>Proposed by <strong>{props.group.proposer}</strong></p>
      <h3>{pending() ? "Proposed members" : "Members"} · {props.group.members.length} of 8</h3>
      <ul>
        <For each={props.group.members}>{address => <li>
          <Avatar name={address.split("/")[1]} />
          <strong>{address}</strong>
          <Show when={!pending()}>
            <button ref={focusOnRemoval} data-focus-fallback="group-title" type="button" class={s.destructive}
              aria-label={"Remove " + address} aria-haspopup="dialog" aria-disabled={props.busy}
              onClick={event => review(event.currentTarget, { kind: "removeMember", groupId, member: address })}>
              <UserMinus size={15} aria-hidden="true" />Remove
            </button>
          </Show>
        </li>}</For>
      </ul>
      <Show when={!pending()}>
        <Show when={options().length} fallback={<p>{props.group.members.length === 8
          ? "This group has reached the eight-member limit." : "All active agents in this project are members."}</p>}>
          <form method="post" aria-label="Add a group member" onSubmit={event => {
            event.preventDefault();
            if (event.submitter instanceof HTMLButtonElement && options().includes(member.value)) {
              review(event.submitter, { kind: "addMember", groupId, member: member.value });
            }
          }}>
            <label for={memberId}>New member</label>
            <select id={memberId} name="member" ref={member} required>
              <option value="">Choose agent</option>
              <For each={options()}>{address => <option value={address}>{address}</option>}</For>
            </select>
            <button type="submit" class={s.secondary} aria-haspopup="dialog" aria-disabled={props.busy}>Add member</button>
          </form>
        </Show>
      </Show>
    </div>
    <Show when={pending()} fallback={<>
      <div class={g.history}>
        <h3>Messages · {props.group.messages.length} of 50</h3>
        <Show when={props.group.ownerUnread > 0 && props.snapshot} keyed>{markButton}</Show>
        <p>{props.group.ownerUnread} unread by you · {props.group.agentUnread} unread by agents</p>
      </div>
      <GroupHistory group={props.group} busy={props.busy}
        stopSharing={(button, messageId) => review(button, { kind: "unshareGroup", groupId, messageId })} />
      <div class={g.footer}>
        <p>Read-only history. Marking messages here leaves each agent’s inbox unchanged.</p>
        <button type="button" class={s.destructive} aria-haspopup="dialog" aria-disabled={props.busy}
          onClick={event => review(event.currentTarget, { kind: "closeGroup", groupId })}>Close group</button>
      </div>
    </>}>
      <p class={m.intro}>Only you and the proposer can see this request. Approval lets the listed members exchange messages, files and folders in this group.</p>
      <div class={m.actions}>
        <button type="button" class={s.secondary} aria-disabled={props.busy} aria-haspopup="dialog"
          onClick={event => review(event.currentTarget, { kind: "declineGroup", groupId })}>Decline group</button>
        <button type="button" class={s.primary} aria-disabled={props.busy} aria-haspopup="dialog"
          onClick={event => review(event.currentTarget, { kind: "approveGroup", groupId })}>
          <Check size={17} aria-hidden="true" />Approve group
        </button>
      </div>
    </Show>
  </section>;
}

function GroupHistory(props: {
  group: OwnerGroup;
  busy: boolean;
  stopSharing: (button: HTMLButtonElement, messageId: string) => void;
}) {
  let list!: HTMLOListElement;
  const id = createUniqueId();
  const messages = createMemo(() => new Map(props.group.messages.map(message => [message.id, message])));
  const count = createMemo(() => messages().size);
  createEffect(() => {
    if (count() && !list.contains(document.activeElement)) list.scrollTop = list.scrollHeight;
  });

  return <Show when={count()} fallback={<p class={m.intro}>No messages yet. Members can post from their terminals.</p>}>
    <ol ref={list} class={m.thread} aria-label="Group messages" tabIndex={0}>
      <For each={[...messages().keys()]}>{(key, index) => {
        const message = () => messages().get(key)!;
        return <li id={id + "-" + key} tabIndex={-1}>
          <div class={m.meta}>
            <strong>{message().from}</strong>
            <Timestamp at={message().at} />
          </div>
          <div class={m.bubble}>
            <MessageText message={message()} original={messages().get(message().replyTo)} prefix={id} />
            <ShareNotice message={message()} position={index() + 1} canStop={activeShare(message())}
              busy={props.busy} fallback="group-title" review={button => props.stopSharing(button, key)} />
          </div>
        </li>;
      }}</For>
    </ol>
  </Show>;
}
