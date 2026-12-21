import { api } from "./api.js";
import { act, armed, clear, field, h, pill, report, select, toast } from "./dom.js";
import { CLI_NAMES } from "./format.js";

const TASK_KIND = { done: "good", running: "busy", failed: "bad", no_changes: "warn", blocked: "warn", waiting: "", queued: "" };

export function queuePage() {
  const list = h("div", { style: "display:flex;flex-direction:column;gap:8px" });
  const banner = h("div", { style: "display:contents" });
  const pauseBtn = h("button", { type: "button" }, "Pause queue");
  let paused = false, tasks = [], refresh;
  pauseBtn.addEventListener("click", act(async () => { await api("/queue", { method: "POST", body: { paused: !paused } }); await refresh(); }));

  const formBox = h("details", { class: "card" }, h("summary", null, "New task"));
  let built = false, depsBox = null;
  formBox.addEventListener("toggle", () => { if (formBox.open && !built) { built = true; depsBox = h("div", { class: "fields" }); taskForm(formBox, depsBox, () => tasks, () => refresh()); } });

  refresh = async () => {
    const data = await api("/tasks");
    tasks = data.tasks;
    paused = data.paused;
    pauseBtn.textContent = paused ? "Resume queue" : "Pause queue";
    clear(banner, data.block ? h("div", { class: "banner" }, data.block) : null);
    if (depsBox) fillDeps(depsBox, tasks);
    if (!tasks.length) { clear(list, h("div", { class: "card muted" }, "No tasks yet.")); return; }
    clear(list, tasks.map((t) => h("div", { class: "card" },
      h("div", { class: "row between" }, h("strong", { class: "break grow" }, "#" + t.id + " " + t.title), pill(t.view, TASK_KIND[t.view])),
      h("div", { class: "small muted break" }, t.repo + " · " + (t.head_sha ? t.branch + " @ " + t.head_sha.slice(0, 10) : "from " + t.base_branch)),
      t.deps.length ? h("div", { class: "small muted" }, "Depends on " + t.deps.map((d) => "#" + d).join(", ")) : null,
      t.note ? h("div", { class: "small" }, t.note) : null,
      t.error ? h("div", { class: "small break" }, t.error) : null,
      h("div", { class: "row" }, h("span", { class: "small muted grow" }, "Attempt " + t.attempts + " of " + t.max_attempts),
        t.status === "failed" || t.status === "no_changes" ? h("button", { type: "button", onclick: act(async () => { await api("/tasks/" + t.id + "/retry", { method: "POST" }); await refresh(); }) }, "Retry") : null,
        t.status !== "running" ? armed("Delete", "Tap again", async () => { await api("/tasks/" + t.id, { method: "DELETE" }); await refresh(); }) : null))));
  };
  return { el: h("div", { style: "display:contents" }, h("div", { class: "row between" }, h("h2", null, "Queue"), pauseBtn), banner, list, formBox), refresh };
}

function fillDeps(box, tasks) {
  const chosen = new Set([...box.querySelectorAll("input:checked")].map((i) => i.value));
  clear(box, tasks.length ? tasks.map((t) => h("label", { class: "check small" },
    h("input", { type: "checkbox", value: String(t.id), checked: chosen.has(String(t.id)) }), "#" + t.id + " " + t.title)) : h("span", { class: "hint" }, "No other tasks yet."));
}

function taskForm(parent, depsBox, getTasks, onDone) {
  const title = h("input", { name: "title", placeholder: "Optional: taken from the prompt" });
  const repo = h("input", { name: "repo", type: "url", required: true, placeholder: "https://github.com/you/repo", autocapitalize: "off", spellcheck: "false" });
  const base = h("input", { name: "base", value: "main", autocapitalize: "off" });
  const prompt = h("textarea", { name: "prompt", rows: 4, required: true });
  const priority = h("input", { type: "number", value: "0", inputmode: "numeric" });
  const cli = select("cli", [["", "Any"], ...Object.entries(CLI_NAMES)], "");
  const preset = h("select", null, h("option", { value: "" }, "Any"));
  const git = h("select", null, h("option", { value: "" }, "None (public repo)"));
  fillDeps(depsBox, getTasks());
  (async () => {
    try {
      const [ps, cs] = await Promise.all([api("/presets"), api("/credentials")]);
      preset.append(...ps.filter((p) => p.cli).map((p) => h("option", { value: p.key }, p.label)));
      git.append(...cs.filter((c) => c.preset === "git").map((c) => h("option", { value: String(c.id) }, c.name)));
    } catch (e) { report(e); }
  })();
  const form = h("form", { style: "display:flex;flex-direction:column;gap:10px", onsubmit: (e) => {
    e.preventDefault();
    act(async () => {
      await api("/tasks", { method: "POST", body: {
        title: title.value, repo: repo.value, base_branch: base.value, prompt: prompt.value, priority: Number(priority.value) || 0,
        cli: cli.value, preset: preset.value, git_credential_id: Number(git.value) || 0,
        deps: [...depsBox.querySelectorAll("input:checked")].map((i) => Number(i.value)),
      } });
      title.value = ""; prompt.value = "";
      toast("Task queued");
      await onDone();
      fillDeps(depsBox, getTasks());
    })();
  } },
    field("Prompt", prompt),
    h("div", { class: "fields" }, field("Repository", repo), field("Base branch", base), field("Title", title), field("Git token", git, "Needed to push. Use a fine-grained token for one repo."),
      field("Priority", priority), field("CLI", cli), field("Provider", preset)),
    h("div", null, h("div", { class: "small", style: "margin-bottom:4px" }, "Depends on"), depsBox),
    h("div", null, h("button", { class: "primary", type: "submit" }, "Add to queue")));
  parent.append(form);
}
