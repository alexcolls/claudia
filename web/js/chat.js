import { api } from "./api.js";
import { act, clear, h, toast } from "./dom.js";

// openChat shows an agent's conversation in body, with a box to send messages.
export function openChat(body, id) {
  const log = h("div", { class: "feed", "aria-live": "polite" });
  const input = h("textarea", { rows: 2, placeholder: "Message this agent", "aria-label": "Message" });
  const send = act(async () => {
    const text = input.value.trim();
    if (!text) return;
    await api("/agents/" + id + "/messages", { method: "POST", body: { text } });
    input.value = "";
  });
  const stop = h("button", { type: "button", class: "danger", hidden: true, onclick: act(async () => { await api("/agents/" + id + "/stop", { method: "POST" }); toast("Stopping"); }) }, "Stop");
  const composer = h("form", { class: "composer", onsubmit: (e) => { e.preventDefault(); send(e); } }, input, stop,
    h("button", { class: "primary", type: "submit" }, "Send"));
  input.addEventListener("keydown", (e) => { if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) { e.preventDefault(); send(e); } });
  clear(body, log, composer);

  const feed = newFeed(log);
  const events = new EventSource("/api/events?agent=" + id);
  events.onmessage = (e) => {
    const m = JSON.parse(e.data);
    if (m.data && m.data.kind !== "state") feed.add(m.data);
  };
  return {
    update(ag) { stop.hidden = !ag.running; },
    close() { events.close(); },
  };
}

// newFeed renders normalized events. Deltas build a live bubble that the finished
// message replaces.
function newFeed(log) {
  let live = null;
  const tools = new Map();
  const follow = () => {
    if (window.innerHeight + window.scrollY > document.body.offsetHeight - 240) window.scrollTo(0, document.body.scrollHeight);
  };
  return {
    add(ev) {
      if (!ev || !ev.kind) return;
      switch (ev.kind) {
        case "delta":
          if (!live) { live = h("div", { class: "msg text live" }); log.append(live); }
          live.append(document.createTextNode(ev.text));
          break;
        case "text":
          if (live) { live.remove(); live = null; }
          log.append(h("div", { class: "msg text" }, ev.text));
          break;
        case "user":
          log.append(h("div", { class: "msg user" }, ev.text));
          break;
        case "tool_call": {
          const body = h("pre", { class: "mono" }, prettyInput(ev.input));
          const box = h("details", { class: "tool" }, h("summary", null, ev.tool || "tool"), body);
          if (ev.tool_id) tools.set(ev.tool_id, box);
          log.append(box);
          break;
        }
        case "tool_result": {
          const box = tools.get(ev.tool_id);
          if (ev.is_error && box) box.classList.add("err");
          if (ev.text) {
            const out = h("pre", { class: "mono" }, ev.text);
            if (box) box.append(out);
            else log.append(h("details", { class: "tool" }, h("summary", null, "Tool output"), out));
          }
          break;
        }
        case "result":
          if (live) { live.remove(); live = null; }
          // A success repeats the last message. Failures also get an error event.
          break;
        case "error":
          if (live) { live.classList.remove("live"); live = null; }
          log.append(h("div", { class: "msg error" }, ev.text));
          break;
        default:
          log.append(h("div", { class: "msg status" }, ev.text));
      }
      follow();
    },
  };
}

function prettyInput(raw) {
  if (!raw) return "";
  try { return JSON.stringify(JSON.parse(raw), null, 2); } catch { return raw; }
}
