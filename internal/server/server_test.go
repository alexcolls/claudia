package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alexcolls/claudia/internal/adapter"
	"github.com/alexcolls/claudia/internal/cost"
	"github.com/alexcolls/claudia/internal/docker"
	"github.com/alexcolls/claudia/internal/farm"
	"github.com/alexcolls/claudia/internal/store"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s, err := New(st, farm.New(farm.Config{DataDir: dir}, st, &docker.Agents{}))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func addAgent(t *testing.T, s *Server, ag store.Agent) store.Agent {
	t.Helper()
	if err := s.store.CreateAgent(&ag); err != nil {
		t.Fatal(err)
	}
	return ag
}

// get requests a path as the logged-in owner.
func get(t *testing.T, s *Server, path string) []byte {
	t.Helper()
	session, err := s.signSession(time.Now().Unix() + 100)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: session})
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
	return w.Body.Bytes()
}

func TestWebAuth(t *testing.T) {
	s := testServer(t)
	if err := s.SetPassword("correct horse"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	client := srv.Client()

	post := func(path, body string, cookie *http.Cookie, origin string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp
	}

	resp, err := client.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	csp := resp.Header.Get("Content-Security-Policy")
	if resp.StatusCode != 200 || !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Errorf("static page: %d csp=%q", resp.StatusCode, csp)
	}
	for _, p := range []string{"/api/state", "/api/credentials", "/api/events", "/api/agents/1/terminal"} {
		r, err := client.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s without a session: %d", p, r.StatusCode)
		}
	}
	if r := post("/api/login", `{"password":"nope"}`, nil, ""); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong password: %d", r.StatusCode)
	}
	r := post("/api/login", `{"password":"correct horse"}`, nil, "")
	if r.StatusCode != 200 {
		t.Fatalf("login: %d", r.StatusCode)
	}
	var sess *http.Cookie
	for _, c := range r.Cookies() {
		if c.Name == cookieName {
			sess = c
		}
	}
	if sess == nil || !sess.HttpOnly || sess.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie: %+v", sess)
	}
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/state", nil)
	req.AddCookie(sess)
	st, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	st.Body.Close()
	if st.StatusCode != 200 {
		t.Errorf("state with a session: %d", st.StatusCode)
	}
	if r := post("/api/queue", `{"paused":true}`, sess, "https://evil.example"); r.StatusCode != http.StatusForbidden {
		t.Errorf("a cross-origin write must be refused: %d", r.StatusCode)
	}
	forged := *sess
	forged.Value = "9999999999.deadbeef"
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/api/state", nil)
	req.AddCookie(&forged)
	st, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	st.Body.Close()
	if st.StatusCode != http.StatusUnauthorized {
		t.Errorf("forged cookie: %d", st.StatusCode)
	}
	// Lockout after repeated failures, even with the right password afterwards.
	for range 5 {
		post("/api/login", `{"password":"nope"}`, nil, "")
	}
	if r := post("/api/login", `{"password":"correct horse"}`, nil, ""); r.StatusCode != http.StatusTooManyRequests {
		t.Errorf("should be locked out: %d", r.StatusCode)
	}
}

func TestSettingsNeverReturnSecrets(t *testing.T) {
	s := testServer(t)
	body := string(get(t, s, "/api/settings"))
	for _, leak := range []string{"password_hash", "session_key"} {
		if strings.Contains(body, leak) {
			t.Errorf("%s leaked: %s", leak, body)
		}
	}
}

// Every dashboard query has to run, against real rows.
func TestMetrics(t *testing.T) {
	s := testServer(t)
	id, err := s.store.AddCredential("c", "anthropic", store.Bundle{Env: map[string]string{"ANTHROPIC_API_KEY": "k"}})
	if err != nil {
		t.Fatal(err)
	}
	ag := addAgent(t, s, store.Agent{Name: "agent", CLI: "claude", Mode: adapter.ModeFull, CredentialID: id})
	sub := addAgent(t, s, store.Agent{Name: "sub", CLI: "claude", Mode: adapter.ModeFull})
	for _, ag := range []store.Agent{ag, sub, {ID: 999, Name: "gone", Preset: "bedrock"}} { // gone: a deleted agent
		run, err := s.store.StartRun(ag, 0)
		if err != nil {
			t.Fatal(err)
		}
		used := adapter.Usage{"m": {Input: 100, Output: 1, CacheRead: 50, USD: 0.5}}
		if err := s.store.FinishRun(run, store.RunResult{Status: store.RunSucceeded, Turns: 2,
			Cost: cost.Settled{Usage: used, USD: 0.5, State: cost.StateReported}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.store.CreateTask(&store.Task{Repo: "https://github.com/a/b", Prompt: "x"}); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(get(t, s, "/api/metrics"), &m); err != nil {
		t.Fatal(err)
	}
	if m["spent_today"] != 1.5 {
		t.Errorf("spent today: %v", m["spent_today"])
	}
	names := map[string]bool{}
	for _, r := range m["by_provider"].([]any) {
		names[r.(map[string]any)["name"].(string)] = true
	}
	for _, want := range []string{"anthropic", "subscription", "bedrock"} {
		if !names[want] {
			t.Errorf("by_provider lacks %s: %v", want, names)
		}
	}
	gone := false
	for _, r := range m["by_agent"].([]any) {
		gone = gone || r.(map[string]any)["name"] == "gone"
	}
	if !gone {
		t.Error("a deleted agent should keep its name in cost history")
	}
	if len(m["by_agent"].([]any)) != 3 || len(m["by_model"].([]any)) != 1 || len(m["by_day"].([]any)) != 1 || len(m["recent"].([]any)) != 3 {
		t.Errorf("metrics: %v", m)
	}
}
