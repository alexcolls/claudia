package farm

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os/exec"
	"strings"
	"time"

	"github.com/alexcolls/claudia/internal/adapter"
	"github.com/alexcolls/claudia/internal/cost"
	"github.com/alexcolls/claudia/internal/docker"
	"github.com/alexcolls/claudia/internal/store"
)

// lingerWait is how long a CLI that hangs after its result gets to exit by itself.
const lingerWait = 10 * time.Second

// job is one CLI invocation.
type job struct {
	agent   store.Agent
	prompt  string // what the CLI receives
	display string // what the feed shows
	dir     string // where it runs, created if needed
	session string // to resume, or empty for a new session
	taskID  int64  // zero for a chat message
}

// outcome is a finished run, as the queue sees it.
type outcome struct {
	runID  int64
	status string
	err    string
	pause  string // non-empty when it failed in a way only the owner can fix
	// perRunCap says the agent's per-run cap stopped it, which no budget period clears.
	perRunCap bool
}

// run is one CLI invocation in progress.
type run struct {
	job
	farm   *Farm
	slot   *slot
	id     int64
	cli    adapter.Adapter
	prices cost.Table

	// What the CLI has reported so far.
	confirmed string // the session, once the CLI names it: one that never started can't be resumed
	live      adapter.Usage
	result    *adapter.Result
	retries   int
	toolCalls int
	pause     string
}

// SendMessage starts a run for a chat message. It fails if the agent can't take one now.
func (f *Farm) SendMessage(ag store.Agent, text string) error {
	if why := f.messageBlock(ag); why != "" {
		return errors.New(why)
	}
	s, err := f.reserve(ag.ID)
	if err != nil {
		return err
	}
	go func() {
		defer f.release(s)
		if ag.Subscription() {
			if why := f.signedInCheck(ag.ID); why != "" {
				f.addError(ag.ID, 0, why)
				return
			}
		}
		f.execute(s, job{agent: ag, prompt: text, display: text, dir: docker.AgentHome + "/work/chat", session: ag.Session})
	}()
	return nil
}

// messageBlock says why an agent can't take a chat message, if anything stops it.
func (f *Farm) messageBlock(ag store.Agent) string {
	if ag.PauseReason != "" {
		return ag.PauseReason
	}
	if why := f.budgetBlock(); why != "" {
		return why
	}
	return f.agentBlock(ag)
}

// execute runs one turn and records everything about it, pausing the agent if that's what
// it takes. Holding the slot is the caller's job.
func (f *Farm) execute(s *slot, j job) outcome {
	id, err := f.store.StartRun(j.agent, j.taskID)
	if err != nil {
		return outcome{status: store.RunFailed, err: err.Error()}
	}
	f.addEvent(j.agent.ID, id, adapter.Event{Kind: adapter.KindUser, Text: j.display})

	cli, _ := adapter.For(j.agent.CLI) // checked when the agent was created
	r := &run{job: j, farm: f, slot: s, id: id, cli: cli, confirmed: j.session, live: adapter.Usage{}}
	if r.prices, err = f.store.Prices(); err != nil {
		log.Printf("run %d: reading prices: %v", id, err)
	}
	cmd, err := r.prepare(context.Background())
	if err != nil {
		return r.fail(err)
	}
	if j.agent.Mode == adapter.ModeAsk {
		done := make(chan struct{})
		defer close(done)
		go f.watchWorkTime(j.agent, done)
	}
	exitCode, stderr, err := r.wait(cmd)
	if err != nil {
		return r.fail(err)
	}
	out := r.finish(exitCode, stderr)
	if out.pause != "" {
		f.pauseAgent(j.agent.ID, out.pause+": "+out.err)
	}
	return out
}

// fail ends a run whose CLI never started.
func (r *run) fail(err error) outcome {
	r.farm.addError(r.agent.ID, r.id, err.Error())
	if serr := r.farm.store.FailRun(r.id, err.Error()); serr != nil {
		log.Printf("run %d: saving: %v", r.id, serr)
	}
	return outcome{runID: r.id, status: store.RunFailed, err: err.Error()}
}

