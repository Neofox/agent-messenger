import { Safety } from "./Safety";
import { ShieldCheck } from "lucide-solid";
import { batch, createEffect, createMemo, createSignal, For, Match, onCleanup, onMount, Show, Switch } from "solid-js";
import { render } from "solid-js/web";
import { ArrowLeft, Bot, Check, ChevronDown, History, LogOut, MessageCircle, Plus, RefreshCw, Users } from "lucide-solid";
import { PasskeyDialog } from "./PasskeyDialog";
import { Account, SessionCheck } from "./Account";
import { attention, currentHandoff, createSession, createStatus, createWorkspace, groupAttention, guestAttention, initialOwner, watchSession, type SessionBinding } from "./workspace";
import type { Action, Agent, Handoff, Owner, Snapshot } from "./api";
import { Disclosure, display } from "./Identity";
import { Enrollment, Profile, Roster } from "./Agents";
import { RemoteHandoff } from "./RemoteAgent";
import { HandoffDialog } from "./HandoffDialog";
import { MessageSummary, Messages } from "./Messages";
import { Guests, GuestInstructions } from "./Guests";
import { Ticket } from "lucide-solid";
import { Groups } from "./Groups";
import { Activity } from "./Activity";
import { RetentionSettings } from "./Retention";
import { DecisionDialog, type Decision } from "./Decision";
import logo from "./art/messenger.svg";
import s from "./App.module.css";

type Page = "Agents" | "Messages" | "Guests" | "Groups" | "Activity" | "Safety";

function App() {
  const auth = createSession();
  onMount(() => void auth.check());

  return <Show when={auth.session()} keyed fallback={<SessionCheck error={auth.error()} retry={() => auth.check()} />}>
    {session => {
      if (session.mode === "demo") return <Dashboard owner={initialOwner(location.search)} />;
      if (!session.owner) return <Account login={auth.login} notice={auth.notice()} check={auth.check} />;
      return <Dashboard owner={session.owner} account={{ sessionId: session.sessionId, check: auth.check, deny: auth.deny, logout: auth.logout }} />;
    }}
  </Show>;
}

