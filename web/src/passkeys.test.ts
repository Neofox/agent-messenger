import { afterEach, expect, it, vi } from "vitest";
import { createPasskeys } from "./passkeys";

const request = { timeout: 300000, challenge: "AQI", rpId: "localhost", allowCredentials: [{ type: "public-key", id: "AwQ" }] };
const creation = {
  timeout: 300000, challenge: "AQI", rp: { id: "localhost", name: "Relay Park" },
  user: { name: "jerome", displayName: "jerome", id: "BQY" }, pubKeyCredParams: [{ type: "public-key", alg: -7 }],
  excludeCredentials: [{ type: "public-key", id: "AwQ" }],
};
const session = { mode: "accounts", owner: "jerome", sessionId: "first" };

class LegacyCredential {
  id = "AwQ";
  rawId = new Uint8Array([3, 4]).buffer;
  type = "public-key";
  authenticatorAttachment = "platform";
  response = {
    authenticatorData: new Uint8Array([0, 1]).buffer,
    clientDataJSON: new Uint8Array([123, 125]).buffer,
    signature: new Uint8Array([251, 255]).buffer,
    userHandle: new Uint8Array([5, 6]).buffer,
  };
}

function browser() {
  const credentials = { get: vi.fn(), create: vi.fn() };
  const requests = vi.fn<typeof fetch>();
  const signedIn = vi.fn();
  vi.stubGlobal("fetch", requests);
  vi.stubGlobal("navigator", { credentials, userAgent: "Test" });
  vi.stubGlobal("isSecureContext", true);
  vi.stubGlobal("PublicKeyCredential", LegacyCredential);
  vi.stubGlobal("window", globalThis);
  return { credentials, requests, signedIn, flow: createPasskeys(signedIn) };
}

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("converts named login options with the bundled fallback and posts credential JSON directly", async () => {
  const { requests, credentials, signedIn, flow } = browser();
  requests.mockResolvedValueOnce(Response.json({ flowId: "attempt", publicKey: request })).mockResolvedValueOnce(Response.json(session));
  credentials.get.mockResolvedValueOnce(new LegacyCredential());
  await flow.begin("login", "jerome");
  expect(requests.mock.calls[0][0]).toBe("/api/auth/begin");
  expect(JSON.parse(String(requests.mock.calls[0][1]?.body))).toEqual({ kind: "login", owner: "jerome" });
  const { publicKey } = credentials.get.mock.calls[0][0];
  expect(new Uint8Array(publicKey.challenge)).toEqual(new Uint8Array([1, 2]));
  expect(new Uint8Array(publicKey.allowCredentials[0].id)).toEqual(new Uint8Array([3, 4]));
  expect(requests.mock.calls[1][0]).toBe("/api/auth/finish");
  expect(new Headers(requests.mock.calls[1][1]?.headers).get("X-Owner-Flow")).toBe("attempt");
  expect(JSON.parse(String(requests.mock.calls[1][1]?.body))).toEqual({
    id: "AwQ", rawId: "AwQ", type: "public-key", authenticatorAttachment: "platform", clientExtensionResults: {},
    response: { authenticatorData: "AAE", clientDataJSON: "e30", signature: "-_8", userHandle: "BQY" },
  });
  expect(signedIn).toHaveBeenCalledWith(session);
});

it("requires acknowledgement before registration and discards the provisional code on cancellation", async () => {
  const { requests, credentials, signedIn, flow } = browser();
  requests.mockResolvedValueOnce(Response.json({ flowId: "attempt", publicKey: creation, recoveryCode: "sample" }));
  credentials.create.mockRejectedValueOnce(new DOMException("", "NotAllowedError"));
  await flow.begin("recover", "jerome", "fixture");
  expect(flow.recoveryCode()).toBe("sample");
  await flow.register(false);
  expect(credentials.create).not.toHaveBeenCalled();
  const registration = flow.register(true);
  expect(flow.recoveryCode()).toBe("");
  await registration;
  const { publicKey } = credentials.create.mock.calls[0][0];
  expect(new Uint8Array(publicKey.user.id)).toEqual(new Uint8Array([5, 6]));
  expect(new Uint8Array(publicKey.excludeCredentials[0].id)).toEqual(new Uint8Array([3, 4]));
  expect(flow.error()).toMatch(/cancel/i);
  expect(signedIn).not.toHaveBeenCalled();
  expect(requests).toHaveBeenCalledTimes(1);
});

