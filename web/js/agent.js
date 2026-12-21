import { agentForm } from "./agent-form.js";
import { api } from "./api.js";
import { openChat } from "./chat.js";
import { act, armed, clear, h, toast } from "./dom.js";
import { agentStatus } from "./fleet.js";
import { CLI_NAMES, words } from "./format.js";
import { openTerminal } from "./terminal.js";

export function agentPage(id) {
  const head = h("div", { class: "card" });
  const body = h("div", { style: "display:contents" });
  let ag = null;
  let open = null; // the current tab: { update, close }, both optional

  const tabs = {
    chat: ["Chat", () => openChat(body, id)],
    terminal: ["Terminal", () => openTerminal(body, ag, refreshHead)],
    settings: ["Settings", showSettings],
  };
  const buttons = Object.entries(tabs).map(([name, [label]]) =>
    h("button", { type: "button", role: "tab", "aria-selected": "false", onclick: () => setTab(name) }, label));

  function setTab(name) {
    if (!ag) return; // still loading
    closeTab();
    Object.keys(tabs).forEach((k, i) => buttons[i].setAttribute("aria-selected", String(k === name)));
    open = tabs[name][1]();
    if (open.update) open.update(ag);
  }
  function closeTab() {
    if (open && open.close) open.close();
    open = null;
  }

  function showSettings() {
    clear(body, h("div", { class: "card" },
      agentForm(ag, (saved) => { ag = saved; refreshHead(); }),
      h("div", { class: "row" },
        h("button", { type: "button", onclick: act(async () => { await api("/agents/" + id + "/reset", { method: "POST" }); toast("The next message starts a new conversation"); }) }, "New conversation"),
        armed("Delete agent", "Tap again: deletes its files too", async () => { await api("/agents/" + id, { method: "DELETE" }); location.hash = "#/"; }))));
    return {};
  }

  async function refreshHead() {
    ag = await api("/agents/" + id);
    clear(head,
      h("div", { class: "row between" }, h("h2", { class: "break" }, ag.name), agentStatus(ag)),
      h("div", { class: "small muted" }, [CLI_NAMES[ag.cli] || ag.cli, ag.model, words(ag.mode), ag.credential_id ? "" : (ag.account || "not signed in")].filter(Boolean).join(" · ")),
      ag.pause_reason ? h("div", { class: "row between" }, h("span", { class: "small break grow" }, ag.pause_reason),
        h("button", { type: "button", onclick: act(async () => { await api("/agents/" + id + "/unpause", { method: "POST" }); refreshHead(); }) }, "Resume")) : null);
    if (open && open.update) open.update(ag);
  }

  const el = h("div", { style: "display:contents" }, head, h("div", { class: "subtabs", role: "tablist" }, buttons), body);
  let started = false;
  return {
    el,
    async refresh() {
      await refreshHead();
      // A new subscription agent can't do anything until it signs in.
      if (!started) { started = true; setTab(!ag.credential_id && !ag.account ? "terminal" : "chat"); }
    },
    destroy: closeTab,
  };
}
