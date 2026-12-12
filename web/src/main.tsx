import { batch, createEffect, createMemo, createSignal, For, Match, onCleanup, onMount, Show, Switch } from "solid-js";
import { render } from "solid-js/web";
import { ArrowLeft, Bot, Check, ChevronDown, History, MessageCircle, Plus, RefreshCw } from "lucide-solid";
import { createStatus, createWorkspace, initialOwner } from "./workspace";
import type { Action, Agent, Owner, Snapshot } from "./api";
import { Disclosure, display } from "./Identity";
import { Profile, Roster } from "./Agents";
import { Messages } from "./Messages";
import { Activity } from "./Activity";
import { DecisionDialog, type Decision } from "./Decision";
import logo from "./art/messenger.svg";
import s from "./App.module.css";

type Page = "Agents" | "Messages" | "Activity";

function App() {
  let content!: HTMLElement;
  const app = createWorkspace(initialOwner(location.search));
  const [page, setPage] = createSignal<Page>("Agents");
  const [filter, setFilter] = createSignal("");
  const [query, setQuery] = createSignal("");
  const [selected, setSelected] = createSignal("");
  const [drill, setDrill] = createSignal(false);
  const [dialog, setDialog] = createSignal<{ before: Snapshot; decision: Decision }>();
  const [message, setMessage] = createStatus();
  let navigation = 0;
  const agent = createMemo(() => {
    const agents = app.snapshot()?.agents ?? [];
    return agents.find(agent => agent.id === selected()) ??
      agents.find(agent => agent.name === "muse") ?? agents[0];
  });

  createEffect(() => {
    document.title = `${page()} · ${display(app.owner())} · Agent Messenger`;
  });

  function focus(selector: string) {
    queueMicrotask(() => document.querySelector<HTMLElement>(selector)?.focus());
  }

  // Only the current visit can publish a load error. Wait for any modal to close.
  createEffect(() => {
    if (app.error() && !app.snapshot() && !dialog()) focus('[role="alert"] button');
  });

  function navigate(next: Page, id = "") {
    navigation++;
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
    if (owner === app.owner()) return;
    window.history.replaceState(null, "", "/?owner=" + owner);
    setDialog(undefined);
    setSelected("");
    navigate(page() === "Messages" ? "Messages" : "Agents");
    void app.switchOwner(owner);
  }

  function select(target: Agent) {
    navigation++;
    if (page() !== "Agents") navigate("Agents");
    setSelected(target.id);
    setDrill(true);
    setMessage("");
    if (matchMedia("(max-width: 50em)").matches) window.scrollTo(0, 0);
    focus("#profile-name");
  }

  function back() {
    navigation++;
    setDrill(false);
    const row = document.querySelector<HTMLElement>("aside [aria-current]");
    (row ?? document.querySelector("aside input"))?.focus();
  }

  async function refresh(manual = false) {
    if (app.busy() || document.hidden) return;
    const visit = app.visit();
    const before = app.snapshot();
    const result = await app.refresh();
    if (visit !== app.visit()) return;
    const pending = dialog();
    if (pending && pending.before !== app.snapshot()) {
      setDialog(undefined);
      if (result) {
        setMessage("Account changed. Review the latest details.");
        focus(pending.decision.kind === "invite" || page() === "Messages" ? "h1" : "#profile-name");
      }
    } else if (result && manual) {
      setMessage("Data refreshed.");
      if (!before) focus(drill() ? "#profile-name" : "h1");
    } else if (before !== app.snapshot()) {
      setMessage("");
    }
  }

  onMount(() => {
    const resume = () => void refresh();
    resume();
    document.addEventListener("visibilitychange", resume);
    window.addEventListener("focus", resume);
    onCleanup(() => {
      document.removeEventListener("visibilitychange", resume);
      window.removeEventListener("focus", resume);
    });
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
    const view = navigation;
    const previousFocus = document.activeElement;
    const result = await app.submit(before, action);
    if (!result || result !== app.snapshot()) return;
    // The snapshot must update even if the user has moved on during the request.
    // In that case keep their current view, search and keyboard focus intact.
    const focusMoved = document.activeElement !== document.body && document.activeElement !== previousFocus;
    const saved = !app.error();
    if (view !== navigation || focusMoved) return saved;
    if (app.error()) {
      focus('[role="alert"]');
      return;
    }
    if (page() === "Messages") {
      if (action.kind === "send") {
        setMessage("Message added.");
        focus(document.querySelector("textarea") ? "textarea" : "#conversation-title");
      } else {
        if (action.kind === "disconnect") setMessage("Muses disconnected.");
        if (action.kind === "decline") setMessage("Request declined.");
        if (action.kind === "withdraw") setMessage("Request withdrawn.");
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

  return <>
    <a class={s.skip} href="#content" onClick={event => {
      if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
      event.preventDefault();
      content.focus();
      content.scrollIntoView();
    }}>Skip to content</a>
    <header class={s.top}>
      <div class={s.container}>
        <div class={s.brand}><img src={logo} alt="" width={35} height={35} />Agent Messenger</div>
        <nav aria-label="Workspace">
          <button aria-current={page() === "Agents" ? "page" : undefined} onClick={() => navigate("Agents")}>
            <Bot size={18} />Agents
          </button>
          <button aria-current={page() === "Messages" ? "page" : undefined} onClick={() => navigate("Messages")}>
            <MessageCircle size={17} />Messages
          </button>
          <button aria-current={page() === "Activity" ? "page" : undefined} onClick={() => navigate("Activity")}>
            <History size={17} />Activity
          </button>
        </nav>
        <span class={s.demo}>Local demo</span>
        <Disclosure label={"Switch owner, " + display(app.owner())} trigger={<>
          <span class={s.initial} aria-hidden="true" data-letter={app.owner().charAt(0).toUpperCase()} />
          {display(app.owner())}<ChevronDown size={15} />
        </>}>
          {close => <>
            <strong>Demo owner</strong>
            <div role="group" aria-label="Demo owner">
              <For each={["alex", "sam"] as const}>{owner =>
                <button aria-current={app.owner() === owner ? "true" : undefined} onClick={() => { close(); switchTo(owner); }}>
                  {display(owner)}{app.owner() === owner && <Check size={16} />}
                </button>
              }</For>
            </div>
            <p>These accounts are simulated. Restarting the local demo resets all changes.</p>
          </>}
        </Disclosure>
      </div>
    </header>
    <main ref={content} class={s.container} id="content" tabIndex={-1} data-profile={drill() && !!agent()}>
      <div class={s.toolbar}>
        <h1 tabIndex={-1}>{page()}</h1>
        <button class={s.back} onClick={back}><ArrowLeft size={17} />Back to agents</button>
        <button class={s.iconButton} aria-label="Refresh" title="Refresh" aria-disabled={app.busy()}
          onClick={() => void refresh(true)}><RefreshCw size={17} /></button>
        <Show when={page() === "Agents"}>
          <button class={s.primary} aria-haspopup="dialog" disabled={!app.snapshot() || app.busy()} onClick={() => decide({ kind: "invite" })}>
            <Plus size={18} />Invite agent
          </button>
        </Show>
      </div>
      <div class={s.feedback}>
        <span role="status">{app.error() ? "" : message()}</span>
        <Show when={app.saving()}>
          <label>Saving changes <progress /></label>
        </Show>
      </div>
      <Show when={app.error()}>
        <div role="alert" tabIndex={-1} class={s.alert}>{app.error()}
          <Show when={!app.snapshot()}><button class={s.secondary} onClick={() => void refresh(true)}>Retry</button></Show>
        </div>
      </Show>
      <Show when={app.snapshot()} fallback={app.busy() && <p class={s.empty}>Loading…</p>}>
        {snapshot => <Switch>
          <Match when={page() === "Messages"}>
            <Messages snapshot={snapshot()} busy={app.busy()} saving={app.saving()} submit={submit} decide={decide} />
          </Match>
          <Match when={page() === "Activity"}>
            <Activity snapshot={snapshot()} filter={filter()} setFilter={setFilter} select={select} />
          </Match>
          <Match when={page() === "Agents"}>
            <div class={s.workspace}>
              <Roster agents={snapshot().agents} selected={agent()} query={query()}
                search={value => { navigation++; setQuery(value); }} select={select} />
              <Show when={agent()}>{target =>
                <Profile agent={target()} snapshot={snapshot()} busy={app.busy()} decide={decide}
                  history={() => navigate("Activity", target().id)} />
              }</Show>
            </div>
          </Match>
        </Switch>}
      </Show>
      <Show when={dialog()} keyed>{pending =>
        <DecisionDialog snapshot={pending.before} decision={pending.decision} busy={app.busy()}
          confirm={confirm} cancel={() => setDialog(undefined)} />
      }</Show>
    </main>
  </>;
}

render(App, document.getElementById("app")!);
