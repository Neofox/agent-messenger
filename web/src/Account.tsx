import { createEffect, createSignal, createUniqueId, onCleanup, Show, type JSX } from "solid-js";
import { ArrowRight, Eye, EyeOff, KeyRound } from "lucide-solid";
import { createPasskeys, type Intent } from "./passkeys";
import { namePattern, type SignedIn } from "./api";
import { watchSession } from "./workspace";
import { display } from "./Identity";
import logo from "./art/messenger.svg";
import scene from "./art/signal-valley.png";
import s from "./App.module.css";
import a from "./Account.module.css";

function Frame(props: { title: string; concealed?: boolean; children: JSX.Element }) {
  createEffect(() => { document.title = props.title + " · Relay Park"; });
  return <main class={a.page} classList={{ [s.concealed]: props.concealed }}>
    <div class={a.shell}>
      <div class={a.brand}><img src={logo} alt="" width={36} height={36} />Relay Park</div>
      <div class={s.panel}>
        <img class={s.banner + " " + a.valley} src={scene} alt="" width={384} height={88} />
        <div class={a.content}>
          <h1 tabIndex={-1}>{props.title}</h1>
          {props.children}
        </div>
      </div>
    </div>
  </main>;
}

export function SessionCheck(props: { error: string; retry: () => void }) {
  return <Frame title={props.error ? "Session unavailable" : "Checking session…"}>
    <Show when={props.error}>
      <p role="alert">{props.error}</p>
      <button class={s.primary} type="button" onClick={props.retry}
        ref={button => queueMicrotask(() => button.focus())}>Retry</button>
    </Show>
  </Frame>;
}

const titles = { login: "Owner sign in", setup: "Set up a passkey", recover: "Recover account" };
const hints = {
  login: "Enter the owner name your operator set up for this pool. First visit? Choose “Set up a passkey” below.",
  setup: "Enter your owner name and the setup code from the local terminal. The code expires 15 minutes after startup.",
  recover: "Use your saved recovery code and an authenticator that doesn’t hold any of your current passkeys.",
};

export function Account(props: { login: (session: SignedIn) => void; notice: string; check: () => Promise<void> }) {
  const flow = createPasskeys(props.login);
  const id = createUniqueId();
  const [kind, setKind] = createSignal<Intent>("login");
  const [owner, setOwner] = createSignal("");
  const [show, setShow] = createSignal(false);
  const [notice, setNotice] = createSignal(props.notice);
  const signingIn = () => kind() === "login";
  const recovering = () => kind() === "recover";
  const title = () => flow.recoveryCode() ? "Save your recovery code" : titles[kind()];
  let name!: HTMLInputElement;
  let code!: HTMLInputElement;
  let saved!: HTMLInputElement;

  function change(next: Intent) {
    flow.cancel();
    setShow(false);
    setNotice("");
    setKind(next);
    queueMicrotask(() => name.focus());
  }

  function begin() {
    const handle = name.value.trim().toLowerCase();
    setOwner(handle);
    setNotice("");
    setShow(false);
    void flow.begin(kind(), handle, signingIn() ? undefined : code.value.trim());
    if (!signingIn()) code.value = "";
  }

  const concealed = watchSession(async () => {
    flow.expire();
    // Browser prompts can briefly take focus. Never race a finish response.
    if (!flow.status()) await props.check();
  });
  onCleanup(() => flow.cancel());

  createEffect(() => {
    const heading = !!flow.recoveryCode() || !!flow.status();
    const failure = !!flow.error();
    queueMicrotask(() => {
      if (heading) document.querySelector("h1")?.focus();
      else if (failure) document.getElementById(id + "-error")?.focus();
      else name.focus({ preventScroll: true });
    });
  });

  return <Frame title={title()} concealed={concealed()}>
    <Show when={notice()}><p role="status" class={a.notice}>{notice()}</p></Show>
    <Show when={flow.error()}><p id={id + "-error"} role="alert" tabIndex={-1} class={a.failure}>{flow.error()}</p></Show>
    <Show when={!flow.status()} fallback={
      <p role="status">{flow.status()}</p>
    }>
      <Show when={flow.recoveryCode()} fallback={<>
        <p id={id + "-hint"}>{hints[kind()]}</p>
        <form method="post" action="/api/auth/begin" onSubmit={event => { event.preventDefault(); begin(); }}>
          <div class={a.field}>
            <label for={id}>Owner name</label>
            <input id={id} ref={name} name="owner" required autocomplete="username" value={owner()}
              maxlength={32} pattern={namePattern} title="Start with a lowercase letter. Use up to 32 lowercase letters, digits, underscores or hyphens."
              autocapitalize="none" autocorrect="off" spellcheck={false} aria-describedby={id + "-hint"} />
          </div>
          <Show when={!signingIn()}>
            <div class={a.field}>
              <label for={id + "-code"}>{recovering() ? "Recovery code" : "Setup code"}</label>
              <div class={a.secret}>
                <input id={id + "-code"} ref={code} name="code" type={show() ? "text" : "password"}
                  required autocomplete="one-time-code" autocorrect="off" autocapitalize="none"
                  spellcheck={false} aria-describedby={id + "-hint"} />
                <button type="button" aria-label={show() ? "Hide code" : "Show code"} onClick={() => setShow(!show())}>
                  <Show when={show()} fallback={<Eye size={18} />}><EyeOff size={18} /></Show>
                </button>
              </div>
            </div>
          </Show>
          <button class={s.primary} type="submit">
            <Show when={signingIn()} fallback={<>Continue <ArrowRight size={17} /></>}>
              <KeyRound size={18} />Sign in with passkey
            </Show>
          </button>
        </form>
      </>}>
        <p id={id + "-save"}>Save this code offline for <strong>{display(owner())}</strong>. It appears only once and activates after passkey creation succeeds. If you lose every passkey and this code, you’ll lose access.</p>
        <form method="post" action="/api/auth/finish" onSubmit={event => {
          event.preventDefault();
          void flow.register(saved.checked);
        }}>
          <div class={a.field}>
            <label for={id + "-new"}>New recovery code</label>
            <textarea id={id + "-new"} readOnly rows={3} value={flow.recoveryCode()} spellcheck={false}
              autocomplete="off" aria-describedby={id + "-save"} onFocus={event => event.currentTarget.select()} />
          </div>
          <Show when={recovering()}>
            <p>Recovery signs out all sessions and replaces all previous passkeys and the old recovery code. Copies may remain on devices. Cancel to keep your current access.</p>
          </Show>
          <div class={a.confirm}>
            <input id={id + "-saved"} ref={saved} type="checkbox" name="saved" required autocomplete="off" />
            <label for={id + "-saved"}>I saved my recovery code</label>
          </div>
          <button type="submit" class={s.primary}>
            <KeyRound size={18} />{recovering() ? "Replace passkey" : "Create passkey"}
          </button>
        </form>
      </Show>
    </Show>
    <Show when={!flow.verifying()}>
      <div class={a.options}>
        <Show when={signingIn() && !flow.status()} fallback={
          <button type="button" onClick={() => change("login")}>Cancel</button>
        }>
          <button type="button" onClick={() => change("setup")}>{titles.setup}</button>
          <button type="button" onClick={() => change("recover")}>{titles.recover}</button>
        </Show>
      </div>
    </Show>
  </Frame>;
}
