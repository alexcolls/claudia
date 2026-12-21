package farm

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexcolls/claudia/internal/adapter"
	"github.com/alexcolls/claudia/internal/store"
)

func TestPickAgent(t *testing.T) {
	busy := func(id int64) map[int64]bool { return map[int64]bool{id: true} }
	agents := []store.Agent{
		{ID: 1, CLI: "claude", Preset: "anthropic", AcceptsQueue: true},
		{ID: 2, CLI: "codex", Preset: "openai", AcceptsQueue: true},
		{ID: 3, CLI: "claude", Preset: "bedrock", AcceptsQueue: false},
		{ID: 4, CLI: "claude", Preset: "vertex", AcceptsQueue: true, PauseReason: "billing"},
	}
	cases := []struct {
		name string
		t    store.Task
		want int64
		busy map[int64]bool
	}{
		{"first idle", store.Task{}, 1, nil},
		{"CLI filter", store.Task{CLI: "codex"}, 2, nil},
		{"provider filter", store.Task{Preset: "anthropic"}, 1, nil},
		{"out of the queue", store.Task{Preset: "bedrock"}, 0, nil},
		{"paused", store.Task{Preset: "vertex"}, 0, nil},
		{"next idle", store.Task{}, 2, busy(1)},
		{"keeps its agent", store.Task{AgentID: 2}, 2, nil},
		{"waits for its busy agent", store.Task{AgentID: 2}, 0, busy(2)},
		{"moves on if its agent is gone", store.Task{AgentID: 99}, 1, nil},
		{"moves on if its agent is paused", store.Task{AgentID: 4}, 1, nil},
	}
	for _, c := range cases {
		got, ok := pickAgent(c.t, agents, func(id int64) bool { return c.busy[id] })
		if c.want == 0 && ok {
			t.Errorf("%s: should pick nobody, got %d", c.name, got.ID)
		}
		if c.want != 0 && (!ok || got.ID != c.want) {
			t.Errorf("%s: want %d, got %d (%v)", c.name, c.want, got.ID, ok)
		}
	}
}

func TestTaskAfterRun(t *testing.T) {
	first := store.Task{Attempts: 1, MaxAttempts: 2}
	last := store.Task{Attempts: 2, MaxAttempts: 2}
	cases := []struct {
		name   string
		t      store.Task
		o      outcome
		status string
		refund bool
	}{
		{"retries", first, outcome{status: store.RunFailed}, store.TaskQueued, false},
		{"gives up", last, outcome{status: store.RunFailed}, store.TaskFailed, false},
		{"auth failure keeps its retry", last, outcome{status: store.RunFailed, pause: "authentication failed"}, store.TaskQueued, true},
		{"budget stop keeps its retry", last, outcome{status: store.RunBudgetStopped}, store.TaskQueued, true},
		{"owner's stop sticks", first, outcome{status: store.RunStopped}, store.TaskFailed, false},
		{"per-run cap sticks", first, outcome{status: store.RunBudgetStopped, perRunCap: true}, store.TaskFailed, false},
		{"timeout retries", first, outcome{status: store.RunTimedOut}, store.TaskQueued, false},
	}
	for _, c := range cases {
		s, _, r := taskAfterRun(c.t, c.o)
		if s != c.status || r != c.refund {
			t.Errorf("%s: got %s refund=%v", c.name, s, r)
		}
	}
}

func TestTaskPrompt(t *testing.T) {
	task := store.Task{Prompt: "fix it", Error: "boom\nmore"}
	p := taskPrompt(task, "/d", "b", []string{"abc (branch x)"}, true)
	for _, want := range []string{"CLAUDE.md", "Don't push", "/d", "abc (branch x)", "fix it", "boom"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "more") {
		t.Error("only the first line of the last error belongs in the prompt")
	}
}

// A task that hits its agent's per-run cap must not restart by itself. No budget
// period ever clears that cap, so each restart would spend it again.
func TestPerRunCapDoesNotRestart(t *testing.T) {
	f, st := testFarm(t)
	// A fake docker: containers look healthy and each CLI run replays a real budget stop.
	dir := t.TempDir()
	fixture, err := filepath.Abs("../adapter/testdata/claude_budget.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	runs := filepath.Join(dir, "runs")
	script := fmt.Sprintf(`#!/bin/sh
case "$*" in
  "image inspect"*) echo sha ;;
  "inspect"*) echo "true sha" ;;
  *" claude -p "*) echo run >>%q; cat %q ;;
esac
`, runs, fixture)
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ag := addAgent(t, st, store.Agent{Name: "capped", CLI: "claude", Mode: adapter.ModeFull, AcceptsQueue: true, MaxRunUSD: 1,
		CredentialID: addCredential(t, st, "anthropic", "ANTHROPIC_API_KEY")})
	task := addTask(t, st, "capped")

	for range 3 { // the scheduler looks again every time a run ends
		f.schedule()
		for f.IsRunning(ag.ID) {
			time.Sleep(5 * time.Millisecond)
		}
	}

	b, err := os.ReadFile(runs)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), "run"); n != 1 {
		t.Errorf("the CLI ran %d times, want 1", n)
	}
	if got := getTask(t, st, task.ID); got.Status != store.TaskFailed {
		t.Errorf("task is %q, want %q so the owner decides", got.Status, store.TaskFailed)
	}
}
