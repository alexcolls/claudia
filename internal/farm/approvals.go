package farm

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/alexcolls/claudia/internal/adapter"
	"github.com/alexcolls/claudia/internal/store"
)

// approvalLimit is the most an approval waits. It's under the 24h MCP timeout set in the
// agent's config, so the agent gets a clean denial rather than a dropped call.
const approvalLimit = 23 * time.Hour

// Decision is the owner's answer. Input replaces the tool's input when set, which
// is how AskUserQuestion answers get back to the agent.
type Decision struct {
	Allow   bool            `json:"allow"`
	Message string          `json:"message"`
	Input   json.RawMessage `json:"input,omitempty"`
}

// RequestApproval records a tool call and blocks until the owner decides, the limit
// passes or the agent goes away.
func (f *Farm) RequestApproval(ctx context.Context, ag store.Agent, tool string, input json.RawMessage) Decision {
	id, err := f.store.AddApproval(ag.ID, tool, adapter.Clip(string(input)))
	if err != nil {
		log.Printf("approval: %v", err)
		return Decision{Message: "The control plane couldn't record this request"}
	}
	answer := make(chan Decision, 1)
	f.mu.Lock()
	f.waiting[id] = answer
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.waiting, id)
		f.mu.Unlock()
	}()
	f.addStatus(ag.ID, 0, "Waiting for your approval: "+tool)
	f.publishState(ag.ID)
	// Names the tool only: the input can hold secrets and this goes to a third party.
	f.notify(ag.Name+" needs approval", "Wants to use "+tool, approvalPath(id))

	limit := time.NewTimer(approvalLimit)
	defer limit.Stop()
	select {
	case d := <-answer:
		return d
	case <-limit.C:
		f.expireApproval(id, "No decision within the time limit")
		return Decision{Message: "The owner didn't respond in time"}
	case <-ctx.Done():
		f.expireApproval(id, "The agent stopped waiting")
		return Decision{Message: "Cancelled"}
	}
}

func (f *Farm) expireApproval(id int64, why string) {
	if _, err := f.store.CloseApproval(id, store.ApprovalExpired, why); err != nil {
		log.Printf("approval %d: %v", id, err)
	}
	f.publishState(0)
}

// Decide applies the owner's answer. It fails for a request no agent is
// waiting on any more.
func (f *Farm) Decide(id int64, d Decision) error {
	f.mu.Lock()
	answer, ok := f.waiting[id]
	f.mu.Unlock()
	if !ok {
		return errors.New("that request is no longer waiting")
	}
	status := store.ApprovalDenied
	if d.Allow {
		status = store.ApprovalAllowed
	} else if d.Message == "" {
		d.Message = "The owner denied this"
	}
	closed, err := f.store.CloseApproval(id, status, d.Message)
	if err != nil {
		return err
	}
	if !closed {
		return errors.New("that request has already been decided")
	}
	answer <- d
	f.publishState(0)
	return nil
}
