package server

import (
	"context"
	"log"
	"maps"
	"net/http"
	"time"

	"github.com/alexcolls/claudia/internal/docker"
	"github.com/alexcolls/claudia/internal/farm"
	"github.com/alexcolls/claudia/internal/store"
)

// handleState returns what every page shows: the agents, and anything that needs the owner.
func (s *Server) handleState(w http.ResponseWriter, _ *http.Request) {
	agents, err := s.store.Agents()
	if err != nil {
		serverError(w, err)
		return
	}
	for i := range agents {
		agents[i].Running = s.farm.IsRunning(agents[i].ID)
	}
	pending, err := s.store.Approvals(true)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, struct {
		farm.Budget
		Agents           []store.Agent `json:"agents"`
		PendingApprovals int           `json:"pending_approvals"`
		QueuePaused      bool          `json:"queue_paused"`
		DispatchBlock    string        `json:"dispatch_block"`
	}{s.farm.Budget(), agents, len(pending), s.farm.QueuePaused(), s.farm.DispatchBlock()})
}

// handleMetrics returns cost and performance over the last 30 days.
func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	metrics, err := s.store.Metrics(time.Now().AddDate(0, 0, -30).Unix())
	if err != nil {
		serverError(w, err)
		return
	}
	b := s.farm.Budget()
	maps.Copy(metrics, map[string]any{
		"spent_today": b.SpentToday, "spent_month": b.SpentMonth,
		"budget_daily_usd": b.DailyUSD, "budget_monthly_usd": b.MonthlyUSD,
	})
	writeJSON(w, metrics)
}

// handleSystem returns the server's disk space and what each container is using. It's
// measured on request and never stored.
func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"containers": []docker.Stats{}}
	if free, total, err := s.farm.Disk(); err == nil {
		out["disk_free"], out["disk_total"] = free, total
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if stats, err := docker.AgentStats(ctx); err != nil {
		log.Printf("docker stats: %v", err)
	} else {
		out["containers"] = stats
	}
	writeJSON(w, out)
}
