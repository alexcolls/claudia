package farm

import (
	"context"
	"testing"

	"github.com/alexcolls/claudia/internal/adapter"
	"github.com/alexcolls/claudia/internal/docker"
	"github.com/alexcolls/claudia/internal/store"
)

func testFarm(t *testing.T) (*Farm, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := New(Config{DataDir: dir, MCPURL: "http://x/mcp"}, st, &docker.Agents{Image: "test"})
	f.minFree = 0 // don't depend on this machine's free disk space
	return f, st
}

func addCredential(t *testing.T, st *store.Store, preset, name string) int64 {
	t.Helper()
	id, err := st.AddCredential(preset, preset, store.Bundle{Env: map[string]string{name: "k"}})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func addAgent(t *testing.T, st *store.Store, ag store.Agent) store.Agent {
	t.Helper()
	if err := st.CreateAgent(&ag); err != nil {
		t.Fatal(err)
	}
	return ag
}

func addTask(t *testing.T, st *store.Store, title string) store.Task {
	t.Helper()
	task := store.Task{Title: title, Repo: "https://github.com/a/b", Prompt: "do " + title}
	if err := st.CreateTask(&task); err != nil {
		t.Fatal(err)
	}
	return task
}

func getTask(t *testing.T, st *store.Store, id int64) store.Task {
	t.Helper()
	tasks, err := st.Tasks()
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		if task.ID == id {
			return task
		}
	}
	t.Fatalf("no task %d", id)
	return store.Task{}
}

func TestRecover(t *testing.T) {
	f, st := testFarm(t)
	ag := addAgent(t, st, store.Agent{Name: "a", CLI: "claude", Mode: adapter.ModeFull})
	task := addTask(t, st, "t")
	if err := st.StartTask(task.ID, ag.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddApproval(ag.ID, "Bash", "{}"); err != nil {
		t.Fatal(err)
	}
	if err := f.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := getTask(t, st, task.ID); got.Status != store.TaskQueued || got.Attempts != 0 {
		t.Errorf("task after restart: %s attempts=%d", got.Status, got.Attempts)
	}
	if n, err := st.PendingApprovals(ag.ID); n != 0 || err != nil {
		t.Errorf("pending approvals must expire on restart: %d %v", n, err)
	}
}