it("never verifies a late credential after cancelling registration", async () => {
  const { requests, credentials, flow } = browser();
  const delayed = Promise.withResolvers<Credential>();
  requests.mockResolvedValueOnce(Response.json({ flowId: "attempt", publicKey: creation, recoveryCode: "sample" }));
  credentials.create.mockReturnValueOnce(delayed.promise);
  await flow.begin("setup", "jerome", "fixture");
  const registration = flow.register(true);
  flow.cancel();
  delayed.resolve({ id: "AwQ", type: "public-key", toJSON: () => ({ id: "AwQ" }) } as Credential);
  await registration;
  expect(requests).toHaveBeenCalledTimes(1);
  expect(flow.recoveryCode()).toBe("");
});

it.each([5000, 300000])("expires the recovery display at the server deadline of %i ms", async timeout => {
  vi.useFakeTimers();
  const { requests, credentials, flow } = browser();
  requests.mockResolvedValueOnce(Response.json({ flowId: "attempt", publicKey: { ...creation, timeout }, recoveryCode: "sample" }));
  await flow.begin("setup", "jerome", "fixture");
  vi.advanceTimersByTime(timeout - 1);
  expect(flow.recoveryCode()).toBe("sample");
  vi.advanceTimersByTime(1);
  expect(flow.recoveryCode()).toBe("");
  expect(flow.error()).toMatch(/expired/i);
  await flow.register(true);
  expect(credentials.create).not.toHaveBeenCalled();
});

it("explains blocked secure cookies before prompting", async () => {
  const { requests, credentials, flow } = browser();
  requests.mockResolvedValueOnce(new Response(null, { status: 428 }));
  await flow.begin("login", "jerome");
  expect(flow.error()).toMatch(/cookies.*Chromium/i);
  expect(credentials.get).not.toHaveBeenCalled();
});

it("discards a late begin response after suspension past the wall-clock deadline", async () => {
  vi.useFakeTimers();
  const { requests, flow } = browser();
  requests.mockImplementationOnce(async () => {
    vi.setSystemTime(Date.now() + 301000);
    return Response.json({ flowId: "attempt", publicKey: creation, recoveryCode: "sample" });
  });
  await flow.begin("recover", "jerome", "fixture");
  expect(flow.recoveryCode()).toBe("");
  expect(flow.error()).toMatch(/expired/i);
});

it("a rejected sign-in gives retry guidance without mentioning recovery codes", async () => {
  const { requests, credentials, flow } = browser();
  requests.mockResolvedValueOnce(Response.json({ flowId: "attempt", publicKey: request }));
  credentials.get.mockRejectedValueOnce(new DOMException("", "NotAllowedError"));
  await flow.begin("login", "jerome");
  expect(flow.error()).toMatch(/try again/i);
  expect(flow.error()).not.toMatch(/code/i);
});

it("does not open a passkey prompt after the setup code deadline, even when timers are suspended", async () => {
  vi.useFakeTimers();
  const { requests, credentials, flow } = browser();
  requests.mockResolvedValueOnce(Response.json({
    flowId: "attempt", publicKey: { ...creation, timeout: 5000 }, recoveryCode: "sample",
  }));
  await flow.begin("setup", "jerome", "fixture");
  expect(flow.recoveryCode()).toBe("sample");
  vi.setSystemTime(Date.now() + 5000);
  await flow.register(true);
  expect(credentials.create).not.toHaveBeenCalled();
  expect(flow.recoveryCode()).toBe("");
  expect(flow.error()).toMatch(/expired/i);
});

it("counts time spent fetching and saving against the prompt and aborts at setup expiry", async () => {
  vi.useFakeTimers();
  const { requests, credentials, flow } = browser();
  requests.mockImplementationOnce(async () => {
    vi.advanceTimersByTime(300);
    return Response.json({ flowId: "attempt", publicKey: { ...creation, timeout: 5000 }, recoveryCode: "sample" });
  });
  const delayed = Promise.withResolvers<Credential>();
  credentials.create.mockReturnValueOnce(delayed.promise);
  await flow.begin("setup", "jerome", "fixture");
  vi.advanceTimersByTime(1200);
  const result = flow.register(true);
  const { signal, publicKey } = credentials.create.mock.calls[0][0];
  expect(publicKey.timeout).toBe(3500);
  vi.advanceTimersByTime(3500);
  expect(signal.aborted).toBe(true);
  delayed.resolve({ id: "AwQ", type: "public-key", toJSON: () => ({ id: "AwQ" }) } as Credential);
  await result;
  expect(requests).toHaveBeenCalledTimes(1);
  expect(flow.error()).toMatch(/expired/i);
});
