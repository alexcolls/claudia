package server

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"

	"github.com/alexcolls/claudia/internal/store"
)

// maxBody is the largest API request accepted.
const maxBody = 4 << 20

func writeStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v) // this only fails if the client has gone
}

func writeJSON(w http.ResponseWriter, v any) { writeStatus(w, http.StatusOK, v) }

func writeOK(w http.ResponseWriter) { writeJSON(w, map[string]bool{"ok": true}) }

func writeError(w http.ResponseWriter, code int, msg string) {
	writeStatus(w, code, map[string]string{"error": msg})
}

// serverError logs what went wrong, and tells the client only that something did.
func serverError(w http.ResponseWriter, err error) {
	log.Printf("api: %v", err)
	writeError(w, http.StatusInternalServerError, "Something went wrong on the server")
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return false
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid ID")
		return 0, false
	}
	return id, true
}

// pathAgent loads the agent a request's path names.
func (s *Server) pathAgent(w http.ResponseWriter, r *http.Request) (store.Agent, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return store.Agent{}, false
	}
	ag, err := s.store.Agent(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "No such agent")
		return store.Agent{}, false
	}
	ag.Running = s.farm.IsRunning(id)
	return ag, true
}
