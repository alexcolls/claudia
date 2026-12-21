package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/alexcolls/claudia/internal/adapter"
)

// Task statuses. A queued task with an unfinished dependency reports "waiting",
// or "blocked" when the dependency failed. Those two are derived, never stored.
const (
	TaskQueued    = "queued"
	TaskRunning   = "running"
	TaskDone      = "done"
	TaskFailed    = "failed"
	TaskNoChanges = "no_changes" // the agent finished but committed nothing

	viewWaiting = "waiting"
	viewBlocked = "blocked"
)

// Task is a piece of work for the queue. It ends as a pushed git branch.
type Task struct {
	ID              int64   `json:"id"`
	Title           string  `json:"title"`
	Repo            string  `json:"repo"`
	BaseBranch      string  `json:"base_branch"`
	Prompt          string  `json:"prompt"`
	Priority        int     `json:"priority"`
	CLI             string  `json:"cli"`
	Preset          string  `json:"preset"`
	GitCredentialID int64   `json:"git_credential_id"`
	Status          string  `json:"status"`
	AgentID         int64   `json:"agent_id"`
	Attempts        int     `json:"attempts"`
	MaxAttempts     int     `json:"max_attempts"`
	Session         string  `json:"session"`
	StartSHA        string  `json:"start_sha"`
	HeadSHA         string  `json:"head_sha"`
	Error           string  `json:"error"`
	CreatedAt       int64   `json:"created_at"`
	UpdatedAt       int64   `json:"updated_at"`
	Deps            []int64 `json:"deps"`
	View            string  `json:"view"` // status as the owner should read it
	Note            string  `json:"note,omitempty"`
	Branch          string  `json:"branch"`
}

const taskCols = `id,title,repo,base_branch,prompt,priority,cli,preset,COALESCE(git_credential_id,0),status,COALESCE(agent_id,0),
	attempts,max_attempts,session,start_sha,head_sha,error,created_at,updated_at`

func scanTask(row scanner) (Task, error) {
	var t Task
	err := row.Scan(&t.ID, &t.Title, &t.Repo, &t.BaseBranch, &t.Prompt, &t.Priority, &t.CLI, &t.Preset, &t.GitCredentialID, &t.Status,
		&t.AgentID, &t.Attempts, &t.MaxAttempts, &t.Session, &t.StartSHA, &t.HeadSHA, &t.Error, &t.CreatedAt, &t.UpdatedAt)
	t.Branch = TaskBranch(t.ID)
	return t, err
}

// TaskBranch is the git branch a task's work ends up on.
func TaskBranch(id int64) string { return "claudia/task-" + strconv.FormatInt(id, 10) }

// Tasks lists every task with its dependencies and derived view, in queue order.
func (s *Store) Tasks() ([]Task, error) {
	tasks, err := collect(s.db, scanTask, `SELECT `+taskCols+` FROM tasks ORDER BY priority DESC, id`)
	if err != nil {
		return nil, err
	}
	type edge struct{ task, dep int64 }
	edges, err := collect(s.db, func(row scanner) (e edge, err error) {
		err = row.Scan(&e.task, &e.dep)
		return e, err
	}, `SELECT task_id,dep_id FROM task_deps`)
	if err != nil {
		return nil, err
	}
	deps, status := map[int64][]int64{}, map[int64]string{}
	for _, e := range edges {
		deps[e.task] = append(deps[e.task], e.dep)
	}
	for _, t := range tasks {
		status[t.ID] = t.Status
	}
	for i := range tasks {
		t := &tasks[i]
		t.Deps = append([]int64{}, deps[t.ID]...) // never nil, so the API sends []
		t.View = taskView(t.Status, t.Deps, status)
	}
	return tasks, nil
}

// taskView derives what a queued task is really doing from its dependencies.
func taskView(s string, deps []int64, status map[int64]string) string {
	if s != TaskQueued {
		return s
	}
	view := s
	for _, d := range deps {
		switch status[d] {
		case TaskDone:
		case TaskFailed, TaskNoChanges:
			return viewBlocked // waits until the dependency is retried
		default:
			view = viewWaiting
		}
	}
	return view
}

// ReadyTasks returns queued tasks whose dependencies are all done, best first.
func (s *Store) ReadyTasks() ([]Task, error) {
	return collect(s.db, scanTask, `SELECT `+taskCols+` FROM tasks t WHERE status=? AND NOT EXISTS (
		SELECT 1 FROM task_deps d JOIN tasks p ON p.id=d.dep_id WHERE d.task_id=t.id AND p.status!=?)
		ORDER BY priority DESC, id`, TaskQueued, TaskDone)
}

// DepCommit is the finished work of a task another one depends on.
type DepCommit struct {
	TaskID int64
	SHA    string
}

// DepCommits returns what a task's dependencies in the same repository produced.
func (s *Store) DepCommits(t Task) ([]DepCommit, error) {
	return collect(s.db, func(row scanner) (c DepCommit, err error) {
		err = row.Scan(&c.TaskID, &c.SHA)
		return c, err
	}, `SELECT p.id,p.head_sha FROM task_deps d JOIN tasks p ON p.id=d.dep_id
		WHERE d.task_id=? AND p.repo=? AND p.head_sha!='' ORDER BY p.id`, t.ID, t.Repo)
}

