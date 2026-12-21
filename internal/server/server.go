// Package server is Claudia's HTTP side: the owner's API and web UI, and the separate
// endpoint where agents ask for approval.
package server

import (
	"net/http"
	"sync"
	"time"

	"github.com/alexcolls/claudia/internal/farm"
	"github.com/alexcolls/claudia/internal/store"
	"github.com/alexcolls/claudia/web"
)

// Server serves one farm to its owner.
type Server struct {
	store *store.Store
	farm  *farm.Farm

	mu          sync.Mutex // guards the fields below
	loginFails  int
	loginLocked time.Time
}

// New returns a server. On first start it creates the key that signs login sessions.
func New(st *store.Store, f *farm.Farm) (*Server, error) {
	if st.Setting(store.SettingSessionKey) == "" {
		if err := st.SetSetting(store.SettingSessionKey, store.RandomToken()); err != nil {
			return nil, err
		}
	}
	return &Server{store: st, farm: f}, nil
}

// Handler serves the web UI and its API.
func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/state", s.handleState)
	api.HandleFunc("GET /api/events", s.handleEvents)
	api.HandleFunc("GET /api/metrics", s.handleMetrics)
	api.HandleFunc("GET /api/system", s.handleSystem)

	api.HandleFunc("GET /api/modes", s.handleModes)
	api.HandleFunc("POST /api/agents", s.handleCreateAgent)
	api.HandleFunc("GET /api/agents/{id}", s.handleGetAgent)
	api.HandleFunc("PUT /api/agents/{id}", s.handleUpdateAgent)
	api.HandleFunc("DELETE /api/agents/{id}", s.handleDeleteAgent)
	api.HandleFunc("POST /api/agents/{id}/messages", s.handleMessage)
	api.HandleFunc("POST /api/agents/{id}/stop", s.handleStop)
	api.HandleFunc("POST /api/agents/{id}/reset", s.handleReset)
	api.HandleFunc("POST /api/agents/{id}/unpause", s.handleUnpause)
	api.HandleFunc("GET /api/agents/{id}/terminal", s.handleTerminal)
	api.HandleFunc("GET /api/agents/{id}/signin", s.handleSignIn)
	api.HandleFunc("POST /api/stop-all", s.handleStopAll)

	api.HandleFunc("GET /api/tasks", s.handleTasks)
	api.HandleFunc("POST /api/tasks", s.handleCreateTask)
	api.HandleFunc("POST /api/tasks/{id}/retry", s.handleRetryTask)
	api.HandleFunc("DELETE /api/tasks/{id}", s.handleDeleteTask)
	api.HandleFunc("POST /api/queue", s.handleQueue)

	api.HandleFunc("GET /api/approvals", s.handleApprovals)
	api.HandleFunc("POST /api/approvals/{id}", s.handleDecide)

	api.HandleFunc("GET /api/presets", s.handlePresets)
	api.HandleFunc("GET /api/credentials", s.handleCredentials)
	api.HandleFunc("POST /api/credentials", s.handleCreateCredential)
	api.HandleFunc("DELETE /api/credentials/{id}", s.handleDeleteCredential)
	api.HandleFunc("GET /api/prices", s.handlePrices)
	api.HandleFunc("PUT /api/prices", s.handleSetPrice)
	api.HandleFunc("DELETE /api/prices/{model}", s.handleDeletePrice)
	api.HandleFunc("GET /api/settings", s.handleSettings)
	api.HandleFunc("PUT /api/settings", s.handleSetSettings)

	root := http.NewServeMux()
	root.HandleFunc("POST /api/login", s.handleLogin)
	root.HandleFunc("POST /api/logout", s.handleLogout)
	root.Handle("/api/", s.requireLogin(api))
	root.Handle("/", http.FileServerFS(web.Files))

	// Blocks cross-origin writes. WebSockets check their own origin.
	return securityHeaders(http.NewCrossOriginProtection().Handler(root))
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// xterm.js injects <style> elements, hence unsafe-inline for styles only.
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}
