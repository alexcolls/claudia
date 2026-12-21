package store

import (
	"encoding/json"

	"github.com/alexcolls/claudia/internal/adapter"
	"github.com/alexcolls/claudia/internal/cost"
)

// Run statuses.
const (
	RunRunning       = "running"
	RunSucceeded     = "succeeded"
	RunFailed        = "failed"
	RunTimedOut      = "timed_out"
	RunStopped       = "stopped"        // the owner stopped it
	RunBudgetStopped = "budget_stopped" // a budget cap stopped it
	RunInterrupted   = "interrupted"    // the control plane restarted mid-run
)

// RunResult is everything recorded about a finished run.
type RunResult struct {
	Session    string
	Status     string
	Error      string
	Cost       cost.Settled
	Turns      int
	APIMS      int64
	Retries    int
	ToolCalls  int
	Denials    int
	ExitCode   int
	StderrTail string
}

// StartRun records a new run and returns its ID. The agent's name and provider are copied,
// so cost history stays readable after the agent is deleted.
func (s *Store) StartRun(ag Agent, taskID int64) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO runs(agent_id,agent_name,preset,task_id,started_at) VALUES(?,?,?,?,?)`, ag.ID, ag.Name, ag.Preset, nullID(taskID), now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// FailRun ends a run whose CLI never started.
func (s *Store) FailRun(id int64, reason string) error {
	_, err := s.db.Exec(`UPDATE runs SET status=?,error=?,ended_at=? WHERE id=?`, RunFailed, reason, now(), id)
	return err
}

// SaveLiveUsage keeps the running token count, so a control plane restart can still
// account for a run that never reports a result.
func (s *Store) SaveLiveUsage(id int64, live adapter.Usage, prices cost.Table, subscription bool) error {
	usd := prices.Estimate(live)
	if subscription {
		usd = 0
	}
	t := live.Sum()
	if _, err := s.db.Exec(`UPDATE runs SET input=?,output=?,cache_read=?,cache_write=?,usd=?,usd_state=? WHERE id=?`,
		t.Input, t.Output, t.CacheRead, t.CacheWrite, usd, cost.StateEstimated, id); err != nil {
		return err
	}
	return s.saveRunModels(id, live, prices, subscription)
}

// FinishRun records how a run ended and what it cost.
func (s *Store) FinishRun(id int64, r RunResult, prices cost.Table) error {
	t := r.Cost.Usage.Sum()
	if _, err := s.db.Exec(`UPDATE runs SET session=?,status=?,error=?,usd=?,usd_state=?,input=?,output=?,cache_read=?,cache_write=?,
		turns=?,api_ms=?,retries=?,tool_calls=?,denials=?,exit_code=?,stderr_tail=?,ended_at=? WHERE id=?`,
		r.Session, r.Status, r.Error, r.Cost.USD, r.Cost.State, t.Input, t.Output, t.CacheRead, t.CacheWrite,
		r.Turns, r.APIMS, r.Retries, r.ToolCalls, r.Denials, r.ExitCode, r.StderrTail, now(), id); err != nil {
		return err
	}
	return s.saveRunModels(id, r.Cost.Usage, prices, r.Cost.State == cost.StateSubscription)
}

func (s *Store) saveRunModels(runID int64, u adapter.Usage, prices cost.Table, subscription bool) error {
	if _, err := s.db.Exec(`DELETE FROM run_models WHERE run_id=?`, runID); err != nil {
		return err
	}
	for model, t := range u {
		usd := prices.Model(model, t)
		if subscription {
			usd = 0
		}
		if _, err := s.db.Exec(`INSERT INTO run_models(run_id,model,input,output,cache_read,cache_write,usd) VALUES(?,?,?,?,?,?,?)`,
			runID, model, t.Input, t.Output, t.CacheRead, t.CacheWrite, usd); err != nil {
			return err
		}
	}
	return nil
}

// InterruptRuns closes everything a restart cut off, and returns the agents that were
// running. Usage saved during a run stays, flagged as an estimate. Tasks go back in the
// queue without using up a retry.
func (s *Store) InterruptRuns() ([]int64, error) {
	const reason = "The control plane restarted"
	agents, err := collect(s.db, scanID, `SELECT DISTINCT agent_id FROM runs WHERE status=?`, RunRunning)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(`UPDATE runs SET status=?,error=?,usd_state=?,ended_at=? WHERE status=?`,
		RunInterrupted, reason+" during this run", cost.StateEstimated, now(), RunRunning); err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(`UPDATE tasks SET status=?,attempts=MAX(attempts-1,0),updated_at=? WHERE status=?`, TaskQueued, now(), TaskRunning); err != nil {
		return nil, err
	}
	_, err = s.db.Exec(`UPDATE approvals SET status=?,message=?,decided_at=? WHERE status=?`, ApprovalExpired, reason, now(), ApprovalPending)
	return agents, err
}

func scanID(row scanner) (int64, error) {
	var id int64
	err := row.Scan(&id)
	return id, err
}

// SpentSince sums finished and in-flight spend, for one agent or for all with ID 0.
// Subscription runs have USD 0.
func (s *Store) SpentSince(since, agentID int64) (float64, error) {
	var usd float64
	err := s.db.QueryRow(`SELECT COALESCE(SUM(usd),0) FROM runs WHERE started_at>=? AND (agent_id=? OR ?=0)`, since, agentID, agentID).Scan(&usd)
	return usd, err
}

// Marks returns a session's high-water marks, see adapter.AdvanceMarks. A new session has none.
func (s *Store) Marks(session string) adapter.Usage {
	var raw string
	m := adapter.Usage{}
	if s.db.QueryRow(`SELECT marks FROM sessions WHERE id=?`, session).Scan(&raw) != nil || json.Unmarshal([]byte(raw), &m) != nil {
		return adapter.Usage{}
	}
	return m
}

// SaveMarks saves a session's high-water marks.
func (s *Store) SaveMarks(session string, m adapter.Usage) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO sessions(id,marks) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET marks=excluded.marks`, session, string(b))
	return err
}
