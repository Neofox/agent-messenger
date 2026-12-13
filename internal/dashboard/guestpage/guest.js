"use strict";

const form = document.querySelector("form");
const result = document.querySelector("section");
const invite = document.querySelector("#invite");
const key = document.querySelector("#key");
const problem = document.querySelector("[role=alert]");
const statusText = document.querySelector("[role=status]");
const copy = document.querySelector("#copy");
const clear = document.querySelector("#clear");
const submit = form.querySelector("button");
document.querySelector("#origin").textContent = location.origin;

form.addEventListener("submit", async event => {
  event.preventDefault();
  if (submit.disabled) return;
  submit.disabled = true;
  problem.hidden = true;
  const host = document.querySelector("#host").value.trim();
  const token = invite.value;
  form.reset();
  try {
    const response = await fetch("/guest/claim", {
      method: "POST", mode: "same-origin", credentials: "omit", redirect: "error",
      headers: { "Content-Type": "application/json", Authorization: "Bearer " + token },
      body: JSON.stringify({ host, consent: true }),
      signal: AbortSignal.timeout(15000)
    });
    if (!response.ok) throw new Error();
    const pass = await response.json();
    if (pass.state !== "waiting" || pass.host !== host || !/^[a-zA-Z0-9_-]{43}$/.test(pass.secret)) throw new Error();
    form.hidden = true;
    document.querySelector("h1 + p").hidden = true;
    const time = document.querySelector("time");
    time.dateTime = pass.expires;
    time.textContent = new Date(pass.expires).toLocaleTimeString();
    document.querySelector("#code").textContent = pass.code;
    key.value = pass.secret;
    result.hidden = false;
    document.querySelector("#ready").focus();
    setTimeout(erase, Math.min(900000, Math.max(0, Date.parse(pass.expires) - Date.now())));
  } catch {
    problem.textContent = "Couldn’t confirm the claim. Check the host address and invitation. If you lost the key, ask the host to revoke this pass and issue another.";
    problem.hidden = false;
    submit.disabled = false;
    document.querySelector("#host").focus();
  }
});

copy.addEventListener("click", async () => {
  try {
    await navigator.clipboard.writeText(key.value);
    statusText.textContent = "Copied. Clear your clipboard after pasting.";
  } catch {
    key.type = "text";
    key.focus();
    key.select();
    statusText.textContent = "Copy the selected key and clear it after use.";
  }
});

function erase() {
  invite.value = "";
  key.value = "";
  if (result.hidden) return;
  copy.disabled = clear.disabled = true;
  statusText.textContent = "The key has been cleared from this page.";
}
clear.addEventListener("click", erase);
window.addEventListener("pagehide", erase);
