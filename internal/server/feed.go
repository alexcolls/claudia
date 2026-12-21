package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/alexcolls/claudia/internal/farm"
	"github.com/alexcolls/claudia/internal/store"
)

// maxBacklog is how many past events a feed starts with.
const maxBacklog = 500

// handleEvents streams an agent's feed as server-sent events. Without an agent, it only
// says when something changed.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "Streaming isn't supported")
		return
	}
	// Both are optional, and zero without them.
	agentID, _ := strconv.ParseInt(r.URL.Query().Get("agent"), 10, 64)
	last, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	feed, cancel := s.farm.Subscribe() // before the backlog, so nothing falls in the gap
	defer cancel()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	send := func(m store.Message) {
		b, _ := json.Marshal(m)
		if m.ID != 0 {
			fmt.Fprintf(w, "id: %d\n", m.ID)
		}
		fmt.Fprintf(w, "data: %s\n\n", b)
	}
	if agentID != 0 {
		backlog, err := s.store.EventsAfter(agentID, last, maxBacklog)
		if err != nil {
			log.Printf("events: %v", err)
		}
		for _, m := range backlog {
			send(m)
			last = m.ID
		}
	}
	fmt.Fprint(w, ": ready\n\n")
	flusher.Flush()

	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
		case m, open := <-feed:
			if !open {
				return
			}
			state := farm.IsStatePing(m)
			if agentID == 0 && !state {
				continue
			}
			if agentID != 0 && !state && m.AgentID != agentID {
				continue
			}
			if m.ID != 0 && m.ID <= last {
				continue
			}
			send(m)
			if m.ID != 0 {
				last = m.ID
			}
		}
		flusher.Flush()
	}
}
