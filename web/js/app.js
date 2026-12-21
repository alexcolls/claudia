// The shell around every page: navigation, login and the stream that keeps pages fresh.
// A page is a function returning { el, refresh, destroy }, all optional.

import { api } from "./api.js";
import { act, clear, field, h, report } from "./dom.js";
import { agentPage } from "./agent.js";
import { approvalsPage } from "./approvals.js";
import { costsPage } from "./costs.js";
import { fleetPage } from "./fleet.js";
import { queuePage } from "./queue.js";
import { settingsPage } from "./settings.js";

const app = document.getElementById("app");

let view = null;        // the current page's { refresh, destroy }
let feed = null;        // the state stream
let refreshTimer = null;
let badgeEl = null;

const routes = [
  [/^#\/agents\/(\d+)$/, (m) => agentPage(Number(m[1]))],
  [/^#\/queue(?:\/\d+)?$/, () => queuePage()],
  [/^#\/approvals(?:\/(\d+))?$/, (m) => approvalsPage(m[1] ? Number(m[1]) : 0)],
  [/^#\/costs$/, () => costsPage()],
  [/^#\/settings$/, () => settingsPage()],
  [/^/, () => fleetPage()],
];

const TABS = [["#/", "Agents"], ["#/queue", "Queue"], ["#/approvals", "Approvals"], ["#/costs", "Costs"], ["#/settings", "Settings"]];

function route() {
  if (view && view.destroy) view.destroy();
  view = null;
  const hash = location.hash || "#/";
  const main = h("main");
  badgeEl = h("span", { class: "badge", hidden: true });
  const nav = h("nav", { class: "tabs", "aria-label": "Main" }, TABS.map(([href, label]) => {
    const on = href === "#/" ? hash === "#/" || hash.startsWith("#/agents") : hash.startsWith(href);
    return h("a", { href, "aria-current": on ? "page" : null }, label, label === "Approvals" ? badgeEl : null);
  }));
  const top = h("header", { class: "top" }, h("h1", null, "Claudia"), h("span", { class: "spacer" }),
    h("button", { type: "button", onclick: act(async () => { await api("/logout", { method: "POST" }); showLogin(); }) }, "Log out"));
  clear(app, top, nav, main);
  for (const [re, make] of routes) {
    const m = hash.match(re);
    if (m) { view = make(m, main) || {}; mount(main, view); break; }
  }
  refreshState();
}

function mount(main, v) {
  if (v.el) clear(main, v.el);
  if (v.refresh) v.refresh().catch(report);
}

async function refreshState() {
  let state;
  try { state = await api("/state"); } catch { return; }
  if (badgeEl) {
    badgeEl.textContent = state.pending_approvals;
    badgeEl.hidden = !state.pending_approvals;
  }
}

// One stream tells every page that something changed.
function connectStateFeed() {
  if (feed) return;
  feed = new EventSource("/api/events");
  feed.onmessage = () => {
    clearTimeout(refreshTimer);
    refreshTimer = setTimeout(() => {
      refreshState();
      if (view && view.refresh) view.refresh().catch(() => {});
    }, 250);
  };
}

function showLogin() {
  if (view && view.destroy) view.destroy();
  view = null;
  if (feed) { feed.close(); feed = null; }
  const pw = h("input", { type: "password", name: "password", autocomplete: "current-password", required: true });
  const form = h("form", { class: "card login", onsubmit: (e) => { e.preventDefault(); login(); } },
    h("h1", null, "Claudia"), field("Password", pw), h("button", { class: "primary", type: "submit" }, "Log in"));
  const login = act(async () => {
    await api("/login", { method: "POST", body: { password: pw.value } });
    connectStateFeed();
    route();
  });
  clear(app, form);
  pw.focus();
}

window.addEventListener("hashchange", route);
window.addEventListener("loginrequired", showLogin);
(async () => {
  try {
    await api("/state");
  } catch {
    return; // api() has already shown the login page if that's the reason
  }
  connectStateFeed();
  route();
})();
