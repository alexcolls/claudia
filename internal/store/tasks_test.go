package store

import "testing"

func TestValidateRepo(t *testing.T) {
	for _, bad := range []string{"ext::sh -c id", "file:///etc", "git@github.com:a/b.git", "-upload-pack=x", "https://user:pw@github.com/a/b", "https://a b/c", ""} {
		if validateRepo(bad, "main") == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
	for _, bad := range []string{"-x", "a..b", "a b", ""} {
		if validateRepo("https://github.com/a/b", bad) == nil {
			t.Errorf("branch %q should be rejected", bad)
		}
	}
	if err := validateRepo("https://github.com/a/b.git", "release/1.2"); err != nil {
		t.Error(err)
	}
}

func addTask(t *testing.T, s *Store, title string, deps ...int64) Task {
	t.Helper()
	task := Task{Title: title, Repo: "https://github.com/a/b", Prompt: "do " + title, Deps: deps}
	if err := s.CreateTask(&task); err != nil {
		t.Fatal(err)
	}
	return task
}

func setStatus(t *testing.T, s *Store, id int64, status string) {
	t.Helper()
	if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, status, id); err != nil {
		t.Fatal(err)
	}
}

func readyIDs(t *testing.T, s *Store) map[int64]bool {
	t.Helper()
	list, err := s.ReadyTasks()
	if err != nil {
		t.Fatal(err)
	}
	m := map[int64]bool{}
	for _, x := range list {
		m[x.ID] = true
	}
	return m
}

func views(t *testing.T, s *Store) map[int64]string {
	t.Helper()
	list, err := s.Tasks()
	if err != nil {
		t.Fatal(err)
	}
	m := map[int64]string{}
	for _, x := range list {
		m[x.ID] = x.View
	}
	return m
}

func TestQueueDependencies(t *testing.T) {
	s := testStore(t)
	x := addTask(t, s, "a")
	y := addTask(t, s, "b")
	z := addTask(t, s, "c", x.ID, y.ID)
	if r := readyIDs(t, s); !r[x.ID] || !r[y.ID] || r[z.ID] {
		t.Errorf("only the roots are ready: %v", r)
	}
	if views(t, s)[z.ID] != "waiting" {
		t.Error("c should be waiting")
	}
	setStatus(t, s, x.ID, TaskDone)
	if readyIDs(t, s)[z.ID] {
		t.Error("c still needs b")
	}
	setStatus(t, s, y.ID, TaskFailed)
	if v := views(t, s)[z.ID]; v != "blocked" {
		t.Errorf("a failed dependency should block c, got %s", v)
	}
	if readyIDs(t, s)[z.ID] {
		t.Error("a blocked task must not run")
	}
	// no_changes blocks too: nothing was produced to build on.
	setStatus(t, s, y.ID, TaskNoChanges)
	if v := views(t, s)[z.ID]; v != "blocked" {
		t.Errorf("no_changes should block c, got %s", v)
	}
	if err := s.RetryTask(y.ID); err != nil {
		t.Fatal(err)
	}
	if v := views(t, s)[z.ID]; v != "waiting" {
		t.Errorf("after a retry c waits again, got %s", v)
	}
	setStatus(t, s, y.ID, TaskDone)
	if !readyIDs(t, s)[z.ID] {
		t.Error("c should be ready")
	}
	if err := s.RetryTask(z.ID); err == nil {
		t.Error("a queued task can't be retried")
	}
	if err := s.DeleteTask(x.ID); err == nil {
		t.Error("can't delete a task others depend on")
	}
	bad := Task{Repo: "https://github.com/a/b", Prompt: "p", Deps: []int64{999}}
	if err := s.CreateTask(&bad); err == nil {
		t.Error("a missing dependency must be rejected")
	}
	setStatus(t, s, z.ID, TaskRunning)
	if err := s.DeleteTask(z.ID); err == nil {
		t.Error("can't delete a running task")
	}
}