// prepare gets the container ready and builds the command to run in it.
func (r *run) prepare(ctx context.Context) (*exec.Cmd, error) {
	ag := r.agent
	if err := r.farm.agents.Ensure(ctx, ag.ID); err != nil {
		return nil, fmt.Errorf("starting the container: %w", err)
	}
	secrets, err := r.farm.store.Bundle(ag.CredentialID)
	if err != nil {
		return nil, err
	}
	files, err := docker.WriteSecrets(ctx, ag.ID, secrets.Files)
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	maps.Copy(env, secrets.Env)
	maps.Copy(env, files)
	if _, err := docker.Output(docker.Exec(ctx, ag.ID, "", nil, "mkdir", "-p", r.dir)); err != nil {
		return nil, fmt.Errorf("creating %s: %w", r.dir, err)
	}

	spec := adapter.Spec{
		Preset: ag.Preset, Model: ag.Model, Mode: ag.Mode, AllowedTools: ag.AllowedTools, MaxUSD: ag.MaxRunUSD,
		Prompt: r.prompt, Session: r.session, Resume: r.session != "",
		MCPURL: r.farm.cfg.MCPURL, MCPToken: ag.Token,
	}
	if !spec.Resume && ag.CLI == adapter.Claude {
		spec.Session = newSessionID() // never --continue: it can pick up the wrong session
	}
	argv, stdin := r.cli.Command(spec)

	limit := time.Duration(ag.RunLimitSec) * time.Second
	if ag.Mode == adapter.ModeAsk {
		// Time spent waiting for the owner isn't the agent working, so the real
		// limit is enforced by watchWorkTime, and this is only a backstop.
		limit += approvalLimit + time.Hour
	}
	cmd := docker.Run(ctx, ag.ID, r.dir, env, limit, argv...)
	cmd.Stdin = strings.NewReader(stdin)
	return cmd, nil
}

// wait runs the CLI to its end, following its output.
func (r *run) wait(cmd *exec.Cmd) (exitCode int, stderr string, err error) {
	tail := &tailBuffer{max: 8 << 10}
	cmd.Stderr = tail
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, "", err
	}
	if err := cmd.Start(); err != nil {
		return 0, "", err
	}
	if stop := r.slot.setActive(true); stop != "" { // stopped between the reservation and now
		go func() {
			time.Sleep(time.Second) // the pid file is written as the process starts
			r.slot.signal("INT")
			select {
			case <-r.slot.done:
			case <-time.After(stopGrace):
				r.slot.signal("TERM")
			}
		}()
	}
	r.follow(stdout)
	_ = cmd.Wait() // the exit code says it all
	r.slot.setActive(false)
	return cmd.ProcessState.ExitCode(), tail.String(), nil
}

// follow reads the CLI's output until it ends.
func (r *run) follow(stdout io.Reader) {
	parser := r.cli.Parser(r.agent.Model)
	lines := newLineReader(stdout)
	for {
		line, err := lines.next()
		if len(line) > 0 {
			r.apply(parser.Parse(line))
		}
		if err != nil {
			return
		}
	}
}

// apply records what one line of output says.
func (r *run) apply(up adapter.Update) {
	if up.Session != "" && up.Session != r.confirmed {
		r.confirmed = up.Session
		r.saveSession() // at once, so a restart mid-run can still resume
	}
	for _, e := range up.Events {
		if e.Kind == adapter.KindToolCall {
			r.toolCalls++
		}
		r.farm.addEvent(r.agent.ID, r.id, e)
	}
	if up.Retry != "" {
		r.retries++
		if why := adapter.PauseFromCategory(up.Retry); why != "" {
			r.pause = why
		}
	}
	if up.Pause != "" {
		r.pause = up.Pause
	}
	if len(up.Live) > 0 {
		r.live.Add(up.Live)
		if err := r.farm.store.SaveLiveUsage(r.id, r.live, r.prices, r.agent.Subscription()); err != nil {
			log.Printf("run %d: saving live usage: %v", r.id, err)
		}
		r.farm.EnforceBudgets()
	}
	if up.Result != nil {
		if r.result == nil && r.cli.LingersAfterResult() {
			time.AfterFunc(lingerWait, func() {
				if r.slot.isActive() {
					r.slot.signal("INT")
				}
			})
		}
		r.result = up.Result
	}
}

// saveSession records a confirmed session for the next turn. A task keeps its own
// session, separate from the agent's chat.
func (r *run) saveSession() {
	var err error
	if r.taskID != 0 {
		err = r.farm.store.SetTaskSession(r.taskID, r.confirmed)
	} else {
		err = r.farm.store.SetAgentSession(r.agent.ID, r.confirmed)
	}
	if err != nil {
		log.Printf("agent %d: saving session: %v", r.agent.ID, err)
	}
}

