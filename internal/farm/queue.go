package farm

import (
	"context"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/alexcolls/claudia/internal/store"
)

// minFreeBytes is the disk space below which dispatch stops. Agents filling a disk
// would take the database down with them.
const minFreeBytes = 2 << 30

// Kick asks the scheduler to look at the queue soon.
func (f *Farm) Kick() {
	select {
	case f.wake <- struct{}{}:
	default: // it's already going to
	}
}

// RunQueue hands out tasks until ctx is done.
func (f *Farm) RunQueue(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	f.Kick()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.wake:
		case <-tick.C:
		}
		f.schedule()
	}
}

// QueuePaused says whether the owner paused the queue.
func (f *Farm) QueuePaused() bool { return f.store.Setting(store.SettingQueuePaused) == "1" }

// DispatchBlock says why nothing new can start from the queue, if anything stops it.
func (f *Farm) DispatchBlock() string {
	if f.QueuePaused() {
		return "The queue is paused"
	}
	if why := f.budgetBlock(); why != "" {
		return why
	}
	if free, _, err := f.Disk(); err == nil && free < f.minFree {
		return fmt.Sprintf("Low disk space (%.1f GB free)", float64(free)/(1<<30))
	}
	return ""
}

// Tasks lists every task, saying so when a ready one has nobody who could ever take it.
func (f *Farm) Tasks() ([]store.Task, error) {
	tasks, err := f.store.Tasks()
	if err != nil {
		return nil, err
	}
	agents, err := f.store.Agents()
	if err != nil {
		return nil, err
	}
	for i, t := range tasks {
		if t.View != store.TaskQueued {
			continue
		}
		if !slices.ContainsFunc(agents, func(ag store.Agent) bool { return eligible(ag, t) }) {
			tasks[i].Note = "No eligible agent"
		}
	}
	return tasks, nil
}

// schedule starts every ready task it has an agent for.
func (f *Farm) schedule() {
	if f.DispatchBlock() != "" {
		return
	}
	tasks, err := f.store.ReadyTasks()
	if err != nil {
		log.Printf("queue: %v", err)
		return
	}
	if len(tasks) == 0 {
		return
	}
	agents, err := f.store.Agents()
	if err != nil {
		log.Printf("queue: %v", err)
		return
	}
	for _, t := range tasks {
		ag, ok := pickAgent(t, agents, f.IsRunning)
		if !ok {
			continue
		}
		if err := f.dispatch(t, ag); err != nil {
			log.Printf("task %d: %v", t.ID, err)
		}
	}
}

// dispatch starts a task on an agent, or records why the agent can't start.
func (f *Farm) dispatch(t store.Task, ag store.Agent) error {
	if why := f.agentBlock(ag); why != "" {
		return f.store.SetTaskError(t.ID, why)
	}
	s, err := f.reserve(ag.ID)
	if err != nil {
		return nil // a chat message got there first
	}
	if err := f.store.StartTask(t.ID, ag.ID); err != nil {
		f.release(s)
		return err
	}
	go f.runTask(t, ag, s)
	return nil
}

// eligible says whether an agent could ever take a task, busy or not.
func eligible(ag store.Agent, t store.Task) bool {
	return ag.AcceptsQueue && ag.PauseReason == "" &&
		(t.CLI == "" || t.CLI == ag.CLI) && (t.Preset == "" || t.Preset == ag.Preset)
}

// pickAgent chooses an idle agent for a task. A task with work on an agent's
// volume waits for that agent, unless it can no longer take the task. Other
// agents then start from what was pushed.
func pickAgent(t store.Task, agents []store.Agent, busy func(int64) bool) (store.Agent, bool) {
	if t.AgentID != 0 {
		for _, ag := range agents {
			if ag.ID == t.AgentID && eligible(ag, t) {
				return ag, !busy(ag.ID)
			}
		}
	}
	for _, ag := range agents {
		if eligible(ag, t) && !busy(ag.ID) {
			return ag, true
		}
	}
	return store.Agent{}, false
}
