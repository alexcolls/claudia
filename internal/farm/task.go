package farm

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/alexcolls/claudia/internal/store"
)

// gitLimit is how long each git step gets. They can't share a deadline, because the run
// between them can wait hours for an approval.
const gitLimit = 30 * time.Minute

// attempt is one try at a task: checkout, run, commit, push.
type attempt struct {
	farm  *Farm
	slot  *slot
	task  store.Task
	agent store.Agent
}

func (f *Farm) runTask(t store.Task, ag store.Agent, s *slot) {
	defer f.release(s)
	t.Attempts++ // as StartTask just recorded
	a := attempt{farm: f, slot: s, task: t, agent: ag}
	if err := a.run(); err != nil {
		status, why, _ := taskAfterRun(t, outcome{err: err.Error()})
		f.addError(ag.ID, 0, fmt.Sprintf("Task %d: %s", t.ID, why))
		a.finish(status, why, false)
	}
}

// run carries out the attempt and records how it ended. An error means something around
// the CLI's run failed, and is left for the caller to record.
func (a *attempt) run() error {
	f, t := a.farm, &a.task
	if err := f.agents.Ensure(context.Background(), a.agent.ID); err != nil {
		return fmt.Errorf("starting the container: %w", err)
	}
	if a.agent.Subscription() {
		if why := f.signedInCheck(a.agent.ID); why != "" {
			f.pauseAgent(a.agent.ID, why)
			a.finish(store.TaskQueued, why, true)
			return nil
		}
	}
	secrets, err := f.store.Bundle(t.GitCredentialID)
	if err != nil {
		return err
	}
	git := func(script string, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), gitLimit)
		defer cancel()
		return gitExec(ctx, a.agent.ID, secrets.Env["GIT_TOKEN"], script, args...)
	}
	start, merge, err := a.startPoint()
	if err != nil {
		return err
	}
	dir := taskDir(t.ID)
	startSHA, err := git(prepareScript, t.Repo, t.BaseBranch, start, dir, t.Branch)
	if err != nil {
		return err
	}
	if t.StartSHA == "" {
		t.StartSHA = startSHA
		if err := f.store.SetTaskStart(t.ID, startSHA); err != nil {
			log.Printf("task %d: saving its start: %v", t.ID, err)
		}
	}
	if reason := a.slot.stopReason(); reason != "" {
		a.finishRun(outcome{status: reason, err: "Stopped before the run started"})
		return nil
	}

	session := ""
	if t.AgentID == a.agent.ID { // the session is on that agent's volume
		session = t.Session
	}
	o := f.execute(a.slot, job{
		agent: a.agent, dir: dir, session: session, taskID: t.ID,
		prompt:  taskPrompt(*t, dir, t.Branch, merge, session != ""),
		display: fmt.Sprintf("Task %d: %s", t.ID, t.Title),
	})
	if o.status != store.RunSucceeded {
		a.finishRun(o)
		return nil
	}

	head, err := git(finishScript, dir, fmt.Sprintf("claudia: task %d: %s", t.ID, t.Title))
	if err != nil {
		return err
	}
	if head == t.StartSHA {
		a.finish(store.TaskNoChanges, "The agent finished without committing any changes", false)
		return nil
	}
	if _, err := git(pushScript, dir, t.Branch); err != nil {
		return err
	}
	if err := f.store.SetTaskHead(t.ID, head); err != nil {
		log.Printf("task %d: saving its commit: %v", t.ID, err)
	}
	f.addStatus(a.agent.ID, o.runID, fmt.Sprintf("Pushed %.10s to %s", head, t.Branch))
	a.finish(store.TaskDone, "", false)
	return nil
}

// finishRun ends an attempt whose run didn't succeed.
func (a *attempt) finishRun(o outcome) {
	a.finish(taskAfterRun(a.task, o))
}

func (a *attempt) finish(status, why string, refund bool) {
	t := a.task
	if err := a.farm.store.FinishTask(t.ID, status, why, refund); err != nil {
		log.Printf("task %d: %v", t.ID, err)
	}
	if status == store.TaskFailed || status == store.TaskNoChanges {
		a.farm.notify(fmt.Sprintf("Task %d %s", t.ID, strings.ReplaceAll(status, "_", " ")), t.Title+": "+why, taskPath(t.ID))
	}
}

// startPoint finds where a task starts: the recorded commit of a single dependency
// in the same repo, or the base branch. With several dependencies the agent is
// told to merge them.
func (a *attempt) startPoint() (start string, merge []string, err error) {
	deps, err := a.farm.store.DepCommits(a.task)
	if err != nil {
		return "", nil, err
	}
	if len(deps) == 1 {
		return deps[0].SHA, nil, nil
	}
	for _, d := range deps {
		merge = append(merge, d.SHA+" (branch "+store.TaskBranch(d.TaskID)+")")
	}
	return "", merge, nil
}

// taskAfterRun decides what happens to a task after a failed or stopped run.
// Auth, billing and rate-limit failures, and budget stops, don't use up retries:
// retrying can't fix them, and the owner or the next budget period will.
func taskAfterRun(t store.Task, o outcome) (status, errText string, refund bool) {
	errText = o.err
	switch {
	case o.perRunCap:
		return store.TaskFailed, errText, false // nothing clears this cap, so a restart would only spend it again
	case o.pause != "", o.status == store.RunBudgetStopped:
		return store.TaskQueued, errText, true
	case o.status == store.RunStopped:
		return store.TaskFailed, errText, false // the owner stopped it: don't restart behind their back
	case t.Attempts >= t.MaxAttempts:
		return store.TaskFailed, errText, false
	}
	return store.TaskQueued, errText, false
}

// taskPrompt wraps a task's prompt. --setting-sources keeps the repo's CLAUDE.md
// from loading on its own, so the agent is told to read it.
func taskPrompt(t store.Task, dir, branch string, merge []string, resume bool) string {
	var b strings.Builder
	if resume {
		b.WriteString("The previous attempt didn't finish")
		if t.Error != "" {
			fmt.Fprintf(&b, " (%s)", store.FirstLine(t.Error))
		}
		b.WriteString(". Continue the task.\n\n")
	}
	fmt.Fprintf(&b, "You're working in the git repository at %s, on branch %s.\n", dir, branch)
	b.WriteString("Read CLAUDE.md or AGENTS.md first if the repository has one, and follow it.\n")
	b.WriteString("Commit your work when you're done. Don't push: pushing is handled for you, and your environment has no git credentials.\n")
	if len(merge) > 0 {
		b.WriteString("Before you start, merge these commits into your branch, which were produced by the tasks this one depends on:\n")
		for _, m := range merge {
			b.WriteString("- " + m + "\n")
		}
	}
	b.WriteString("\nTask:\n" + t.Prompt)
	return b.String()
}
