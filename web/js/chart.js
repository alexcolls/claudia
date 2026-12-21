import { clear, h, s } from "./dom.js";
import { usd } from "./format.js";

function niceMax(v) {
  if (v <= 0) return 1;
  const p = Math.pow(10, Math.floor(Math.log10(v)));
  for (const m of [1, 2, 5, 10]) if (m * p >= v) return m * p;
  return 10 * p;
}

// One series, so one color and no legend: the title says what's plotted.
export function dailyChart(rows) {
  const wrap = h("div", { class: "chart" });
  if (!rows.length) { wrap.append(h("p", { class: "muted small" }, "No runs yet.")); return wrap; }
  // Fill the gaps, so columns line up with real days.
  const byDay = new Map(rows.map((r) => [r.day, r]));
  const days = [];
  for (let i = 29; i >= 0; i--) {
    const d = new Date(); d.setDate(d.getDate() - i);
    const key = d.getFullYear() + "-" + String(d.getMonth() + 1).padStart(2, "0") + "-" + String(d.getDate()).padStart(2, "0");
    days.push({ day: key, usd: byDay.has(key) ? byDay.get(key).usd : 0, runs: byDay.has(key) ? byDay.get(key).runs : 0 });
  }
  const tip = h("div", { class: "tip", hidden: true });
  const draw = () => {
    const width = Math.max(wrap.clientWidth, 260), height = 170, left = 44, bottom = 22, top = 8, right = 4;
    const max = niceMax(Math.max(...days.map((d) => d.usd)));
    const y = (v) => top + (height - top - bottom) * (1 - v / max);
    const band = (width - left - right) / days.length;
    const barW = Math.min(24, Math.max(3, band - 2)); // 2px surface gap between neighbours
    const svg = s("svg", { viewBox: "0 0 " + width + " " + height, role: "img", "aria-label": "Estimated spend per day for the last 30 days. The table below has the values." });
    for (const t of [0, max / 2, max]) {
      svg.append(s("line", { class: t === 0 ? "base" : "grid", x1: left, x2: width - right, y1: y(t), y2: y(t) }));
      // Two significant figures: rounding a tick to cents would misstate the axis.
      const label = s("text", { x: left - 6, y: y(t) + 4, "text-anchor": "end" }, t === 0 ? "$0" : "$" + Number(t.toPrecision(2)));
      svg.append(label);
    }
    days.forEach((d, i) => {
      const x = left + band * i + (band - barW) / 2;
      const hit = s("rect", { class: "hit", x: left + band * i, y: top, width: band, height: height - top - bottom, tabindex: d.runs ? 0 : null, "aria-label": d.day + ": " + usd(d.usd) });
      const show = () => {
        clear(tip, h("b", null, usd(d.usd)), d.day + " · " + d.runs + (d.runs === 1 ? " run" : " runs"));
        tip.hidden = false;
        const room = wrap.clientWidth - tip.offsetWidth;
        tip.style.left = Math.max(0, Math.min(x - tip.offsetWidth / 2, room)) + "px";
        tip.style.top = "0px";
      };
      hit.addEventListener("pointerenter", show);
      hit.addEventListener("pointerdown", show);
      hit.addEventListener("focus", show);
      hit.addEventListener("pointerleave", () => { tip.hidden = true; });
      hit.addEventListener("blur", () => { tip.hidden = true; });
      svg.append(hit);
      if (d.usd > 0) {
        // 4px rounded data-end, square at the baseline.
        const h0 = Math.max(2, height - bottom - y(d.usd)), r = Math.min(4, barW / 2, h0);
        const by = height - bottom - h0;
        svg.append(s("path", { class: "col", d: `M${x},${height - bottom}V${by + r}Q${x},${by} ${x + r},${by}H${x + barW - r}Q${x + barW},${by} ${x + barW},${by + r}V${height - bottom}Z`, "pointer-events": "none" }));
      }
    });
    for (const i of [0, days.length - 1]) {
      svg.append(s("text", { x: i === 0 ? left : width - right, y: height - 6, "text-anchor": i === 0 ? "start" : "end" }, days[i].day.slice(5)));
    }
    clear(wrap, svg, tip);
  };
  const ro = new ResizeObserver(draw);
  ro.observe(wrap);
  const table = h("details", null, h("summary", { class: "small" }, "Show as a table"), h("div", { class: "table-wrap" }, h("table", null,
    h("thead", null, h("tr", null, h("th", null, "Day"), h("th", { class: "num" }, "Spend"), h("th", { class: "num" }, "Runs"))),
    h("tbody", null, rows.slice().reverse().map((r) => h("tr", null, h("td", null, r.day), h("td", { class: "num" }, usd(r.usd)), h("td", { class: "num" }, r.runs)))))));
  return h("div", { style: "display:flex;flex-direction:column;gap:8px" }, wrap, table);
}
