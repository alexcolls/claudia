import { api } from "./api.js";
import { act, armed, clear, field, h, toast } from "./dom.js";

export function settingsPage() {
  const credList = h("div", { style: "display:flex;flex-direction:column;gap:6px" });
  const priceList = h("div", { class: "table-wrap" });
  const daily = h("input", { type: "number", min: "0", step: "0.01", inputmode: "decimal" });
  const monthly = h("input", { type: "number", min: "0", step: "0.01", inputmode: "decimal" });
  const webhook = h("input", { type: "url", placeholder: "https://ntfy.sh/your-private-topic", autocapitalize: "off", spellcheck: "false" });
  let loaded = false, presets = [];

  const presetSel = h("select", { name: "preset" });
  const credName = h("input", { name: "name", required: true });
  const varsBox = h("div", { style: "display:flex;flex-direction:column;gap:10px" });
  const noteBox = h("p", { class: "hint" });
  function drawVars() {
    const p = presets.find((x) => x.key === presetSel.value);
    if (!p) return;
    noteBox.textContent = p.note || "";
    const rows = [
      ...(p.env || []).map((n) => field(n, h("input", { "data-env": n, type: n.includes("URL") || n.includes("REGION") || n.includes("PROJECT") || n.includes("LOCATION") || n.includes("RESOURCE") ? "text" : "password", autocomplete: "off", autocapitalize: "off", spellcheck: "false" }))),
      ...(p.files || []).map((n) => field(n + " (paste the file's contents)", h("textarea", { "data-file": n, rows: 4, autocapitalize: "off", spellcheck: "false" }))),
    ];
    clear(varsBox, rows, field("Extra variables (one NAME=value per line)", h("textarea", { "data-extra": "1", rows: 2, autocapitalize: "off", spellcheck: "false" }), "Optional, for example a custom base URL."));
  }
  presetSel.addEventListener("change", drawVars);

  const credForm = h("form", { style: "display:flex;flex-direction:column;gap:10px", onsubmit: (e) => {
    e.preventDefault();
    act(async () => {
      const env = {}, files = {};
      for (const i of varsBox.querySelectorAll("[data-env]")) if (i.value) env[i.dataset.env] = i.value;
      for (const i of varsBox.querySelectorAll("[data-file]")) if (i.value) files[i.dataset.file] = i.value;
      const extra = varsBox.querySelector("[data-extra]").value;
      for (const line of extra.split("\n")) {
        const at = line.indexOf("=");
        if (at > 0) env[line.slice(0, at).trim()] = line.slice(at + 1).trim();
      }
      await api("/credentials", { method: "POST", body: { name: credName.value, preset: presetSel.value, env, files } });
      credName.value = "";
      drawVars();
      toast("Credential saved");
      await refresh();
    })();
  } }, field("Provider", presetSel), noteBox, field("Name", credName), varsBox,
    h("p", { class: "hint" }, "Stored encrypted. Agents can read keys passed to them, so use dedicated keys with a spend limit set at the provider."),
    h("div", null, h("button", { class: "primary", type: "submit" }, "Save credential")));

  const pm = h("input", { placeholder: "Model ID", autocapitalize: "off", spellcheck: "false", required: true, "aria-label": "Model ID" });
  const num = (label) => h("input", { type: "number", min: "0", step: "0.001", inputmode: "decimal", placeholder: label, "aria-label": label + " per million tokens" });
  const [pi, po, pr, pw] = ["Input", "Output", "Cache read", "Cache write"].map(num);
  const priceForm = h("form", { class: "fields", onsubmit: (e) => {
    e.preventDefault();
    act(async () => {
      await api("/prices", { method: "PUT", body: { model: pm.value.trim(), input: Number(pi.value) || 0, output: Number(po.value) || 0, cache_read: Number(pr.value) || 0, cache_write: Number(pw.value) || 0 } });
      for (const i of [pm, pi, po, pr, pw]) i.value = "";
      await refresh();
    })();
  } }, pm, pi, po, pr, pw, h("button", { type: "submit" }, "Save price"));

  const refresh = async () => {
    const [creds, prices, settings, ps] = await Promise.all([api("/credentials"), api("/prices"), api("/settings"), loaded ? null : api("/presets")]);
    if (!loaded) {
      loaded = true;
      presets = ps;
      clear(presetSel, presets.map((p) => h("option", { value: p.key }, p.label)));
      drawVars();
      daily.value = settings.budget_daily_usd || "";
      monthly.value = settings.budget_monthly_usd || "";
      webhook.value = settings.webhook_url || "";
    }
    clear(credList, creds.length ? creds.map((c) => h("div", { class: "row between" },
      h("span", { class: "grow break" }, h("strong", null, c.name), h("span", { class: "small muted" }, " " + c.preset + ": " + c.vars.sort().join(", "))),
      armed("Delete", "Tap again", async () => { await api("/credentials/" + c.id, { method: "DELETE" }); await refresh(); }))) : h("p", { class: "muted small" }, "No credentials yet."));
    prices.sort((a, b) => a.model.localeCompare(b.model));
    clear(priceList, h("table", null,
      h("thead", null, h("tr", null, h("th", null, "Model"), ["Input", "Output", "Cache read", "Cache write"].map((c) => h("th", { class: "num" }, c)), h("th", null, "Checked"), h("th", null, ""))),
      h("tbody", null, prices.map((p) => h("tr", null, h("td", { class: "break" }, p.model),
        [p.input, p.output, p.cache_read, p.cache_write].map((v) => h("td", { class: "num" }, v)), h("td", null, p.checked_at),
        h("td", null, armed("Delete", "Sure?", async () => { await api("/prices/" + encodeURIComponent(p.model), { method: "DELETE" }); await refresh(); })))))));
  };

  const el = h("div", { style: "display:contents" },
    h("div", { class: "card" }, h("h2", null, "Credentials"), credList, h("details", null, h("summary", null, "Add a credential"), credForm)),
    h("form", { class: "card", onsubmit: (e) => {
      e.preventDefault();
      act(async () => {
        await api("/settings", { method: "PUT", body: { budget_daily_usd: daily.value, budget_monthly_usd: monthly.value, webhook_url: webhook.value } });
        toast("Saved");
      })();
    } }, h("h2", null, "Budgets and alerts"),
      h("div", { class: "fields" }, field("Daily budget (USD)", daily), field("Monthly budget (USD)", monthly)),
      h("p", { class: "hint" }, "Reaching a budget stops new tasks and interrupts running agents. These are estimates, so also set a limit at your provider."),
      field("Webhook URL", webhook, "Gets approval requests and failures. Works with ntfy, Slack and Discord. Only the tool's name is sent, never its input."),
      h("div", null, h("button", { class: "primary", type: "submit" }, "Save"))),
    h("div", { class: "card" }, h("h2", null, "Prices"), h("p", { class: "hint" }, "USD per million tokens. Used for CLIs that don't report USD, and for estimates during a run. Prices change, so check the dates."), priceList, priceForm));
  return { el, refresh };
}
