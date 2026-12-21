// Agent output and tool input are untrusted, since a prompt-injected agent writes
// them. Everything reaches the DOM through textContent or attributes set in h().
// Never use innerHTML here.

import { LoginRequired } from "./api.js";
import { words } from "./format.js";

// h makes an HTML element, and s an SVG one.
export function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  fill(el, attrs, kids);
  return el;
}

export function s(tag, attrs, ...kids) {
  const el = document.createElementNS("http://www.w3.org/2000/svg", tag);
  fill(el, attrs, kids);
  return el;
}

function fill(el, attrs, kids) {
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "value" || k === "checked" || k === "disabled" || k === "selected") el[k] = v;
    else el.setAttribute(k === "class" ? "class" : k, v === true ? "" : v);
  }
  for (const kid of kids.flat(Infinity)) {
    if (kid === null || kid === undefined || kid === false) continue;
    el.append(kid.nodeType ? kid : document.createTextNode(String(kid)));
  }
}

export function clear(el, ...kids) {
  el.replaceChildren();
  fill(el, null, kids);
}

let toastTimer;
export function toast(msg) {
  let t = document.getElementById("toast");
  if (!t) {
    t = h("div", { id: "toast", role: "alert" });
    document.body.append(t);
  }
  t.textContent = msg;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => t.remove(), 6000);
}

// report shows an error to the owner.
export function report(e) {
  if (!(e instanceof LoginRequired)) toast(e.message);
}

// act wraps a button action: reports failures and stops double taps.
export function act(fn) {
  return async (ev) => {
    const b = ev && ev.currentTarget;
    if (b && b.disabled) return;
    if (b && b.tagName === "BUTTON") b.disabled = true;
    try { await fn(ev); } catch (e) { report(e); }
    if (b && b.tagName === "BUTTON") b.disabled = false;
  };
}

// armed is a two-tap button for anything hard to undo.
export function armed(label, sure, fn, cls) {
  let timer;
  const b = h("button", { type: "button", class: cls || "danger" }, label);
  b.addEventListener("click", act(async () => {
    if (!b.classList.contains("armed")) {
      b.classList.add("armed");
      b.textContent = sure;
      timer = setTimeout(() => { b.classList.remove("armed"); b.textContent = label; }, 4000);
      return;
    }
    clearTimeout(timer);
    b.classList.remove("armed");
    b.textContent = label;
    await fn();
  }));
  return b;
}

export function field(label, control, hint) {
  return h("label", null, label, control, hint ? h("span", { class: "hint" }, hint) : null);
}

export function select(name, options, value) {
  return h("select", { name }, options.map(([v, text]) => h("option", { value: v, selected: v === value }, text)));
}

export function pill(text, kind) {
  return h("span", { class: "pill " + (kind || "") }, words(text));
}
