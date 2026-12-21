import { api } from "./api.js";
import { act, clear, h, toast } from "./dom.js";
import { when } from "./format.js";

export function approvalsPage(focusID) {
  const pending = h("div", { style: "display:flex;flex-direction:column;gap:10px" });
  const past = h("div", { class: "table-wrap" });
  const kept = new Map(); // keeps half-filled cards across refreshes
  const refresh = async () => {
    const all = await api("/approvals");
    const waiting = all.filter((a) => a.status === "pending");
    const ids = new Set(waiting.map((a) => a.id));
    for (const id of kept.keys()) if (!ids.has(id)) kept.delete(id);
    if (!waiting.length) clear(pending, h("div", { class: "card muted" }, "Nothing is waiting for you."));
    else clear(pending, waiting.map((a) => {
      if (!kept.has(a.id)) kept.set(a.id, approvalCard(a, refresh));
      return kept.get(a.id);
    }));
    const target = focusID && kept.get(focusID);
    if (target) { target.scrollIntoView({ block: "center" }); focusID = 0; }
    const done = all.filter((a) => a.status !== "pending").slice(0, 30);
    clear(past, done.length ? h("table", null,
      h("thead", null, h("tr", null, ["Agent", "Tool", "Outcome", "When"].map((c) => h("th", null, c)))),
      h("tbody", null, done.map((a) => h("tr", null, h("td", { class: "break" }, a.agent_name), h("td", { class: "break" }, a.tool),
        h("td", null, a.status), h("td", null, when(a.decided_at)))))) : h("p", { class: "muted small" }, "No past requests."));
  };
  return { el: h("div", { style: "display:contents" }, h("h2", null, "Waiting for you"), pending,
    h("details", { class: "card" }, h("summary", null, "Recent decisions"), past)), refresh };
}

function approvalCard(a, refresh) {
  const decide = (allow, extra) => act(async () => {
    await api("/approvals/" + a.id, { method: "POST", body: { allow, ...extra } });
    await refresh();
  });
  const message = h("input", { placeholder: "Reason (optional): the agent sees this", "aria-label": "Reason for denying" });
  const deny = h("button", { type: "button", class: "danger", onclick: (e) => decide(false, { message: message.value })(e) }, "Deny");
  const head = h("div", { class: "row between" }, h("strong", { class: "break" }, a.agent_name), h("span", { class: "small muted" }, when(a.created_at)));

  let input = null;
  try { input = JSON.parse(a.input); } catch { /* clipped, so show it as text */ }
  if (a.tool === "AskUserQuestion" && input && Array.isArray(input.questions)) {
    const readers = input.questions.map((q, i) => {
      const type = q.multiSelect ? "checkbox" : "radio";
      const other = h("input", { placeholder: "Or type your own answer", "aria-label": "Your own answer" });
      const box = h("fieldset", { style: "border:0;padding:0;margin:0;display:flex;flex-direction:column;gap:6px" },
        h("legend", { style: "font-weight:600;padding:0;margin-bottom:4px" }, q.question),
        (q.options || []).map((o) => h("label", { class: "check" }, h("input", { type, name: "q" + a.id + "-" + i, value: o.label }),
          h("span", null, h("span", { style: "color:var(--ink)" }, o.label), o.description ? " - " + o.description : ""))), other);
      return { box, read: () => {
        if (other.value.trim()) return other.value.trim();
        const picked = [...box.querySelectorAll("input:checked")].map((x) => x.value);
        return q.multiSelect ? picked.join(", ") : picked[0];
      }, question: q.question };
    });
    const submit = h("button", { type: "button", class: "primary", onclick: (e) => {
      const answers = {};
      for (const r of readers) {
        const v = r.read();
        if (!v) { toast("Please answer: " + r.question); return; }
        answers[r.question] = v;
      }
      decide(true, { input: { questions: input.questions, answers } })(e);
    } }, "Send answer");
    return h("div", { class: "card" }, head, h("div", { class: "small muted" }, "The agent has a question"), readers.map((r) => r.box), message, h("div", { class: "row" }, submit, deny));
  }
  return h("div", { class: "card" }, head,
    h("div", null, "Wants to use ", h("strong", { class: "break" }, a.tool)),
    h("pre", { class: "code mono" }, input ? JSON.stringify(input, null, 2) : a.input),
    message,
    h("div", { class: "row" }, h("button", { type: "button", class: "primary", onclick: (e) => decide(true, {})(e) }, "Allow"), deny));
}
