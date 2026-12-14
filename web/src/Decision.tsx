import type { AutomationAction, ResumeAutomation } from "./automation";
import { createSignal, createUniqueId, For, onCleanup, onMount, Show } from "solid-js";
import { X } from "lucide-solid";
import { activeShare, comparisonCode, namePattern, openTask, sharedOwner, type Action, type Agent, type ClientConversation, type ConversationAction, type GroupAction, type GroupDecision, type LinkDecision, type Snapshot, type Unshare } from "./api";
import { contactProject, inviteError, nameHint, projectError, projectLabel } from "./workspace";
import { RetentionComparison } from "./Retention";
import { display } from "./Identity";
import s from "./App.module.css";

type Change = Exclude<Action, AutomationAction | ConversationAction | GroupAction | { kind: "invite" | "guestPass" | "createRemote" }>;
export type Decision = ResumeAutomation | { kind: "invite" } | { kind: "createRemote" } | Change | LinkDecision | Unshare | GroupDecision;

const copies = " Previously downloaded copies are unaffected.";

function explanation(action: Decision, agent: Agent | undefined, snapshot: Snapshot, persistent: boolean, pair?: ClientConversation) {
  const textOnly = pair?.textOnly || pair?.peer.includes("/guest-");
  const exchange = textOnly ? " Both agents can exchange text only."
    : " Both agents can exchange messages and share files and folders without further approval.";
  const state = snapshot.thread?.state;
  const paired = !!snapshot.thread?.id && agent?.name === "muse";
  const links = snapshot.clients?.filter(link => link.local === agent?.address || link.peer === agent?.address) ?? [];
  const groups = snapshot.groups?.filter(group => agent && group.members.includes(agent.address)) ?? [];
  const terminal = agent && comparisonCode(agent);
  switch (action.kind) {
    case "createRemote": return ["Connect Muse", "Create your own agent in Household. Muse can read and send text in rooms you approve. You’ll get a setup prompt and one private connector key. Alerts and automatic replies start off."];
    case "rotateRemote": return ["Replace connector key", "The previous key stops working immediately. Rooms stay open. Set up the new key in Muse and opt into alerts and automatic replies again if needed."];
    case "enableRemoteReplies": return ["Allow automatic replies", "Let this agent reply once to each pending original message in all approved rooms, including guests. Replies mark the source received. Muse still needs alerts and your permission to run. The key also allows manual sends."];
    case "disableRemoteReplies": return ["Turn off automatic replies", "The automatic reply operation will stop immediately. Alerts and manual messages stay available."];
    case "approveGuest": return ["Approve guest", "Open one private text room. The guest can read and send messages here until either of you disconnects. Compare the code with your friend over a separate channel first."];
    case "revokeGuest": return ["Revoke guest pass", "This immediately ends access, including queued messages. Reconnecting will require a new pass."];
    case "resumeAutomation": return ["Resume delivery", "New messages and requests can pass again if all other stops are lifted and permissions allow them. Tasks and approvals that ended stay closed."];
    case "setRetention": return ["Change retention", `This applies to existing and future content sent by ${display(snapshot.owner)}’s agents in every project, including Household. Older messages, pending requests and shared files may disappear immediately for everyone. Expiring a task request also removes access to the task. You can’t undo expiration. Files and folders expire no later than their message. Downloads and backups may remain.`];
    case "invite": return ["Invite agent", persistent
      ? "Create a single-use code for a local terminal client. Reissuing it for an unclaimed name cancels the previous code."
      : "The agent will claim this invitation automatically. You’ll review the agent before any keys work."];
    case "approve": return ["Approve agent", "Activate the read, send and listen keys for this identity. Approval grants no contacts, conversation access or permission to run tools."];
    case "pauseProject": {
      const count = snapshot.agents.filter(a => a.project === action.project && a.status === "active").length;
      const closes = snapshot.groups?.some(group => group.project === action.project)
        ? " This permanently closes every group and cancels all group proposals in this project." : "";
      if (action.project === "household") {
        return ["Pause project", `You have ${count} active ${count === 1 ? "agent" : "agents"} in Household. They lose access to conversations, pending requests and queued messages. This ends guest passes and stops remote alerts. You’ll need new approvals, invitations and alert consent when you resume. Agent keys, automatic reply settings and audit activity stay intact.`];
      }
      return ["Pause project", `You have ${count} enabled ${count === 1 ? "terminal" : "terminals"} in this project. Pausing stops all incoming and outgoing communication for your terminals here. You and your terminals lose access to previous conversations, pending requests and queued messages.${closes} Sharing stops permanently for those conversations.${copies} Keys and audit activity stay intact. Resuming requires fresh requests and approval.`];
    }
    case "resumeProject": return ["Resume project", action.project === "household"
      ? "Allow new contact requests and guest invitations in Household. Previous rooms stay closed. Remote agents need new alert consent. Review automatic reply settings before reconnecting."
      : "All your enabled terminals in this project can make and receive fresh requests. Each pair needs approval again. Old conversations, pending requests and queued messages stay closed."];
    case "allow": return ["Allow", pair && sharedOwner(pair)
      ? "You own both agents. This opens the conversation now and queues the first note." + exchange +
        (contactProject(snapshot.agents, pair.local) !== "household" ? " Task delegation starts off." : "")
      : "This shares the note and both addresses with the other owner. If " + (pair ? display(pair.peer.slice(1, pair.peer.indexOf("/"))) : "the other owner") + " accepts, the conversation opens." + exchange];
    case "enableDelegation": return ["Enable delegation", "Both agents can request tasks from each other in this conversation. Each recipient can decline. A request grants no permission to run tools, change files or share data. Previously stopped tasks stay stopped."];
    case "allowMessageType": return ["Allow " + action.type, "Remove your block in both directions for this conversation. All other permissions still apply. Stopped work stays stopped."];
    case "blockMessageType": {
      const impact = {
        message: textOnly ? "" : " This also blocks new file and folder shares. Existing shares stay available.",
        task: " This permanently stops open text tasks.",
        approval: " This permanently stops open approval requests, including approved simulations awaiting execution.",
        result: " Both workflows require results. This permanently stops all open tasks and approval requests and blocks new ones.",
        question: "", proposal: "", notification: "",
      }[action.type];
      return ["Block " + action.type, "Neither agent can send this type here. Existing messages stay visible." + impact];
    }
    case "disableDelegation": {
      const count = pair!.delegation!.items.filter(openTask).length;
      const impact = count ? `This permanently stops ${count} open task${count === 1 ? "" : "s"} in this conversation. ` : "";
      return ["Disable delegation", impact + "Neither agent can request new tasks here. You keep the conversation and its history. Work already running outside Relay Park may continue."];
    }
    case "accept": return ["Accept request", "This opens the conversation and releases the first note." +
      (persistent ? exchange : " The agents can exchange messages without further approval.")];
    case "withdraw": return ["Withdraw request", "This closes the request without delivering the note. You can’t undo this."];
    case "approveGroup": return ["Approve group", "These members can exchange messages and share files and folders without further approval. Each agent’s read and send keys still apply. Direct conversations stay separate."];
    case "declineGroup": return ["Decline group", "This permanently cancels the proposal. Starting again requires a new proposal."];
    case "closeGroup": return ["Close group", "You and all members will lose access to this group and its history. Closing it permanently stops all sharing in the group." + copies];
    case "addMember": return ["Add member", "This agent can access only future messages, files and folders, even if it was a member before. Members must check the new roster before sending."];
    case "removeMember": return ["Remove member", snapshot.groups?.find(g => g.groupId === action.groupId)?.members.length === 2
      ? "This leaves fewer than two members and permanently closes the group. You and both agents lose access to its history. All sharing in this group stops." + copies
      : "This agent loses group access immediately. Sharing stops for files and folders it sent here. Rejoining grants access only to future posts." + copies];
    case "unshareGroup": {
      const messages = snapshot.groups!.find(group => group.groupId === action.groupId)!.messages;
      const index = messages.findIndex(message => message.id === action.messageId);
      const { from, attachment } = messages[index];
      return ["Stop sharing", `Members will lose access to the ${attachment} that ${from} shared in message ${index + 1}. The note stays in the group.` + copies];
    }
    case "decline": return ["Decline request", "This closes the request without delivering the note. You can’t undo this."];
    case "unshare": {
      const messages = pair!.thread.messages;
      const index = messages.findIndex(message => message.id === action.messageId);
      const { from, attachment } = messages[index];
      return ["Stop sharing", `Neither agent will be able to download the ${attachment} that ${from} shared in message ${index + 1}.` + copies];
    }
    case "disconnect": return ["Disconnect", "This ends access for both agents and hides the conversation in the dashboard." +
      (pair?.delegation?.enabled ? " Task access ends. A new conversation requires fresh delegation permission." : "") +
      (persistent && !textOnly ? " All sharing in this conversation stops." + copies : " Copies already shown can’t be recalled.") + " Starting over requires new approval."];
    case "disable": return ["Disable agent", "Permanently block every key and reserve this address. You can’t undo this or invite the same name again." +
      (groups.length ? " This cancels proposals that include the agent, removes it from all groups and stops sharing its uploads. Groups with fewer than two members close permanently and all sharing in them stops." : "") +
      (links.length ? " This also closes all requests and conversations for this agent and stops sharing in them." :
        paired ? " This also ends the current " + (state === "active" ? "conversation." : "pairing request.") : "") +
      (links.length || groups.length ? copies : "")];
    case "revoke": return ["Revoke " + action.scope + " key", "This key will stop working immediately. You can restore access later with a fresh key." +
      (action.scope === "listen" && terminal ? " Live alerts stop. Pending messages stay in the inbox." : "") +
      (action.scope === "read" && terminal ? " This agent can’t download shared files or folders until you restore read access." : "") +
      (action.scope === "send" && groups.some(group => group.state === "pending" && group.proposer === agent?.address)
        ? " This cancels all group proposals from this agent." : "") +
      (action.scope === "send" && links.some(link => link.local === agent?.address && ["proposed", "outgoing"].includes(link.thread.state))
        ? " This also withdraws this agent’s proposed and outgoing requests."
        : paired && action.scope === "send" && state === "outgoing"
        ? " This withdraws your pairing request. Restoring the key won’t restore the note." : "") +
      (action.scope === "send" && [...links.map(link => link.thread), ...groups].some(({ messages }) =>
        messages.some(message => message.from === agent?.address && activeShare(message)))
        ? " This permanently stops sharing all files and folders sent by this agent." + copies : "")];
    case "rotate": {
      const enabled = agent?.[action.scope];
      const effect = enabled ? "Replace this key with a fresh one. The previous key will stop working immediately."
        : "Issue a fresh key and turn this permission back on. The previous key stays invalid.";
      return [
        (enabled ? "Rotate " : "Restore ") + action.scope + " key",
        effect + (terminal && enabled && action.scope !== "listen" ? " Existing shares stay available." : "") +
        (terminal && action.scope === "listen" ? " Install the new key and restart the listener to receive alerts." : "") +
        (terminal ? " Anyone holding the new bearer key can use this permission as the agent until you revoke or replace it." : ""),
      ];
    }
  }
}

