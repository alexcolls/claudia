package server

import (
	"net/http"

	"github.com/alexcolls/claudia/internal/farm"
	"github.com/alexcolls/claudia/internal/store"
)

func (s *Server) handleTasks(w http.ResponseWriter, _ *http.Request) {
	tasks, err := s.farm.Tasks()
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]any{"tasks": tasks, "paused": s.farm.QueuePaused(), "block": s.farm.DispatchBlock()})
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var t store.Task
	if !readJSON(w, r, &t) {
		return
	}
	if err := s.store.CreateTask(&t); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.farm.Kick()
	writeJSON(w, t)
}

func (s *Server) handleRetryTask(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.store.RetryTask(id); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.farm.Kick()
	writeOK(w)
}

func (s *Server) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteTask(id); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeOK(w)
}

// handleQueue pauses or resumes the queue.
func (s *Server) handleQueue(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Paused bool `json:"paused"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	v := "0"
	if body.Paused {
		v = "1"
	}
	if err := s.store.SetSetting(store.SettingQueuePaused, v); err != nil {
		serverError(w, err)
		return
	}
	s.farm.Kick()
	writeOK(w)
}

func (s *Server) handleApprovals(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.Approvals(r.URL.Query().Get("pending") == "1")
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, list)
}

func (s *Server) handleDecide(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var d farm.Decision
	if !readJSON(w, r, &d) {
		return
	}
	if err := s.farm.Decide(id, d); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeOK(w)
}