function Dashboard(props: {
  owner: Owner;
  account?: SessionBinding & Pick<ReturnType<typeof createSession>, "check" | "logout">;
}) {
  let content!: HTMLElement;
  const account = props.account;
  const app = createWorkspace(props.owner, account);
  const concealed = watchSession(account && (() => account.check(app.pendingChange)), refresh);
  const [page, setPage] = createSignal<Page>("Agents");
  const [filter, setFilter] = createSignal("");
  const [query, setQuery] = createSignal("");
  const [selected, setSelected] = createSignal("");
  const [drill, setDrill] = createSignal(false);
  const [manageKeys, setManageKeys] = createSignal(false);
  const [dialog, setDialog] = createSignal<{ before: Snapshot; decision: Decision }>();
  const [message, setMessage] = createStatus();
  const [handoff, setHandoff] = createSignal<Handoff>();
  onCleanup(() => setHandoff(undefined));

  function leaveView() {
    app.leaveView();
    setMessage("");
    setDialog(undefined);
    setHandoff(undefined);
  }

  function closeHandoff(expired = false) {
    const value = handoff();
    if (!value) return;
    setHandoff(undefined);
    if (value.kind === "guestPass") {
      if (expired) setMessage("Guest pass expired. Create another pass to try again.");
      focus("#create-pass");
      return;
    }
    if (expired) setMessage("Invitation expired. Invite the same unclaimed name to get a new code.");
    focus(value.kind === "invite" ? "#invite" : "#profile-name");
  }

  const counts = createMemo(() => {
    const snapshot = app.snapshot();
    return snapshot && attention(snapshot);
  });
  const needsYou = () => counts()?.needsYou ?? 0;
  const groupCounts = createMemo(() => {
    const snapshot = app.snapshot();
    return snapshot && groupAttention(snapshot);
  });
  const groupsNeedYou = () => groupCounts()?.needsYou ?? 0;
  const guests = createMemo(() => {
    const snapshot = app.snapshot();
    return snapshot && guestAttention(snapshot);
  });
  const activeGuests = () => guests()?.active ?? 0;
  const agent = createMemo(() => {
    const agents = app.snapshot()?.agents ?? [];
    return agents.find(agent => agent.id === selected()) ??
      (account ? agents.find(agent => agent.status === "pending") : agents.find(agent => agent.name === "muse")) ?? agents[0];
  });

  createEffect(() => {
    document.title = `${page()} · ${display(app.owner())} · Relay Park`;
  });

  // A resume read may supersede a dialog while its replacement is still hidden.
  let deferredFocus = "";
  function focus(selector: string) {
    if (concealed()) {
      deferredFocus = selector;
      return;
    }
    queueMicrotask(() => content.isConnected && content.querySelector<HTMLElement>(selector)?.focus());
  }

  createEffect(() => {
    if (!concealed() && deferredFocus) {
      focus(deferredFocus);
      deferredFocus = "";
    }
  });

  // Only the current visit can publish a load error. Wait for any modal to close.
  createEffect(() => {
    if (app.error() && !app.snapshot() && !dialog()) focus('[role="alert"] button');
  });

  function navigate(next: Page, id = "") {
    leaveView();
    batch(() => {
      setDrill(false);
      setPage(next);
      setFilter(id);
      setQuery("");
      setMessage("");
    });
    window.scrollTo(0, 0);
    focus("h1");
  }

  function switchTo(owner: Owner) {
    if (account || owner === app.owner()) return;
    window.history.replaceState(null, "", "/?owner=" + owner);
    setDialog(undefined);
    setSelected("");
    navigate(page() === "Messages" ? "Messages" : "Agents");
    void app.switchOwner(owner);
  }

  function select(target: Agent) {
    leaveView();
    if (page() !== "Agents") navigate("Agents");
    setSelected(target.id);
    setDrill(true);
    setMessage("");
    if (matchMedia("(max-width: 50em)").matches) window.scrollTo(0, 0);
    focus("#profile-name");
  }

  function back() {
    leaveView();
    setDrill(false);
    const row = document.querySelector<HTMLElement>("aside [aria-current]");
    (row ?? document.querySelector("aside input"))?.focus();
  }

  async function refresh(mode: "manual" | "resume" | "poll" | "initial" = "initial") {
    while (mode === "resume" && account && app.busy()) await app.settled();
    if (app.busy() || document.hidden) return;
    const visit = app.visit();
    const before = app.snapshot();
    const origin = page();
    const control = origin === "Guests" || origin === "Groups" || origin === "Messages" ? document.activeElement : null;
    const result = await app.refresh(mode === "poll");
    if (visit !== app.visit() || (!result && mode === "poll")) return;
    // Expiration or a decision in another tab can remove the focused control.
    // A concealed tab already captured the control's original focus fallback.
    if (result && !concealed() && page() === origin && control && !control.isConnected && document.activeElement === document.body) {
      focus("h1");
    }
    const shown = handoff();
    if (shown && before !== result && !currentHandoff(shown, before, result)) {
      closeHandoff();
      const joined = shown.kind === "guestPass" && result?.guests?.some(pass => pass.id === shown.passId && pass.state === "active");
      setMessage(joined ? "" : "Account changed. Review the latest details.");
      return;
    }
    const pending = dialog();
    if (pending && pending.before !== app.snapshot()) {
      setDialog(undefined);
      if (result) {
        setMessage("Account changed. Review the latest details.");
        focus(pending.decision.kind === "invite" || page() !== "Agents" ? "h1" : "#profile-name");
      }
    } else if (result && mode === "manual") {
      setMessage(guests()?.notice ? "" : "Data refreshed.");
      if (!before) focus(drill() ? "#profile-name" : "h1");
    } else if (before !== app.snapshot()) {
      setMessage("");
    }
  }

  onMount(() => {
    if (account) focus("h1");
    void refresh();
  });

  function decide(decision: Decision) {
    const before = app.snapshot();
    if (before && !app.busy()) {
      setMessage("");
      setDialog({ before, decision });
    }
  }

  async function confirm(action: Action) {
    const pending = dialog();
    if (!pending || app.busy()) return;
    setDialog(undefined);
    await submit(pending.before, action);
  }

  async function submit(before: Snapshot, action: Action) {
    setMessage("");
    const view = app.view();
    const previousFocus = document.activeElement;
    const result = await app.submit(before, action, value => setHandoff(value));
    // The snapshot must update even if the user has moved on during the request.
    // In that case keep their current view, search and keyboard focus intact.
    if (!result || result !== app.snapshot() || view !== app.view()) return;
    const saved = !app.error();
    // The desktop profile can be shown before its roster row has been selected.
    if (saved && page() === "Agents" && "agentId" in action) setSelected(action.agentId);
    if (saved && page() === "Agents" && action.kind === "createRemote") {
      setQuery("");
      setSelected(result.agents.find(a => a.name === action.name)?.id ?? "");
      setDrill(true);
    }
    if (handoff()) return;
    const currentFocus = document.activeElement;
    const restored = ((action.kind === "markRead" || action.kind === "unshare" ||
      action.kind === "enableDelegation" || action.kind === "disableDelegation" ||
      action.kind === "allowMessageType" || action.kind === "blockMessageType") && currentFocus?.id === "conversation-title") ||
      ("groupId" in action && currentFocus?.id === "group-title");
    const focusMoved = !restored && currentFocus !== document.body && currentFocus !== previousFocus;
    if (focusMoved) return saved;
    if (app.error()) {
      focus('[role="alert"]');
      return;
    }
    if (action.kind === "revokeGuest") {
      setMessage("Guest pass revoked.");
      focus("#passes");
    } else if (action.kind === "setRetention") {
      setMessage("Retention updated.");
      focus("#retention-title");
    } else if ("groupId" in action) {
      const closed = !result.groups?.some(group => group.groupId === action.groupId);
      setMessage({
        approveGroup: "Group approved.", declineGroup: "Group declined.", closeGroup: "Group closed.",
        addMember: "Member added.", removeMember: closed ? "Member removed and group closed." : "Member removed.",
        markGroupRead: "Marked as read for you.", unshareGroup: "Sharing stopped.",
      }[action.kind]);
      focus("#group-title");
    } else if (page() === "Messages") {
      if (action.kind === "send") {
        setMessage("Message added.");
        focus(document.querySelector("textarea") ? "textarea" : "#conversation-title");
      } else if (action.kind === "markRead") {
        setMessage("Marked as read for you.");
      } else {
        if (action.kind === "disconnect") setMessage(before.thread?.id === action.threadId ? "Muses disconnected." : "Conversation disconnected.");
        if (action.kind === "allow") {
          const pair = result.clients?.find(link => link.thread.id === action.threadId);
          setMessage(pair?.thread.state === "active" ? "Conversation opened." : "Request shared for review.");
        }
        if (action.kind === "accept") setMessage("Request accepted.");
        if (action.kind === "decline") setMessage("Request declined.");
        if (action.kind === "withdraw") setMessage("Request withdrawn.");
        if (action.kind === "unshare") setMessage("Sharing stopped.");
        if (action.kind === "allowMessageType") setMessage(display(action.type) + " allowed for this contact.");
        if (action.kind === "blockMessageType") setMessage(display(action.type) + " blocked for this contact.");
        if (action.kind === "enableDelegation") setMessage("Task delegation enabled.");
        if (action.kind === "disableDelegation") setMessage("Task delegation disabled.");
        focus("#conversation-title");
      }
    } else if (action.kind === "invite") {
      const added = result.agents.find(a => a.name === action.name);
      setQuery("");
      if (added) select(added);
      setMessage("Agent invited.");
    } else {
      setMessage("Changes saved.");
      focus("#profile-name");
    }
    return true;
  }

  return <div classList={{ [s.concealed]: concealed() }}>
    <a class={s.skip} href="#content" onClick={event => {
      if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
      event.preventDefault();
      content.focus();
      content.scrollIntoView();
    }}>Skip to content</a>
    <header class={s.top}>
      <div class={s.container}>
        <div class={s.brand}><img src={logo} alt="" width={35} height={35} />Relay Park</div>
        <nav aria-label="Workspace" classList={{ [s.persistent]: !!account }}>
          <button aria-current={page() === "Agents" ? "page" : undefined} onClick={() => navigate("Agents")}>
            <Bot size={18} />Agents
          </button>
          <button aria-current={page() === "Messages" ? "page" : undefined}
            aria-description={needsYou() ? "Needs you, " + needsYou() : undefined}
            onClick={() => page() === "Messages" ? focus("h1") : navigate("Messages")}>
            <MessageCircle size={17} />Messages
            <Show when={needsYou()}><span class={s.unread} aria-hidden="true">{needsYou()}</span></Show>
          </button>
          <Show when={account}>
            <button aria-current={page() === "Groups" ? "page" : undefined}
              aria-description={groupsNeedYou() ? "Needs you, " + groupsNeedYou() : undefined}
              onClick={() => page() === "Groups" ? focus("h1") : navigate("Groups")}>
              <Users size={17} aria-hidden="true" />Groups
              <Show when={groupsNeedYou()}><span class={s.unread} aria-hidden="true">{groupsNeedYou()}</span></Show>
            </button>
            <button aria-current={page() === "Guests" ? "page" : undefined}
              aria-description={activeGuests() ? activeGuests() + (activeGuests() === 1 ? " active guest" : " active guests") : undefined}
              onClick={() => navigate("Guests")}>
              <Ticket size={17} aria-hidden="true" />Guests
              <Show when={activeGuests()}><span class={s.unread} aria-hidden="true">{activeGuests()}</span></Show>
            </button>
          </Show>
          <button aria-current={page() === "Activity" ? "page" : undefined} onClick={() => navigate("Activity")}>
            <History size={17} />Activity
          </button>
          <Show when={account}>
            <button aria-current={page() === "Safety" ? "page" : undefined} onClick={() => navigate("Safety")}>
              <ShieldCheck size={17} aria-hidden="true" />Safety
            </button>
          </Show>
        </nav>
        <Show when={account} fallback={<>
          <span class={s.demo}>Local demo</span>
          <Disclosure label={"Switch owner, " + display(app.owner())} trigger={<>
            <span class={s.initial} aria-hidden="true" data-letter={app.owner().charAt(0).toUpperCase()} />
            {display(app.owner())}<ChevronDown size={15} />
          </>}>
            {close => <>
              <strong>Demo owner</strong>
              <div role="group" aria-label="Demo owner">
                <For each={["jerome", "sean"] as const}>{owner =>
                  <button aria-current={app.owner() === owner ? "true" : undefined} onClick={() => { close(); switchTo(owner); }}>
                    {display(owner)}{app.owner() === owner && <Check size={16} />}
                  </button>
                }</For>
              </div>
              <p>These accounts are simulated. Restarting the local demo resets all changes.</p>
            </>}
          </Disclosure>
        </>}>
          {active => <div class={s.account}>
            <span class={s.initial} aria-hidden="true" data-letter={app.owner().charAt(0).toUpperCase()} />
            <strong>{display(app.owner())}</strong>
            <button type="button" aria-haspopup="dialog" onClick={event => {
              event.currentTarget.focus({ preventScroll: true });
              setManageKeys(true);
            }}>Passkeys</button>
            <button type="button" onClick={() => active().logout(app.pendingChange())}><LogOut size={16} />Sign out</button>
          </div>}
        </Show>
      </div>
    </header>
    <Show when={manageKeys() && account}>
      {binding => <PasskeyDialog sessionId={binding().sessionId} owner={app.owner()}
        check={() => binding().check(app.pendingChange)} close={() => setManageKeys(false)} />}
    </Show>
    <main ref={content} class={s.container} id="content" tabIndex={-1} data-profile={drill() && !!agent()}>
      <div class={s.toolbar} data-view={page()}>
        <h1 tabIndex={-1}>{page()}</h1>
        <button class={s.back} onClick={back}><ArrowLeft size={17} />Back to agents</button>
        <Show when={page() === "Messages" && counts()}>
          {summary => <MessageSummary counts={summary()} snapshot={app.snapshot()!} />}
        </Show>
        <Show when={page() === "Groups" && groupCounts()}>
          {summary => <MessageSummary groups counts={summary()} snapshot={app.snapshot()!} />}
        </Show>
        <button class={s.iconButton} aria-label="Refresh" title="Refresh" aria-disabled={app.busy()}
          onClick={() => void refresh("manual")}><RefreshCw size={17} /></button>
        <Show when={page() === "Agents" && (!account || app.snapshot()?.agents.length)}>
          <Show when={app.snapshot()?.guestOrigin}>
            <button class={s.secondary} aria-haspopup="dialog" disabled={app.busy()}
              onClick={() => decide({ kind: "createRemote" })}>Connect Muse</button>
          </Show>
          <button id="invite" class={s.primary} aria-haspopup="dialog" disabled={!app.snapshot() || app.busy()} onClick={() => decide({ kind: "invite" })}>
            <Plus size={18} />Invite agent
          </button>
        </Show>
      </div>
      <div class={s.feedback}>
        <span role="status">{app.error() ? "" : message() || guests()?.notice}</span>
        <Show when={app.saving()}>
          <label>Saving changes <progress /></label>
        </Show>
      </div>
      <Show when={app.error()}>
        <div role="alert" tabIndex={-1} class={s.alert}>{app.error()}
          <Show when={!app.snapshot()}><button class={s.secondary} onClick={() => void refresh("manual")}>Retry</button></Show>
        </div>
      </Show>
      <Show when={app.snapshot()} fallback={app.busy() && <p class={s.empty}>Loading…</p>}>
        {snapshot => <Switch>
          <Match when={page() === "Messages"}>
            <Messages demo={!account} snapshot={snapshot()} busy={app.busy()} saving={app.saving()} submit={submit}
              decide={decide} leaveView={leaveView} showAgents={() => navigate("Agents")} />
          </Match>
          <Match when={account && page() === "Groups"}>
            <Groups snapshot={snapshot()} busy={app.busy()} submit={submit} decide={decide}
              leaveView={leaveView} showAgents={() => navigate("Agents")} />
          </Match>
          <Match when={account && page() === "Guests"}>
            <Guests snapshot={snapshot()} initialHost={filter()} busy={app.busy()} submit={submit} decide={decide} showAgents={() => navigate("Agents")} />
          </Match>
          <Match when={account && page() === "Safety"}>
            <Safety snapshot={snapshot()} busy={app.busy()} submit={submit} decide={decide} />
          </Match>
          <Match when={page() === "Activity"}>
            <Show when={snapshot().retention}>{current =>
              <RetentionSettings current={current()} busy={app.busy()} decide={decide} />
            }</Show>
            <Activity snapshot={snapshot()} filter={filter()} setFilter={setFilter} select={select} />
          </Match>
          <Match when={page() === "Agents" && !snapshot().agents.length}>
            <Enrollment busy={app.busy()} remote={snapshot().guestOrigin ? () => decide({ kind: "createRemote" }) : undefined}
              invite={() => decide({ kind: "invite" })} />
          </Match>
          <Match when={page() === "Agents"}>
            <div class={s.workspace}>
              <Roster agents={snapshot().agents} selected={agent()} query={query()}
                search={value => { leaveView(); setQuery(value); }} select={select} />
              <Show when={agent()}>{target =>
                <Profile agent={target()} snapshot={snapshot()} busy={app.busy()} decide={decide}
                  guests={() => navigate("Guests", target().address)} history={() => navigate("Activity", target().id)} />
              }</Show>
            </div>
          </Match>
        </Switch>}
      </Show>
      <Show when={dialog()} keyed>{pending =>
        <DecisionDialog persistent={!!account} snapshot={pending.before} decision={pending.decision} busy={app.busy()}
          confirm={confirm} cancel={() => setDialog(undefined)} />
      }</Show>
      <Show when={handoff()} keyed>{value =>
        value.kind === "guestPass" ? <GuestInstructions value={value} guestOrigin={app.snapshot()?.guestOrigin}
          pass={app.snapshot()!.guests!.find(pass => pass.id === value.passId)!} close={closeHandoff} /> :
          value.kind === "createRemote" || value.kind === "rotateRemote" ?
            <RemoteHandoff origin={app.snapshot()!.guestOrigin!} value={value} close={closeHandoff}
              invite={() => navigate("Guests", value.address)} /> :
          <HandoffDialog value={value} issuedAt={app.snapshot()?.events.at(-1)?.at ?? ""} close={closeHandoff} />
      }</Show>
    </main>
  </div>;
}

render(App, document.getElementById("app")!);