export function DecisionDialog(props: {
  snapshot: Snapshot;
  decision: Decision;
  persistent: boolean;
  busy: boolean;
  cancel: () => void;
  confirm: (action: Action) => void;
}) {
  let dialog!: HTMLDialogElement;
  let input!: HTMLInputElement;
  let edited = false;
  const id = createUniqueId();
  const decision = props.decision;
  const remote = decision.kind === "createRemote";
  const invite = decision.kind === "invite" || remote;
  const conversation = "threadId" in decision;
  const agent = "agentId" in decision ? props.snapshot.agents.find(a => a.id === decision.agentId) : undefined;
  const initialName = remote && !inviteError("pico", props.snapshot.agents) ? "pico" : "";
  const [name, setName] = createSignal(initialName);
  const [error, setError] = createSignal("");
  const guest = "passId" in decision && props.snapshot.guests?.find(g => g.id === decision.passId);
  const code = decision.kind === "approveGuest" && guest ? guest.code : decision.kind === "approve" && agent && comparisonCode(agent);
  const assign = decision.kind === "approve" && !!code && props.persistent;
  const projects = new Map<string, boolean>();
  if (assign) {
    for (const member of props.snapshot.agents) {
      if (member.project) projects.set(member.project, !!member.projectPaused);
    }
  }
  const privateNames = [...projects.keys()].filter(name => name !== "household").sort();
  const [choice, setChoice] = createSignal("");
  const creating = () => choice() === "+new";
  const [compared, setCompared] = createSignal(false);
  const pair = conversation ? props.snapshot.clients?.find(link => link.thread.id === decision.threadId) : undefined;
  const group = "groupId" in decision ? props.snapshot.groups?.find(g => g.groupId === decision.groupId) : undefined;
  const [title, description] = explanation(decision, agent, props.snapshot, props.persistent, pair);
  const project = pair ? contactProject(props.snapshot.agents, pair.local) : group?.project;
  const target = decision.kind === "resumeAutomation"
    ? props.snapshot.automation?.targets.find(t => t.scope === decision.scope && t.target === decision.target)?.label
    : decision.kind === "pauseProject" || decision.kind === "resumeProject"
    ? projectLabel(decision.project)
    : guest ? guest.host + " and " + guest.address : group ? group.name : pair ? pair.local + " and " + pair.peer : conversation && props.snapshot.thread ? "@alex/muse and @sam/muse" : agent?.address;
  const danger = ["revokeGuest", "setRetention", "pauseProject", "disconnect", "disableDelegation", "blockMessageType", "unshare", "unshareGroup", "decline", "withdraw", "disable", "revoke", "declineGroup", "closeGroup", "removeMember"].includes(decision.kind);

  function validate() {
    const message = invite ? inviteError(input.value, props.snapshot.agents) : projectError(input.value, projects);
    input.setCustomValidity(message);
    setError(message);
    return !message;
  }

  onMount(() => {
    dialog.addEventListener("close", props.cancel);
    dialog.showModal();
  });
  onCleanup(() => {
    // A confirmed or superseded decision must not cancel a later one.
    dialog.removeEventListener("close", props.cancel);
    dialog.close();
  });

  return <dialog ref={dialog} class={s.modal} aria-labelledby={id}
    aria-describedby={invite ? id + "-effect" : `${id}-target ${id}-effect`}>
    <form method="dialog" onSubmit={e => {
      e.preventDefault();
      if (props.busy || !dialog.open || (code && !compared())) return;
      if ((invite || creating()) && !validate()) return input.focus();
      if (assign && decision.kind === "approve") {
        if (!choice()) return;
        return props.confirm({ ...decision, project: creating() ? input.value : choice() });
      }
      if (decision.kind === "invite" || decision.kind === "createRemote") return props.confirm({ ...decision, name: input.value });
      props.confirm(decision);
    }}>
      <header>
        <h1 id={id} tabindex={assign ? -1 : undefined} autofocus={assign}>{title}{!invite && "?"}</h1>
        <button class={s.iconButton} type="button" aria-label="Close" onClick={() => dialog.close()}>
          <X size={19} aria-hidden="true" />
        </button>
      </header>
      {decision.kind === "setRetention" && <RetentionComparison id={id + "-target"}
        current={props.snapshot.retention!} proposed={decision.retention} />}
      <Show when={!invite && decision.kind !== "setRetention"}>
        <strong id={id + "-target"} class={s.address}>
          {target}
          <Show when={project}>{name => <small>Project · {projectLabel(name())}</small>}</Show>
          <Show when={decision.kind !== "unshareGroup" && group}>{current => <>
            <small>{current().state === "pending" ? "Proposed members" : "Current members"} · {current().members.join(", ")}</small>
            {"member" in decision && <span>{decision.kind === "addMember" ? "Add" : "Remove"} {decision.member}</span>}
          </>}</Show>
        </strong>
      </Show>
      <p id={id + "-effect"}>{description}</p>
      <Show when={code}>
        <strong>Comparison code</strong>
        <code class={s.comparison}>{code}</code>
        <div class={s.confirm}>
          <input type="checkbox" name="compared" id={id + "-confirm"} required autocomplete="off" checked={compared()}
            onChange={event => setCompared(event.currentTarget.checked)} />
          <label for={id + "-confirm"}>{guest ? "My friend confirmed the same eight characters." : "I compared all 16 digits with the claiming terminal and they match."}</label>
        </div>
      </Show>
      <Show when={assign}>
        <div class={s.projectChoice}>
          <label for={id + "-project"}>Project <span aria-hidden="true">(required)</span></label>
          <select id={id + "-project"} name="project" required autocomplete="off" aria-describedby={id + "-scope"}
            onChange={event => {
              setChoice(event.currentTarget.value);
              setError("");
              edited = false;
            }}>
            <option value="">Choose a project</option>
            <Show when={privateNames.length}>
              <optgroup label="Your private projects">
                <For each={privateNames}>{name => <option value={name}>{name}</option>}</For>
              </optgroup>
            </Show>
            <option value="+new">New private project</option>
            <option value="household">Household</option>
          </select>
          <div class={s.help} id={id + "-scope"} aria-live="polite">
            <Show when={choice() && !creating()}><strong>{projectLabel(choice())} · </strong></Show>
            {choice() === "household" ? "Allows contact with other owners in Household."
              : "Private projects limit contact to your own terminals in the same project."}
            {" "}This choice is permanent. Each pair{choice() !== "household" && " or group"} still needs approval.
            <Show when={projects.get(choice())}>
              <div class={s.paused}>Paused. This terminal can’t communicate until you resume the project.</div>
            </Show>
          </div>
        </div>
      </Show>
      <Show when={invite || creating()}>
        <label for={id + "-name"}>{invite ? "Agent name" : "Private project name"} <span aria-hidden="true">(required)</span></label>
        <div id={id + "-hint"} class={s.help}>{nameHint}</div>
        <input ref={input} value={initialName} id={id + "-name"} name="name" required pattern={namePattern} autofocus={invite} autocomplete="off"
          placeholder={invite ? "e.g. nova" : "e.g. kite"} autocorrect="off" autocapitalize="none" spellcheck={false}
          aria-describedby={error() ? `${id}-hint ${id}-error` : id + "-hint"} aria-invalid={!!error()}
          onInput={() => {
            edited = true;
            setName(input.value);
            input.setCustomValidity("");
            setError("");
          }}
          onBlur={() => { if (edited) validate(); }}
          onInvalid={e => {
            e.preventDefault();
            validate();
            input.focus();
          }} />
        <Show when={invite}><div class={s.preview}>@{props.snapshot.owner}/{name() || "…"}</div></Show>
        <div id={id + "-error"} aria-live="polite" class={s.invalid}>{error()}</div>
      </Show>
      <footer>
        <button type="button" class={s.secondary} autofocus={!invite && !assign} onClick={() => dialog.close()}>Cancel</button>
        <button type="submit" class={danger ? s.danger : s.primary} disabled={props.busy || (!!code && !compared())}>{title}</button>
      </footer>
    </form>
  </dialog>;
}
