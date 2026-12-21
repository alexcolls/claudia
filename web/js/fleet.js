import { agentForm } from "./agent-form.js";
import { api } from "./api.js";
import { armed, clear, h, pill, toast } from "./dom.js";
import { CLI_NAMES, words } from "./format.js";

export function agentStatus(ag) {
  if (ag.pause_reason) return pill("paused", "warn");
  if (ag.running) return pill("running", "busy");
  return pill("idle", "good");
}

export function fleetPage() {
  const list = h("div", { style: "display:flex;flex-direction:column;gap:8px" });
  const banners = h("div", { style: "display:contents" });
  const formBox = h("details", { class: "card" }, h("summary", null, "New agent"));
  let formBuilt = false;
  formBox.addEventListener("toggle", () => {
    if (formBox.open && !formBuilt) { formBuilt = true; formBox.append(agentForm()); }
  });
  const el = h("div", { style: "display:contents" },
    h("div", { class: "row between" }, h("h2", null, "Agents"),
      armed("Stop all", "Tap again to stop all", async () => { await api("/stop-all", { method: "POST" }); toast("Stopping all agents"); })),
    banners, list, formBox);
  return {
    el,
    async refresh() {
      const st = await api("/state");
      clear(banners, st.dispatch_block ? h("div", { class: "banner" }, st.dispatch_block) : null);
      if (!st.agents.length) {
        clear(list, h("div", { class: "card muted" }, "No agents yet. Create one below. For an API key, add a credential in Settings first."));
        return;
      }
      clear(list, st.agents.map((ag) => h("a", { class: "list-link", href: "#/agents/" + ag.id },
        h("div", { class: "card" },
          h("div", { class: "row between" }, h("strong", { class: "break" }, ag.name), agentStatus(ag)),
          h("div", { class: "small muted" }, [CLI_NAMES[ag.cli] || ag.cli, ag.model, words(ag.mode), ag.credential_id ? ag.preset : (ag.account || "subscription, not signed in")].filter(Boolean).join(" · ")),
          ag.pause_reason ? h("div", { class: "small" }, ag.pause_reason) : null))));
    },
  };
}
