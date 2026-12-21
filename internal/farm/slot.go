package farm

import (
	"context"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/alexcolls/claudia/internal/docker"
)

// stopGrace is how long a run gets from SIGINT to SIGTERM, and from SIGTERM to a restart.
const stopGrace = 30 * time.Second

// slot is an agent's place while it's busy. It's held from before a task's
// git checkout until after its push, so a chat message can't slip in between.
type slot struct {
	agentID int64
	done    chan struct{} // closed on release

	mu     sync.Mutex
	stop   string // why it's being stopped, once it is
	active bool   // a CLI process is running, so there's something to signal
}

func (s *slot) stopReason() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stop
}

// setActive says whether a CLI is running, and returns the reason to stop it, if any.
func (s *slot) setActive(active bool) (stop string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active = active
	return s.stop
}

func (s *slot) isActive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

// reserve takes the agent's slot, or fails with ErrBusy.
func (f *Farm) reserve(agentID int64) (*slot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, busy := f.slots[agentID]; busy {
		return nil, ErrBusy
	}
	s := &slot{agentID: agentID, done: make(chan struct{})}
	f.slots[agentID] = s
	f.publishState(agentID)
	return s, nil
}

func (f *Farm) release(s *slot) {
	f.mu.Lock()
	delete(f.slots, s.agentID)
	f.mu.Unlock()
	close(s.done)
	f.publishState(s.agentID)
	f.Kick()
}

// IsRunning says whether an agent is busy.
func (f *Farm) IsRunning(agentID int64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, busy := f.slots[agentID]
	return busy
}

func (f *Farm) runningAgents() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Collect(maps.Keys(f.slots))
}

// Stop asks an agent's run to end, giving a run status as the reason. It returns false if
// the agent isn't running.
func (f *Farm) Stop(agentID int64, reason string) bool {
	f.mu.Lock()
	s := f.slots[agentID]
	f.mu.Unlock()
	if s == nil {
		return false
	}
	s.mu.Lock()
	first, active := s.stop == "", s.active
	if first {
		s.stop = reason
	}
	s.mu.Unlock()
	if first && active { // otherwise a checkout or push in progress checks the reason itself
		go s.terminate()
	}
	return true
}

// StopAll asks every run to end.
func (f *Farm) StopAll(reason string) {
	for _, id := range f.runningAgents() {
		f.Stop(id, reason)
	}
}

// terminate ends the CLI: SIGINT, then SIGTERM, then restarting the container. SIGINT
// comes first because Claude Code then reports a result, which SIGTERM doesn't.
func (s *slot) terminate() {
	for _, signal := range []string{"INT", "TERM"} {
		s.signal(signal)
		select {
		case <-s.done:
			return
		case <-time.After(stopGrace):
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := docker.Restart(ctx, s.agentID); err != nil {
		log.Printf("agent %d: restart: %v", s.agentID, err)
	}
}

func (s *slot) signal(name string) {
	if err := docker.Signal(s.agentID, name); err != nil {
		log.Printf("agent %d: SIG%s: %v", s.agentID, name, err)
	}
}