// CreateTask validates and stores a task. Dependencies must already exist, which
// is what makes cycles impossible.
func (s *Store) CreateTask(t *Task) error {
	t.Title, t.Prompt = strings.TrimSpace(t.Title), strings.TrimSpace(t.Prompt)
	if t.Prompt == "" {
		return errors.New("a prompt is required")
	}
	if t.Title == "" {
		t.Title = FirstLine(t.Prompt)
	}
	if t.BaseBranch == "" {
		t.BaseBranch = "main"
	}
	if err := validateRepo(t.Repo, t.BaseBranch); err != nil {
		return err
	}
	if t.CLI != "" {
		if _, ok := adapter.For(t.CLI); !ok {
			return fmt.Errorf("unknown CLI %q", t.CLI)
		}
	}
	if t.Preset != "" {
		if _, ok := PresetByKey(t.Preset); !ok {
			return fmt.Errorf("unknown provider %q", t.Preset)
		}
	}
	for _, d := range t.Deps {
		var one int
		if err := s.db.QueryRow(`SELECT 1 FROM tasks WHERE id=?`, d).Scan(&one); err != nil {
			return fmt.Errorf("dependency %d doesn't exist", d)
		}
	}
	if t.MaxAttempts <= 0 {
		t.MaxAttempts = 2
	}
	if t.GitCredentialID != 0 {
		if preset, err := s.credentialPreset(t.GitCredentialID); err != nil || preset != PresetGit {
			return errors.New("the git credential must be a git token")
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // does nothing after a commit
	res, err := tx.Exec(`INSERT INTO tasks(title,repo,base_branch,prompt,priority,cli,preset,git_credential_id,max_attempts,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, t.Title, t.Repo, t.BaseBranch, t.Prompt, t.Priority, t.CLI, t.Preset, nullID(t.GitCredentialID), t.MaxAttempts, now(), now())
	if err != nil {
		return err
	}
	if t.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	for _, d := range t.Deps {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO task_deps(task_id,dep_id) VALUES(?,?)`, t.ID, d); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FirstLine returns the start of a text, short enough for a title.
func FirstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

var branchRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

// validateRepo is a trust boundary: the URL reaches git, which would otherwise
// run a command for ext:: and friends. Only plain http(s) is allowed.
func validateRepo(repo, base string) error {
	u, err := url.Parse(repo)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return errors.New("the repository must be an http(s) URL with no credentials in it; add the token as a git credential")
	}
	if strings.ContainsAny(repo, " \t\n") {
		return errors.New("the repository URL can't contain spaces")
	}
	if !branchRe.MatchString(base) || strings.Contains(base, "..") {
		return errors.New("that base branch name isn't valid")
	}
	return nil
}

// StartTask gives a task to an agent and counts the attempt.
func (s *Store) StartTask(id, agentID int64) error {
	_, err := s.db.Exec(`UPDATE tasks SET status=?,agent_id=?,attempts=attempts+1,error='',updated_at=? WHERE id=?`, TaskRunning, agentID, now(), id)
	return err
}

// FinishTask ends an attempt. refund gives the attempt back.
func (s *Store) FinishTask(id int64, status, reason string, refund bool) error {
	_, err := s.db.Exec(`UPDATE tasks SET status=?,error=?,updated_at=?,attempts=attempts-? WHERE id=?`, status, reason, now(), refund, id)
	return err
}

// SetTaskError says why a task can't start yet.
func (s *Store) SetTaskError(id int64, reason string) error {
	_, err := s.db.Exec(`UPDATE tasks SET error=?,updated_at=? WHERE id=?`, reason, now(), id)
	return err
}

// SetTaskSession records the CLI session a retry resumes.
func (s *Store) SetTaskSession(id int64, session string) error {
	_, err := s.db.Exec(`UPDATE tasks SET session=? WHERE id=?`, session, id)
	return err
}

// SetTaskStart records the commit a task's branch started from.
func (s *Store) SetTaskStart(id int64, sha string) error {
	_, err := s.db.Exec(`UPDATE tasks SET start_sha=? WHERE id=?`, sha, id)
	return err
}

// SetTaskHead records the commit a task pushed.
func (s *Store) SetTaskHead(id int64, sha string) error {
	_, err := s.db.Exec(`UPDATE tasks SET head_sha=? WHERE id=?`, sha, id)
	return err
}

// RetryTask gives a failed or no-changes task another go. Tasks blocked on it
// then run in turn, once it's done.
func (s *Store) RetryTask(id int64) error {
	res, err := s.db.Exec(`UPDATE tasks SET status=?,attempts=0,error='',updated_at=? WHERE id=? AND status IN (?,?)`, TaskQueued, now(), id, TaskFailed, TaskNoChanges)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.New("only failed or no-changes tasks can be retried")
	}
	return nil
}

// DeleteTask refuses tasks that are running or that others depend on.
func (s *Store) DeleteTask(id int64) error {
	var status string
	if err := s.db.QueryRow(`SELECT status FROM tasks WHERE id=?`, id).Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("no such task")
		}
		return err
	}
	if status == TaskRunning {
		return errors.New("stop the agent running this task first")
	}
	var dep int
	if s.db.QueryRow(`SELECT 1 FROM task_deps WHERE dep_id=? LIMIT 1`, id).Scan(&dep) == nil {
		return errors.New("other tasks depend on this one")
	}
	if _, err := s.db.Exec(`DELETE FROM task_deps WHERE task_id=?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM tasks WHERE id=?`, id)
	return err
}
