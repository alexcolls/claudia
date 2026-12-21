package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/alexcolls/claudia/internal/adapter"
	"github.com/alexcolls/claudia/internal/docker"
	"github.com/alexcolls/claudia/internal/farm"
	"github.com/alexcolls/claudia/internal/store"
)

func (s *Server) handleModes(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cli, ok := adapter.For(q.Get("cli"))
	if !ok {
		writeError(w, http.StatusBadRequest, "Unknown CLI")
		return
	}
	writeJSON(w, cli.Modes(q.Get("preset")))
}

// decodeAgent reads an agent's settings from a request into ag.
func decodeAgent(w http.ResponseWriter, r *http.Request, ag *store.Agent) bool {
	var body struct {
		Name           string   `json:"name"`
		CLI            string   `json:"cli"`
		Model          string   `json:"model"`
		Mode           string   `json:"mode"`
		AllowedTools   string   `json:"allowed_tools"`
		CredentialID   int64    `json:"credential_id"`
		AcceptsQueue   *bool    `json:"accepts_queue"`
		MaxRunUSD      *float64 `json:"max_run_usd"`
		DailyBudgetUSD *float64 `json:"daily_budget_usd"`
		RunLimitSec    int      `json:"run_limit_sec"`
	}
	if !readJSON(w, r, &body) {
		return false
	}
	ag.Name, ag.Model, ag.Mode, ag.AllowedTools = strings.TrimSpace(body.Name), strings.TrimSpace(body.Model), body.Mode, strings.TrimSpace(body.AllowedTools)
	ag.CLI, ag.CredentialID, ag.RunLimitSec = body.CLI, body.CredentialID, body.RunLimitSec
	// Subscription agents stay out of the queue unless the owner opts in: plan
	// limits assume ordinary individual use.
	ag.AcceptsQueue = ag.CredentialID != 0
	if body.AcceptsQueue != nil {
		ag.AcceptsQueue = *body.AcceptsQueue
	}
	if body.MaxRunUSD != nil {
		ag.MaxRunUSD = *body.MaxRunUSD
	}
	if body.DailyBudgetUSD != nil {
		ag.DailyBudgetUSD = *body.DailyBudgetUSD
	}
	return true
}

func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	var ag store.Agent
	if !decodeAgent(w, r, &ag) {
		return
	}
	if err := s.store.CreateAgent(&ag); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.farm.Kick()
	writeJSON(w, ag)
}

func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	if ag, ok := s.pathAgent(w, r); ok {
		writeJSON(w, ag)
	}
}

func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.pathAgent(w, r)
	if !ok {
		return
	}
	cli := ag.CLI
	if !decodeAgent(w, r, &ag) {
		return
	}
	ag.CLI = cli // its session belongs to that CLI, so it stays fixed
	if err := s.store.UpdateAgent(&ag); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.farm.Kick()
	writeJSON(w, ag)
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if s.farm.IsRunning(id) {
		writeError(w, http.StatusConflict, "Stop this agent first")
		return
	}
	if err := docker.Remove(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't remove the container: "+err.Error())
		return
	}
	if err := s.store.DeleteAgent(id); err != nil {
		serverError(w, err)
		return
	}
	writeOK(w)
}

func (s *Server) handleMessage(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.pathAgent(w, r)
	if !ok {
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	body.Text = strings.TrimSpace(body.Text)
	if body.Text == "" {
		writeError(w, http.StatusBadRequest, "Message is empty")
		return
	}
	if err := s.farm.SendMessage(ag, body.Text); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeOK(w)
}

// handleSignIn reports who a subscription agent is signed in as, or how to sign in.
func (s *Server) handleSignIn(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.pathAgent(w, r)
	if !ok {
		return
	}
	if !ag.Subscription() {
		writeError(w, http.StatusNotFound, "This agent doesn't use a subscription")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	account, link, err := s.farm.SignIn(ctx, ag.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't start the container: "+err.Error())
		return
	}
	writeJSON(w, map[string]string{"account": account, "url": link})
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if !s.farm.Stop(id, store.RunStopped) {
		writeError(w, http.StatusConflict, "This agent isn't running")
		return
	}
	writeOK(w)
}

func (s *Server) handleStopAll(w http.ResponseWriter, _ *http.Request) {
	s.farm.StopAll(store.RunStopped)
	writeOK(w)
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	switch err := s.farm.ResetSession(id); {
	case errors.Is(err, farm.ErrBusy):
		writeError(w, http.StatusConflict, "Stop this agent first")
	case err != nil:
		serverError(w, err)
	default:
		writeOK(w)
	}
}

func (s *Server) handleUnpause(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.store.SetAgentPause(id, ""); err != nil {
		serverError(w, err)
		return
	}
	s.farm.Kick()
	writeOK(w)
}
