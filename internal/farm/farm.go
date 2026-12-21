// Package farm runs the agents: it starts and stops their CLIs, hands them tasks from the
// queue, holds them to budgets and passes their approval requests to the owner.
package farm

import (
	"context"
	"errors"
	"log"
	"sync"
	"syscall"

	"github.com/alexcolls/claudia/internal/docker"
	"github.com/alexcolls/claudia/internal/store"
)

// ErrBusy means the agent is running, and can only do one thing at a time.
var ErrBusy = errors.New("this agent is already running")

// Config is what a farm needs to know about its surroundings.
type Config struct {
	DataDir   string // where the database is, to watch its disk
	MCPURL    string // how agents reach the approval endpoint
	PublicURL string // base URL for links in alerts, if there is one
}

// Farm is every agent and the work they share.
type Farm struct {
	cfg     Config
	store   *store.Store
	agents  *docker.Agents
	hub     hub
	wake    chan struct{} // tells the scheduler to look at the queue
	minFree uint64        // disk space below which dispatch stops

	mu      sync.Mutex // guards the fields below
	slots   map[int64]*slot
	waiting map[int64]chan Decision // approval requests, by ID
}

// New returns a farm. Nothing starts until Start.
func New(cfg Config, st *store.Store, agents *docker.Agents) *Farm {
	return &Farm{
		cfg: cfg, store: st, agents: agents,
		hub:     hub{subs: map[chan store.Message]struct{}{}},
		wake:    make(chan struct{}, 1),
		minFree: minFreeBytes,
		slots:   map[int64]*slot{},
		waiting: map[int64]chan Decision{},
	}
}

// Recover cleans up after a restart. The docker exec clients died with the last
// process, but the CLIs they started may still be running and spending, so those
// containers restart. Work on the volume is untouched, and tasks resume from the
// CLI's saved session.
func (f *Farm) Recover(ctx context.Context) error {
	agents, err := f.store.InterruptRuns()
	if err != nil {
		return err
	}
	for _, id := range agents {
		f.addError(id, 0, "The control plane restarted during this run")
		if err := docker.Restart(ctx, id); err != nil {
			log.Printf("agent %d: restart: %v", id, err)
		}
	}
	return nil
}

// PrepareContainer makes sure an agent's container is up. A busy agent's already is, and
// checking it could recreate it for a new image, which would kill the run.
func (f *Farm) PrepareContainer(ctx context.Context, agentID int64) error {
	if f.IsRunning(agentID) {
		return nil
	}
	return f.agents.Ensure(ctx, agentID)
}

// ResetSession makes an agent's next message start a new conversation.
func (f *Farm) ResetSession(agentID int64) error {
	if f.IsRunning(agentID) {
		return ErrBusy
	}
	if err := f.store.SetAgentSession(agentID, ""); err != nil {
		return err
	}
	f.addStatus(agentID, 0, "Started a new conversation")
	return nil
}

// Disk returns the free and total space where the database lives.
func (f *Farm) Disk() (free, total uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(f.cfg.DataDir, &st); err != nil {
		return 0, 0, err
	}
	return st.Bavail * uint64(st.Bsize), st.Blocks * uint64(st.Bsize), nil
}

// pauseAgent stops an agent taking work until its owner resumes it.
func (f *Farm) pauseAgent(id int64, reason string) {
	if err := f.store.SetAgentPause(id, reason); err != nil {
		log.Printf("agent %d: pausing: %v", id, err)
	}
	f.notify("Agent paused", reason, agentPath(id))
}
