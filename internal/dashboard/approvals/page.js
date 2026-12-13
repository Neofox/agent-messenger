const byId = id => document.getElementById(id);
const dialog = document.querySelector("dialog");
const confirm = byId("confirm");
const refresh = byId("refresh");
const queue = byId("queue");
const status = byId("status");
const error = byId("error");
const labels = {
  pending: "Pending", approved: "Approved once", refused: "Refused",
  withdrawn: "Withdrawn", used: "Used", closed: "Closed",
};
const decisions = {
  approve: ["Approve once", "Approve", "Confirm approval", "The executor can record this simulation once. Approval alone creates no receipt."],
  refuse: ["Refuse", "Refuse", "Confirm refusal", "This closes the simulated reservation. A new request would need another review."],
  withdraw: ["Withdraw", "Withdraw approval for", "Confirm withdrawal", "This closes the simulated reservation and revokes permission to record it."],
};

let session;
let pending;
let generation = 0;
let writing = false;

function clearQueue() {
  pending = null;
  dialog.close();
  byId("details").replaceChildren();
  byId("question").textContent = "";
  byId("owner").textContent = "";
  queue.replaceChildren();
  status.textContent = "";
}

function review(item, version, decision, card) {
  const [, verb, label, effect] = decisions[decision];
  byId("question").textContent = verb + " " + card.querySelector("h2").textContent + "?";
  byId("effect").textContent = effect;
  byId("details").replaceChildren(card.querySelector("dl").cloneNode(true));
  confirm.className = decision;
  confirm.textContent = label;
  pending = { version, threadId: item.threadId, taskId: item.taskId, decision };
  dialog.showModal();
}

// Escape and Cancel never submit a decision. Consume the choice synchronously
// so a second click cannot replay it or apply it to a different request.
dialog.addEventListener("submit", event => {
  event.preventDefault();
  const choice = pending;
  pending = null;
  dialog.close();
  if (event.submitter === confirm && choice) load(choice);
});

function cardFor(item, version) {
  const card = byId("request").content.firstElementChild.cloneNode(true);
  const heading = card.querySelector("h2");
  heading.id = "task-" + item.taskId;
  heading.textContent = (item.venue === "juniper" ? "Juniper" : "Willow") + " for two";
  const badge = card.querySelector(".badge");
  badge.textContent = labels[item.status];
  badge.classList.add(item.status);
  for (const key of ["project", "from", "executor"]) {
    card.querySelector("." + key).textContent = item[key];
  }
  for (const key of ["slot", "deadline"]) {
    const time = card.querySelector("." + key);
    time.dateTime = item[key];
    time.textContent = item[key].replace("T", " · ").replace("Z", " UTC");
  }
  card.querySelector("code").textContent = item.taskId;
  const choices = item.status === "pending" ? ["refuse", "approve"] : item.status === "approved" ? ["withdraw"] : [];
  for (const decision of choices) {
    const button = document.createElement("button");
    button.className = decision;
    button.textContent = decisions[decision][0];
    button.setAttribute("aria-describedby", heading.id);
    button.addEventListener("click", () => review(item, version, decision, card));
    card.querySelector("footer").append(button);
  }
  return card;
}

function show(view, choice) {
  if (view.owner !== session.owner || !Number.isSafeInteger(view.version) || view.version < 1 ||
      !Array.isArray(view.approvals) || !view.approvals.every(item =>
        Object.hasOwn(labels, item.status) && ["juniper", "willow"].includes(item.venue) &&
        ["threadId", "taskId", "from", "executor", "project", "slot", "deadline"].every(k =>
          typeof item[k] === "string" && item[k].length > 0))) throw new Error();
  const rank = item => item.status === "pending" ? 0 : item.status === "approved" ? 1 : 2;
  const items = view.approvals.toSorted((a, b) => rank(a) - rank(b));
  if (choice) {
    const expected = { approve: "approved", refuse: "refused", withdraw: "withdrawn" };
    if (view.version <= choice.version || !items.some(item => item.taskId === choice.taskId &&
        item.threadId === choice.threadId && item.status === expected[choice.decision])) throw new Error();
  }
  queue.replaceChildren(...items.map(item => cardFor(item, view.version)));
  byId("owner").textContent = "@" + view.owner;
  const count = items.filter(item => item.status === "pending").length;
  status.textContent = items.length ? count + " pending · " + items.length + " total"
    : "No requests yet. Reservations appear here after the executor accepts them.";
  if (choice) {
    status.textContent = "Decision saved. " + status.textContent;
    status.focus();
  }
}

async function request(path, headers = {}, body) {
  const response = await fetch(path, {
    mode: "same-origin", cache: "no-store", redirect: "error", signal: AbortSignal.timeout(15000),
    headers, ...(body && { method: "POST", body: JSON.stringify(body) }),
  });
  if (!response.ok) throw response.status;
  return response.json();
}

async function load(choice) {
  const current = ++generation;
  clearQueue();
  error.textContent = "";
  writing = Boolean(choice);
  refresh.disabled = true;
  status.textContent = choice ? "Saving decision…" : "Checking approvals…";
  try {
    if (!session) {
      const account = await request("/api/session");
      if (current !== generation) return;
      if (account.mode !== "accounts" || !["alex", "sam"].includes(account.owner) || !account.sessionId) {
        status.textContent = "Sign in with your passkey on the dashboard, then return here and refresh.";
        return;
      }
      session = account;
    }
    const headers = { "X-Owner-Session": session.sessionId };
    if (choice) headers["Content-Type"] = "application/json";
    const view = await request("/api/owners/" + session.owner + "/approvals", headers, choice);
    if (current === generation) show(view, choice);
  } catch (code) {
    if (current !== generation) return;
    clearQueue();
    if (code === 401) {
      error.textContent = "Your session changed. Check the account on the dashboard, then reload this page.";
    } else if (code === 409 || code === 403) {
      error.textContent = "This view is out of date. Refresh and review the request again.";
    } else {
      error.textContent = choice ? "Couldn’t confirm the decision. Refresh to check the outcome before taking another action."
        : "Couldn’t load approvals. Refresh to check again.";
    }
    if (choice) error.focus();
  } finally {
    if (current === generation) {
      writing = false;
      refresh.disabled = false;
    }
  }
}

// A returning tab must prove the same session again. Never retry a write.
function conceal() {
  generation++;
  clearQueue();
  if (writing) error.textContent = "The decision may have been saved. Refresh to check the outcome.";
  writing = false;
  refresh.disabled = false;
}
function resume() {
  if (!document.hidden && !refresh.disabled && !error.textContent) load();
}
refresh.addEventListener("click", () => load());
window.addEventListener("pagehide", conceal);
window.addEventListener("pageshow", event => { if (event.persisted) resume(); });
window.addEventListener("focus", resume);
document.addEventListener("visibilitychange", () => document.hidden ? conceal() : resume());
load();