// finish decides how the run ended and what it cost, and records both.
func (r *run) finish(exitCode int, stderr string) outcome {
	res := store.RunResult{
		Session: r.confirmed, Cost: r.settle(), Retries: r.retries, ToolCalls: r.toolCalls,
		ExitCode: exitCode, StderrTail: stderr,
	}
	var denials []string
	if r.result != nil {
		res.Turns, res.APIMS, denials = r.result.Turns, r.result.APIMS, r.result.Denials
		res.Denials = len(denials)
	}
	out := verdict(r.result, r.slot.stopReason(), exitCode, stderr, r.agent.RunLimitSec)
	out.runID, res.Status, res.Error = r.id, out.status, out.err
	if out.status == store.RunFailed || out.status == store.RunTimedOut {
		if out.pause = r.pause; out.pause == "" {
			out.pause = adapter.PauseFromText(out.err)
		}
	}

	if err := r.farm.store.FinishRun(r.id, res, r.prices); err != nil {
		log.Printf("run %d: saving: %v", r.id, err)
	}
	if out.err != "" {
		r.farm.addError(r.agent.ID, r.id, out.err)
	}
	if len(denials) > 0 {
		r.farm.addStatus(r.agent.ID, r.id, "Denied: "+strings.Join(denials, ", "))
	}
	r.farm.addStatus(r.agent.ID, r.id, runSummary(out.status, res.Cost))
	r.farm.EnforceBudgets()
	return out
}

// settle works out what the run used, and moves its session's marks past that.
func (r *run) settle() cost.Settled {
	delta := adapter.Usage{}
	if r.result != nil {
		marks := r.farm.store.Marks(r.session)
		delta = adapter.AdvanceMarks(marks, r.result.Cumulative)
		if r.confirmed != "" {
			if err := r.farm.store.SaveMarks(r.confirmed, marks); err != nil {
				log.Printf("run %d: saving marks: %v", r.id, err)
			}
		}
	}
	return cost.Settle(r.result, delta, r.live, r.agent.Subscription(), r.prices)
}

// verdict decides how a run ended. res is nil if the CLI never reported a result, and stop
// is why the run was asked to stop, if it was.
func verdict(res *adapter.Result, stop string, exitCode int, stderr string, limitSec int) outcome {
	timedOut := outcome{status: store.RunTimedOut, err: fmt.Sprintf("Hit the %d second run limit", limitSec)}
	switch {
	case res != nil && res.OK: // finished before any stop took effect
		return outcome{status: store.RunSucceeded}
	case stop == store.RunBudgetStopped:
		return outcome{status: store.RunBudgetStopped, err: "A budget cap was reached"}
	case stop == store.RunTimedOut:
		return timedOut
	case stop != "":
		return outcome{status: store.RunStopped, err: "Stopped by the owner"}
	case exitCode == docker.TimedOut || (exitCode == docker.Killed && res == nil):
		return timedOut
	case res != nil && res.Reason == adapter.ReasonBudget:
		return outcome{status: store.RunBudgetStopped, err: "Hit this agent's per-run budget", perRunCap: true}
	case res != nil:
		return outcome{status: store.RunFailed, err: res.Error}
	}
	why := lastLine(stderr)
	if why == "" {
		why = fmt.Sprintf("The CLI exited with code %d and no result", exitCode)
	}
	return outcome{status: store.RunFailed, err: why}
}

func runSummary(status string, s cost.Settled) string {
	spend := fmt.Sprintf("about $%.4f (%s)", s.USD, s.State)
	if s.State == cost.StateSubscription || s.State == cost.StateUnpriced {
		spend = s.State
	}
	return fmt.Sprintf("Run %s. %d tokens, %s.", strings.ReplaceAll(status, "_", " "), s.Usage.Total(), spend)
}

// watchWorkTime stops an ask-first run once it has used its time limit, not
// counting time spent waiting on the owner.
func (f *Farm) watchWorkTime(ag store.Agent, done <-chan struct{}) {
	const step = 5 * time.Second
	tick := time.NewTicker(step)
	defer tick.Stop()
	var worked time.Duration
	for {
		select {
		case <-done:
			return
		case <-tick.C:
		}
		pending, err := f.store.PendingApprovals(ag.ID)
		if err != nil {
			log.Printf("approvals: %v", err)
		}
		if pending > 0 {
			continue
		}
		if worked += step; worked >= time.Duration(ag.RunLimitSec)*time.Second {
			f.Stop(ag.ID, store.RunTimedOut)
			return
		}
	}
}

// newSessionID returns a random (version 4) UUID.
func newSessionID() string {
	b := make([]byte, 16)
	rand.Read(b) // never fails: see its documentation
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
