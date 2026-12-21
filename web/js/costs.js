import { api } from "./api.js";
import { dailyChart } from "./chart.js";
import { clear, h } from "./dom.js";
import { count, duration, usd, words } from "./format.js";

const STATE_NOTES = {
  estimated: "estimated from the stream (no usable result)",
  unpriced: "unpriced (no entry in the price table)",
  subscription: "on a subscription (tokens only)",
  priced: "priced from the table",
  reported: "reported by the CLI",
};

export function costsPage() {
  const root = h("div", { style: "display:contents" });
  let sys = null;
  const refresh = async () => {
    const [m, system] = await Promise.all([api("/metrics"), sys ? Promise.resolve(sys) : api("/system").catch(() => null)]);
    sys = system;
    setTimeout(() => { sys = null; }, 15000);
    clear(root,
      h("div", { class: "card" }, h("span", { class: "small muted" }, "Estimated spend today"), h("div", { class: "hero" }, usd(m.spent_today)),
        h("p", { class: "hint" }, "Every figure here is an estimate and can differ from your bill. Your providers' spend limits are the real backstop.")),
      h("div", { class: "stats" },
        statTile("Estimated spend this month", usd(m.spent_month)),
        statTile("Task success", taskRate(m.tasks))),
      meterCard("Daily budget", m.spent_today, m.budget_daily_usd),
      meterCard("Monthly budget", m.spent_month, m.budget_monthly_usd),
      h("div", { class: "card" }, h("h3", null, "Estimated spend per day, last 30 days"), dailyChart(m.by_day)),
      barCard("Spend by model", m.by_model),
      barCard("Spend by agent", m.by_agent),
      barCard("Spend by provider", m.by_provider),
      perfCard(m.by_agent),
      statesCard(m.usd_states),
      recentCard(m.recent),
      systemCard(sys));
  };
  return { el: root, refresh };
}

function statTile(label, value) {
  return h("div", { class: "card" }, h("span", { class: "small muted" }, label), h("span", { class: "stat-value" }, value));
}

function taskRate(tasks) {
  let ok = 0, closed = 0;
  for (const t of tasks || []) {
    if (["done", "failed", "no_changes"].includes(t.status)) closed += t.n;
    if (t.status === "done") ok += t.n;
  }
  return closed ? Math.round((ok / closed) * 100) + "%" : "No tasks yet";
}

// The fill carries severity. Icon and label go with it, so it's never color alone.
function meterCard(label, spent, cap) {
  if (!cap) return h("div", { class: "card" }, h("div", { class: "row between" }, h("h3", null, label), h("span", { class: "small muted" }, "Not set")));
  const share = spent / cap;
  const state = share >= 1 ? ["over", "● Reached: new work is stopped"] : share >= 0.8 ? ["near", "▲ Close to the limit"] : ["", "On track"];
  const bar = h("div", { class: "meter " + state[0], role: "meter", "aria-valuemin": "0", "aria-valuemax": String(cap), "aria-valuenow": String(Math.min(spent, cap)), "aria-label": label },
    h("div", { style: "width:" + Math.min(share * 100, 100) + "%" }));
  return h("div", { class: "card" }, h("div", { class: "row between" }, h("h3", null, label), h("span", { class: "small" }, usd(spent) + " of " + usd(cap))), bar, h("span", { class: "small muted" }, state[1]));
}

// Spend we can't measure must not read as $0.
function spendLabel(r) {
  return !r.usd && r.not_priced ? "not priced" : usd(r.usd);
}

// Ranked bars, one color: the order and length carry it, and each value is printed.
function barCard(title, rows) {
  const card = h("div", { class: "card" }, h("h3", null, title));
  if (!rows || !rows.length) { card.append(h("p", { class: "muted small" }, "No runs yet.")); return card; }
  const top = rows.slice(0, 7);
  const rest = rows.slice(7);
  if (rest.length) top.push({ name: "Other (" + rest.length + ")", usd: rest.reduce((n, r) => n + r.usd, 0), runs: rest.reduce((n, r) => n + r.runs, 0) });
  const max = Math.max(...top.map((r) => r.usd), 0);
  card.append(h("div", { class: "bars" }, top.map((r) => h("div", null,
    h("div", { class: "bar-label" }, r.name),
    h("div", { class: "bar-line" },
      h("div", { class: "bar-track" }, h("div", { class: "bar-fill", style: "width:" + (max ? Math.max((r.usd / max) * 100, 1) : 1) + "%", title: r.name + ": " + usd(r.usd) })),
      h("span", { class: "bar-value" }, spendLabel(r) + " · " + r.runs + (r.runs === 1 ? " run" : " runs")))))));
  return card;
}

