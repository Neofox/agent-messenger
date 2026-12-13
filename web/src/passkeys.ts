import { createSignal } from "solid-js";
import { json, parseSession, type SignedIn } from "./api";

export type Intent = "setup" | "recover" | "login";

const unsupported = "Passkeys aren’t available here. Open the localhost address in a current Chromium browser with passkey support.";
const duration = 5 * 60 * 1000;
const steps = { preparing: "Preparing request…", prompting: "Waiting for your passkey…", verifying: "Verifying passkey…" };

function expired(registration: boolean) {
  return registration ? "This request expired. Discard the new recovery code and start again."
    : "The passkey request expired. Sign in again.";
}
const different = "Use a different authenticator or one that no longer holds the original passkey.";

export function guidance(error: unknown, verifying: boolean, registration: boolean) {
  if (error === 428) return "This browser didn’t return the secure localhost cookie. Reload with cookies enabled or open this address in Chromium.";
  if (error === 429) return "Too many requests. Wait five minutes and try again.";
  if (error === 401 || error === 400) {
    if (verifying) return expired(registration);
    return registration ? "Check the owner name and code, then try again. Setup codes expire after 15 minutes."
      : "Check the owner name and try again. New owners need to set up a passkey first.";
  }
  if (error instanceof DOMException) {
    if (error.name === "InvalidStateError") return "That passkey already exists. " + different;
    if (error.name === "NotAllowedError" || error.name === "AbortError") {
      return registration ? "Passkey prompt canceled or timed out. Discard the new code and try again."
        : "Passkey prompt canceled or timed out. Try again.";
    }
    if (error.name === "NotSupportedError" || error.name === "SecurityError") return unsupported;
  }
  // A lost finish response does not establish whether the server committed.
  if (!verifying) return "Couldn’t start the passkey request. Check the local service and try again.";
  return registration ? "Couldn’t confirm the result. Keep your codes safe and reload to check your session."
    : "Couldn’t confirm sign in. Reload to check your session.";
}

export async function preparePasskeys() {
  if (!globalThis.isSecureContext || !globalThis.PublicKeyCredential ||
      !navigator.credentials?.get || !navigator.credentials.create) throw new DOMException("", "NotSupportedError");
  if (!PublicKeyCredential.parseCreationOptionsFromJSON || !PublicKeyCredential.parseRequestOptionsFromJSON ||
      !PublicKeyCredential.prototype.toJSON) await import("webauthn-polyfills");
}

export function createPasskeys(signedIn: (session: SignedIn) => void) {
  const [recoveryCode, setRecoveryCode] = createSignal("");
  const [step, setStep] = createSignal<keyof typeof steps>();
  const status = () => {
    const current = step();
    return current ? steps[current] : "";
  };
  const [error, setError] = createSignal("");
  const verifying = () => step() === "verifying";
  let controller: AbortController | undefined;
  let pending: { owner: string; flowId: string; publicKey: PublicKeyCredentialCreationOptions } | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let deadline = 0;
  let registration = false;

  function cancel(message = "") {
    controller?.abort();
    controller = undefined;
    clearTimeout(timer);
    pending = undefined;
    setRecoveryCode("");
    setStep(undefined);
    setError(message);
  }

  function expire() {
    if (controller && !verifying() && Date.now() >= deadline) cancel(expired(registration));
  }

  async function prompt(owner: string, flowId: string, signal: AbortSignal, credential: Promise<Credential | null>) {
    setStep("prompting");
    const result = await credential;
    if (signal.aborted) return;
    if (!result) throw new DOMException("", "NotAllowedError");
    expire();
    if (signal.aborted) return;
    clearTimeout(timer);
    setStep("verifying");
    const next = parseSession(await json("/api/auth/finish", (result as PublicKeyCredential).toJSON(), { flowId, signal }));
    if (signal.aborted) return;
    if (next.mode !== "accounts" || !next.owner || next.owner !== owner) throw new Error("Invalid session");
    signedIn(next);
  }

  async function begin(kind: Intent, owner: string, code?: string) {
    if (controller) return;
    controller = new AbortController();
    const { signal } = controller;
    registration = kind !== "login";
    deadline = Date.now() + duration;
    timer = setTimeout(expire, duration);
    setError("");
    setStep("preparing");
    try {
      await preparePasskeys();
      if (signal.aborted) return;
      const body = kind === "login" ? { kind, owner } : { kind, owner, code };
      const started = Date.now();
      const options = await json("/api/auth/begin", body, { signal });
      if (signal.aborted) return;
      const { flowId, publicKey: { timeout } } = options;
      if (typeof flowId !== "string" || !flowId || !Number.isInteger(timeout) || timeout < 1) {
        throw new Error("Invalid passkey options");
      }
      // Setup can expire before the normal five minutes. Count the whole
      // round trip so time spent waiting for the response cannot extend it.
      deadline = Math.min(deadline, started + timeout);
      const remaining = deadline - Date.now();
      if (remaining <= 0) return cancel(expired(registration));
      clearTimeout(timer);
      timer = setTimeout(expire, remaining);
      if (kind === "login") {
        const publicKey = PublicKeyCredential.parseRequestOptionsFromJSON(options.publicKey);
        publicKey.timeout = remaining;
        await prompt(owner, flowId, signal, navigator.credentials.get({ publicKey, signal }));
      } else {
        const publicKey = PublicKeyCredential.parseCreationOptionsFromJSON(options.publicKey);
        if (!options.recoveryCode || typeof options.recoveryCode !== "string") throw new Error("Missing recovery code");
        pending = { owner, flowId, publicKey };
        setStep(undefined);
        setRecoveryCode(options.recoveryCode);
      }
    } catch (error) {
      if (!signal.aborted) cancel(guidance(error, verifying(), registration));
    }
  }

  async function register(saved: boolean) {
    if (!saved || !controller || !pending) return;
    const { signal } = controller;
    const { owner, flowId, publicKey } = pending;
    publicKey.timeout = deadline - Date.now();
    if (publicKey.timeout <= 0) return cancel(expired(true));
    pending = undefined;
    setRecoveryCode("");
    try {
      await prompt(owner, flowId, signal, navigator.credentials.create({ publicKey, signal }));
    } catch (error) {
      if (!signal.aborted) cancel(guidance(error, verifying(), registration));
    }
  }

  return { begin, register, cancel, expire, status, verifying, recoveryCode, error };
}
