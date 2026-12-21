import { api } from "./api.js";
import { clear, h, report, toast } from "./dom.js";

// xterm.js is big, so it only loads when a terminal opens.
let xtermLoading = null;
function loadXterm() {
  if (!xtermLoading) {
    xtermLoading = new Promise((resolve, reject) => {
      document.head.append(h("link", { rel: "stylesheet", href: "vendor/xterm.css" }));
      const load = (src) => new Promise((ok, no) => document.head.append(h("script", { src, onload: ok, onerror: () => no(new Error("Couldn't load the terminal")) })));
      load("vendor/xterm.js").then(() => load("vendor/addon-fit.js")).then(resolve, reject);
    });
  }
  return xtermLoading;
}

// openTerminal shows a shell in an agent's container. onAccount is called if the agent
// turns out to be signed in as someone else than ag says.
export function openTerminal(body, ag, onAccount) {
  let closed = false, stop = null;
  clear(body, h("div", { class: "muted" }, "Loading the terminal..."));
  loadXterm().then(() => { if (!closed) stop = start(body, ag, onAccount); }).catch(report);
  return {
    close() {
      closed = true;
      if (stop) stop();
    },
  };
}

function start(body, ag, onAccount) {
  const box = h("div");
  const wrap = h("div", { class: "term-wrap" }, box);
  const status = h("span", { class: "small muted" }, "Connecting...");
  const send = (data) => {
    if (!ws || ws.readyState !== 1) return false;
    ws.send(new TextEncoder().encode(data));
    return true;
  };
  // Phones have no Esc or Ctrl key. Above the terminal, since an on-screen keyboard
  // covers whatever is below it.
  const keys = h("div", { class: "keys" }, [["Esc", "\x1b"], ["Tab", "\t"], ["Ctrl-C", "\x03"], ["Ctrl-D", "\x04"], ["Up", "\x1b[A"], ["Down", "\x1b[B"], ["Enter", "\r"]]
    .map(([label, seq]) => h("button", { type: "button", onclick: () => { send(seq); t.focus(); } }, label)));
  let ws = null, open = true;
  const reconnect = h("button", { type: "button", hidden: true, onclick: () => connect() }, "Reconnect");
  const signin = ag.credential_id ? null : signinBox(ag, send, onAccount);
  clear(body, signin && signin.el,
    h("div", { class: "row between" }, status, reconnect), keys, wrap,
    h("p", { class: "hint" }, "The session runs in tmux, so it keeps going if you lose connection. API keys aren't in this shell."));
  const t = new window.Terminal({ convertEol: false, fontSize: 13, cursorBlink: true, scrollback: 5000 });
  const fit = new window.FitAddon.FitAddon();
  t.loadAddon(fit);
  t.open(box);
  const sendSize = () => { if (ws && ws.readyState === 1) ws.send(JSON.stringify({ cols: t.cols, rows: t.rows })); };
  const onResize = () => { try { fit.fit(); sendSize(); } catch { /* not visible right now */ } };
  window.addEventListener("resize", onResize);
  t.onData(send);
  function connect() {
    reconnect.hidden = true;
    status.textContent = "Connecting...";
    ws = new WebSocket((location.protocol === "https:" ? "wss://" : "ws://") + location.host + "/api/agents/" + ag.id + "/terminal");
    ws.binaryType = "arraybuffer";
    ws.onopen = () => { status.textContent = "Connected"; onResize(); t.focus(); };
    ws.onmessage = (e) => { t.write(new Uint8Array(e.data)); };
    ws.onclose = () => { if (open) { status.textContent = "Disconnected. The session is still running."; reconnect.hidden = false; } };
  }
  onResize();
  connect();
  return () => {
    open = false;
    window.removeEventListener("resize", onResize);
    if (signin) signin.stop();
    ws.close();
    t.dispose();
  };
}

// signinBox helps a subscription agent sign in. The CLI in the terminal runs the
// sign-in, on Anthropic's own page. This makes its long link tappable and gives phones
// somewhere to paste the code. The code only goes to the terminal, and isn't kept.
function signinBox(ag, send, onAccount) {
  const box = h("div", { class: "banner", style: "display:flex;flex-direction:column;gap:8px" });
  const code = h("input", { "aria-label": "Sign-in code", placeholder: "Paste the code here", autocomplete: "off", autocapitalize: "off", spellcheck: "false" });
  const pasted = h("form", { class: "row", onsubmit: (e) => {
    e.preventDefault();
    if (!code.value.trim()) return;
    if (!send(code.value.trim() + "\r")) { toast("The terminal isn't connected. Try again in a moment."); return; }
    code.value = "";
    toast("Code sent. Watch the terminal below.");
  } }, h("span", { class: "grow" }, code), h("button", { class: "primary", type: "submit" }, "Send code"));
  let timer = null, shownUrl = null;
  const stop = () => { clearInterval(timer); timer = null; };
  const poll = () => { if (!timer) timer = setInterval(check, 2000); };
  function start() {
    // Ctrl-C first, in case an earlier sign-in is still waiting for its code. Without
    // the pause, the waiting CLI could read the command as the code.
    if (!send("\x03")) { toast("The terminal is still connecting. Try again in a moment."); return; }
    setTimeout(() => send("clear && claude auth login\r"), 500);
    shownUrl = null;
    clear(box, h("span", null, "Starting the sign-in..."));
    poll();
  }
  async function check() {
    let st;
    try { st = await api("/agents/" + ag.id + "/signin"); } catch { return; }
    if (st.account) {
      stop();
      shownUrl = null;
      clear(box, h("span", null, "Signed in as " + st.account + "."),
        h("span", { class: "hint" }, "To change account, run claude auth logout here, then sign in again. Use a separate agent for each account you want to keep."));
      if (st.account !== ag.account) onAccount();
      return;
    }
    if (st.url) {
      poll(); // a sign-in left waiting on an earlier visit still needs watching
      if (st.url === shownUrl) return; // redrawing would wipe a half-pasted code
      shownUrl = st.url;
      clear(box, h("a", { href: st.url, target: "_blank", rel: "noopener noreferrer" }, "Open the Claude sign-in page"), pasted,
        h("span", { class: "hint" }, "Sign in there with the account for this agent, then paste the code it gives you."),
        h("div", null, h("button", { type: "button", onclick: start }, "Start again")));
    } else if (!timer) {
      clear(box, h("span", null, "This agent isn't signed in to a Claude account."),
        h("div", null, h("button", { type: "button", class: "primary", onclick: start }, "Sign in")));
    }
  }
  check();
  return { el: box, stop };
}
