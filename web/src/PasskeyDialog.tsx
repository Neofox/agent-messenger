import { createSignal, createUniqueId, For, onCleanup, onMount, Show } from "solid-js";
import { KeyRound, Plus } from "lucide-solid";
import { json } from "./api";
import { guidance, preparePasskeys } from "./passkeys";
import s from "./App.module.css";
import a from "./Account.module.css";

type Passkey = { id: string; created: string; used: string };
type View = { keys: Passkey[]; limit: number };
type Creation = { flowId: string; publicKey: PublicKeyCredentialCreationOptions; deadline: number };

const stamp = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "medium" });

export function PasskeyDialog(props: {
  sessionId: string;
  owner: string;
  check: () => Promise<void>;
  close: () => void;
}) {
  const id = createUniqueId();
  const [view, setView] = createSignal<View>();
  const [busy, setBusy] = createSignal(false);
  const [status, setStatus] = createSignal("");
  const [error, setError] = createSignal("");
  const [removing, setRemoving] = createSignal<Passkey>();
  const [creating, setCreating] = createSignal<Creation>();
  const controller = new AbortController();
  const { signal } = controller;
  const binding = { signal, sessionId: props.sessionId };
  let expiry: ReturnType<typeof setTimeout> | undefined;
  let dialog!: HTMLDialogElement;
  const focus = (selector: string) => queueMicrotask(() => dialog.querySelector<HTMLElement>(selector)?.focus());

  function reset() {
    clearTimeout(expiry);
    setCreating(undefined);
    setRemoving(undefined);
    setError("");
    setStatus("");
  }

  async function finish(flowId: string, result: Credential | null) {
    signal.throwIfAborted();
    if (!result) throw new DOMException("", "NotAllowedError");
    setStatus("Checking your passkey…");
    return json("/api/auth/finish", (result as PublicKeyCredential).toJSON(), { ...binding, flowId });
  }

  async function run(action: "list" | "add" | "remove" | "create") {
    if (busy() || signal.aborted) return;
    const target = removing()?.id;
    const creation = creating();
    reset();
    setBusy(true);
    try {
      let next: View;
      if (action === "list") {
        setStatus("Loading passkeys…");
        next = await json("/api/auth/passkeys", { kind: "list" }, binding);
      } else if (action === "create" && creation) {
        const { flowId, publicKey, deadline } = creation;
        publicKey.timeout = deadline - Date.now();
        if (publicKey.timeout < 1) throw 401;
        setStatus("Waiting for your new passkey…");
        next = await finish(flowId, await navigator.credentials.create({ publicKey, signal }));
      } else {
        setStatus("Verify with an existing passkey…");
        await preparePasskeys();
        const options = await json("/api/auth/passkeys", { kind: action, target }, binding);
        signal.throwIfAborted();
        await props.check();
        signal.throwIfAborted();
        const publicKey = PublicKeyCredential.parseRequestOptionsFromJSON(options.publicKey);
        if (!publicKey.allowCredentials?.length) throw 401;
        const proof = await navigator.credentials.get({ publicKey, signal });
        const started = Date.now();
        const result = await finish(options.flowId, proof);
        signal.throwIfAborted();
        if (action === "add") {
          await props.check();
          signal.throwIfAborted();
          const publicKey = PublicKeyCredential.parseCreationOptionsFromJSON(result.publicKey);
          const deadline = started + (publicKey.timeout ?? 0);
          if (!publicKey.excludeCredentials?.length || deadline <= Date.now()) throw 401;
          setCreating({ flowId: result.flowId, publicKey, deadline });
          setStatus("");
          expiry = setTimeout(() => {
            reset();
            setError("Verification expired. Choose Add passkey to start again.");
            focus('[role="alert"]');
          }, deadline - Date.now());
          focus("footer button:last-child");
          return;
        }
        next = result;
      }
      signal.throwIfAborted();
      if (!Array.isArray(next.keys) || !next.keys.length || !Number.isInteger(next.limit) ||
          next.keys.length > next.limit || next.keys.some(key => typeof key.id !== "string" || !key.id ||
            !Number.isFinite(Date.parse(key.created)) || !Number.isFinite(Date.parse(key.used)))) throw 500;
      await props.check();
      signal.throwIfAborted();
      setView(next);
      setStatus(action === "list" ? "" : action === "create"
        ? "Passkey added. Keep your existing recovery code." : "Passkey removed. Other sessions are signed out.");
      if (action !== "list") focus('[role="status"]');
    } catch (failure) {
      if (signal.aborted) return;
      setStatus("");
      if (failure === 401 || failure === 409) await props.check();
      if (signal.aborted) return;
      if ((failure instanceof DOMException && failure.name !== "TimeoutError") || failure === 429) setError(guidance(failure, false, false));
      else {
        setView(undefined);
        setError("Couldn’t confirm the current passkeys. Reload the list before trying again.");
      }
      focus('[role="alert"]');
    } finally {
      if (!signal.aborted) setBusy(false);
    }
  }

  onMount(() => {
    dialog.showModal();
    void run("list");
    onCleanup(() => {
      clearTimeout(expiry);
      controller.abort();
      dialog.close();
    });
  });

  return <dialog ref={dialog} class={s.modal + " " + a.passkeys} aria-labelledby={id} onClose={props.close}>
    <header><h1 id={id} tabIndex={-1} autofocus>Passkeys</h1></header>
    <strong class={s.address}>@{props.owner}</strong>
    <Show when={error()}><p role="alert" tabIndex={-1} class={a.failure}>{error()}</p></Show>
    <Show when={status()}><p role="status" tabIndex={-1}>{status()}</p></Show>
    <Show when={!busy()}>
      <Show when={removing()}>
        {key => <p>Remove passkey {key().id.slice(-6)} added on {stamp.format(new Date(key().created))}? Verify with a different
          passkey to confirm. This signs out your other sessions. The copy on your device may remain.</p>}
      </Show>
      <Show when={creating()}>
        <p>Verified. Choose another authenticator for your new passkey. Your existing passkeys and recovery code will keep working.</p>
      </Show>
      <Show when={!removing() && !creating() && view()}>
        {list => <>
          <p>Keep a backup on another authenticator. Adding a passkey requires an existing one.</p>
          <ul aria-label="Registered passkeys">
            <For each={list().keys}>{key => <li>
              <div>
                <strong>Passkey · {key.id.slice(-6)}</strong>
                <span>Added {stamp.format(new Date(key.created))}</span>
                <span>Last used {stamp.format(new Date(key.used))}</span>
              </div>
              <Show when={list().keys.length > 1}>
                <button class={s.link} type="button" aria-label={"Remove passkey " + key.id.slice(-6)} onClick={() => {
                  reset();
                  setRemoving(key);
                  focus("footer button");
                }}>Remove</button>
              </Show>
            </li>}</For>
          </ul>
          <Show when={list().keys.length >= list().limit}><p>Remove a passkey before adding another.</p></Show>
        </>}
      </Show>
    </Show>
    <footer>
      <Show when={!busy() && (creating() || removing())} fallback={
        <button type="button" class={s.secondary} onClick={() => dialog.close()}>Close</button>
      }>
        <button type="button" class={s.secondary} onClick={() => { reset(); focus("h1"); }}>Cancel</button>
      </Show>
      <Show when={!busy() && creating()}>
        <button type="button" class={s.primary} onClick={() => void run("create")}><KeyRound size={17} aria-hidden="true" />Create passkey</button>
      </Show>
      <Show when={!busy() && removing()}>
        <button type="button" class={s.danger} onClick={() => void run("remove")}>Remove passkey</button>
      </Show>
      <Show when={!busy() && !creating() && !removing()}>
        <Show when={view()} fallback={<button type="button" class={s.primary} onClick={() => void run("list")}>Reload list</button>}>
          {list => <Show when={list().keys.length < list().limit}>
            <button type="button" class={s.primary} onClick={() => void run("add")}><Plus size={17} aria-hidden="true" />Add passkey</button>
          </Show>}
        </Show>
      </Show>
    </footer>
  </dialog>;
}
