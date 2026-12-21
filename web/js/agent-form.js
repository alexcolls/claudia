import { api } from "./api.js";
import { act, clear, field, h, report, select, toast } from "./dom.js";
import { CLI_NAMES } from "./format.js";

const MODE_NAMES = {
  ask: "Ask first: you approve each risky action",
  reviewed: "Reviewed: the CLI's classifier decides",
  allowlist: "Allowlist: only listed tools run",
  full: "Full auto: no checks inside the container",
};

// agentForm creates an agent, or edits an existing one.
export function agentForm(existing, onDone) {
  const ag = existing || {};
  const editing = !!existing;
  const name = h("input", { name: "name", value: ag.name || "", required: true });
  const cli = select("cli", Object.entries(CLI_NAMES), ag.cli || "claude");
  cli.disabled = editing;
  const cred = h("select", { name: "credential" });
  const model = h("input", { name: "model", value: ag.model || "", autocapitalize: "off", spellcheck: "false" });
  const mode = h("select", { name: "mode" });
  const tools = h("input", { name: "tools", value: ag.allowed_tools || "", placeholder: "Read,Edit,Bash(git status)", autocapitalize: "off" });
  const toolsField = field("Allowed tools (comma-separated)", tools);
  const maxRun = h("input", { type: "number", min: "0", step: "0.01", inputmode: "decimal", value: ag.max_run_usd || "" });
  const daily = h("input", { type: "number", min: "0", step: "0.01", inputmode: "decimal", value: ag.daily_budget_usd || "" });
  const limit = h("input", { type: "number", min: "1", inputmode: "numeric", value: ag.run_limit_sec ? Math.round(ag.run_limit_sec / 60) : 60 });
  const queue = h("input", { type: "checkbox", checked: editing ? ag.accepts_queue : true });
  const note = h("p", { class: "hint" });
  let presets = [], creds = [];

  async function refreshModes() {
    const c = creds.find((x) => String(x.id) === cred.value);
    const list = await api("/modes?cli=" + encodeURIComponent(cli.value) + "&preset=" + encodeURIComponent(c ? c.preset : ""));
    // Default to the safest mode the CLI offers. Modes are listed safest first.
    const wanted = mode.value || ag.mode;
    const keep = list.includes(wanted) ? wanted : list[0];
    clear(mode, list.map((m) => h("option", { value: m, selected: m === keep }, MODE_NAMES[m] || m)));
    toolsField.hidden = mode.value !== "allowlist";
    tools.placeholder = cli.value === "agy" ? "command(git status),command(npm test)" : "Read,Edit,Bash(git status)";
    const p = c && presets.find((x) => x.key === c.preset);
    let text = p && p.note ? p.note : "";
    if (!c && cli.value === "claude") {
      text = "Subscription: after creating the agent, sign in from its Terminal tab. Each agent keeps its own login, so add one agent per account. Plan limits assume ordinary individual use, so this agent stays out of the queue by default, and costs aren't measured in USD.";
    }
    note.textContent = text;
    if (!editing && !c) queue.checked = false;
    if (!editing && c) queue.checked = true;
  }
  function fillCreds() {
    const matching = creds.filter((c) => { const p = presets.find((x) => x.key === c.preset); return p && p.cli === cli.value; });
    const opts = matching.map((c) => h("option", { value: String(c.id), selected: c.id === ag.credential_id }, c.name));
    if (cli.value === "claude") opts.push(h("option", { value: "", selected: editing && !ag.credential_id }, "Claude subscription (sign in from the terminal)"));
    clear(cred, opts);
  }
  cli.addEventListener("change", act(async () => { clear(mode); fillCreds(); await refreshModes(); }));
  cred.addEventListener("change", act(refreshModes));
  mode.addEventListener("change", () => { toolsField.hidden = mode.value !== "allowlist"; });
  (async () => {
    try {
      [presets, creds] = await Promise.all([api("/presets"), api("/credentials")]);
      fillCreds();
      await refreshModes();
    } catch (e) { report(e); }
  })();

  return h("form", { style: "display:flex;flex-direction:column;gap:10px", onsubmit: (e) => {
    e.preventDefault();
    act(async () => {
      const body = {
        name: name.value, cli: cli.value, credential_id: Number(cred.value) || 0, model: model.value, mode: mode.value,
        allowed_tools: tools.value, max_run_usd: Number(maxRun.value) || 0, daily_budget_usd: Number(daily.value) || 0,
        run_limit_sec: Math.round((Number(limit.value) || 60) * 60), accepts_queue: queue.checked,
      };
      const saved = await api(editing ? "/agents/" + ag.id : "/agents", { method: editing ? "PUT" : "POST", body });
      toast(editing ? "Saved" : "Agent created");
      if (onDone) onDone(saved); else location.hash = "#/agents/" + saved.id;
    })();
  } },
    h("div", { class: "fields" }, field("Name", name), field("CLI", cli), field("Credential", cred), field("Model", model, "Required for Codex, Antigravity and gateways, so usage can be priced.")),
    field("Permissions", mode), toolsField, note,
    h("div", { class: "fields" }, field("Per-run cap (USD)", maxRun, "Enforced by Claude Code. Leave empty for none."), field("Daily budget (USD)", daily), field("Run time limit (minutes)", limit)),
    h("label", { class: "check" }, queue, "Takes tasks from the queue"),
    h("div", null, h("button", { class: "primary", type: "submit" }, editing ? "Save" : "Create agent")));
}