function perfCard(rows) {
  const card = h("div", { class: "card" }, h("h3", null, "Performance by agent, last 30 days"));
  if (!rows || !rows.length) { card.append(h("p", { class: "muted small" }, "No runs yet.")); return card; }
  const cols = [
    ["Agent", (r) => r.name, false],
    ["Runs", (r) => count(r.runs), true],
    ["Success", (r) => (r.runs ? Math.round((r.ok / r.runs) * 100) : 0) + "%", true],
    ["Avg time", (r) => duration(r.avg_sec), true],
    ["Turns", (r) => count(r.turns), true],
    ["Tokens", (r) => count(r.input + r.output + r.cache_read + r.cache_write), true],
    ["Cache hits", (r) => { const t = r.input + r.cache_read + r.cache_write; return t ? Math.round((r.cache_read / t) * 100) + "%" : "-"; }, true],
    ["Retries", (r) => count(r.retries), true],
    ["Tool calls", (r) => count(r.tool_calls), true],
    ["Denied", (r) => count(r.denials), true],
    ["Spend", spendLabel, true],
  ];
  card.append(h("div", { class: "table-wrap" }, h("table", null,
    h("thead", null, h("tr", null, cols.map(([c, , n]) => h("th", { class: n ? "num" : null }, c)))),
    h("tbody", null, rows.map((r) => h("tr", null, cols.map(([, f, n]) => h("td", { class: n ? "num" : "break" }, f(r)))))))));
  return card;
}

function statesCard(rows) {
  if (!rows || !rows.length) return null;
  return h("div", { class: "card" }, h("h3", null, "How these figures were measured"),
    h("ul", { style: "margin:0;padding-left:18px", class: "small" }, rows.map((r) => h("li", null, r.runs + (r.runs === 1 ? " run " : " runs ") + (STATE_NOTES[r.state] || r.state)))));
}

function recentCard(rows) {
  if (!rows || !rows.length) return null;
  return h("details", { class: "card" }, h("summary", null, "Recent runs"), h("div", { class: "table-wrap" }, h("table", null,
    h("thead", null, h("tr", null, h("th", null, "Run"), h("th", null, "Agent"), h("th", null, "Status"), h("th", { class: "num" }, "Tokens"), h("th", { class: "num" }, "Spend"), h("th", null, "Basis"))),
    h("tbody", null, rows.map((r) => h("tr", null, h("td", null, r.id), h("td", { class: "break" }, r.agent), h("td", null, words(r.status)),
      h("td", { class: "num" }, count(r.tokens)), h("td", { class: "num" }, usd(r.usd)), h("td", null, r.usd_state)))))));
}

function systemCard(sys) {
  if (!sys) return null;
  const gb = (b) => (b / (1 << 30)).toFixed(1) + " GB";
  return h("div", { class: "card" }, h("h3", null, "Server, live"),
    sys.disk_total ? h("div", { class: "small" }, "Disk: " + gb(sys.disk_free) + " free of " + gb(sys.disk_total)) : null,
    sys.containers.length ? h("div", { class: "table-wrap" }, h("table", null,
      h("thead", null, h("tr", null, h("th", null, "Container"), h("th", { class: "num" }, "CPU"), h("th", { class: "num" }, "Memory"))),
      h("tbody", null, sys.containers.map((c) => h("tr", null, h("td", null, c.name), h("td", { class: "num" }, c.cpu), h("td", { class: "num" }, c.mem)))))) : h("p", { class: "small muted" }, "No agent containers are running."));
}
