export const CLI_NAMES = { claude: "Claude Code", codex: "Codex", agy: "Antigravity (experimental)" };

export function usd(n) {
  n = Number(n) || 0;
  if (n === 0) return "$0";
  if (Math.abs(n) >= 1) return "$" + n.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  if (Math.abs(n) >= 0.01) return "$" + n.toFixed(2);
  return "$" + n.toFixed(4);
}
export function count(n) {
  n = Number(n) || 0;
  if (n >= 1e6) return (n / 1e6).toFixed(1) + "M";
  if (n >= 10000) return (n / 1e3).toFixed(1) + "K";
  return n.toLocaleString();
}
export const words = (t) => String(t || "").replaceAll("_", " ");
export const when = (ts) => (ts ? new Date(ts * 1000).toLocaleString(undefined, { dateStyle: "short", timeStyle: "short" }) : "");

export function duration(sec) {
  sec = Math.round(Number(sec) || 0);
  if (sec < 90) return sec + "s";
  if (sec < 5400) return Math.round(sec / 60) + "m";
  return (sec / 3600).toFixed(1) + "h";
}
