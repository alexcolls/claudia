package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alexcolls/claudia/internal/adapter"
	"github.com/alexcolls/claudia/internal/farm"
	"github.com/alexcolls/claudia/internal/store"
)

func rpc(t *testing.T, srv *httptest.Server, token, method string, params any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", bytes.NewReader(b))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func waitPending(t *testing.T, s *Server) store.Approval {
	t.Helper()
	for i := 0; i < 200; i++ {
		list, err := s.store.Approvals(true)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) > 0 {
			return list[0]
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no pending approval")
	return store.Approval{}
}

func callReply(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	res, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", out)
	}
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	var r map[string]any
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestApprovals(t *testing.T) {
	s := testServer(t)
	ag := addAgent(t, s, store.Agent{Name: "agent", CLI: "claude", Mode: adapter.ModeAsk})
	srv := httptest.NewServer(s.MCPHandler())
	defer srv.Close()

	if code, _ := rpc(t, srv, "", "tools/list", nil); code != http.StatusUnauthorized {
		t.Errorf("no token: %d", code)
	}
	if code, _ := rpc(t, srv, "wrong", "tools/list", nil); code != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", code)
	}
	if code, out := rpc(t, srv, ag.Token, "initialize", map[string]any{"protocolVersion": "2025-06-18"}); code != 200 || out["result"] == nil {
		t.Errorf("initialize: %d %v", code, out)
	}
	if _, out := rpc(t, srv, ag.Token, "nonsense", nil); out["error"] == nil {
		t.Errorf("unknown method: %v", out)
	}

	// The MCP listener has no way to decide. Its token only opens /mcp.
	for _, path := range []string{"/api/approvals/1", "/api/state", "/api/stop-all"} {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(`{"allow":true}`))
		req.Header.Set("Authorization", "Bearer "+ag.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s on the agent listener: %d", path, resp.StatusCode)
		}
	}

	call := func(tool string, input any) chan map[string]any {
		ch := make(chan map[string]any, 1)
		go func() {
			_, out := rpc(t, srv, ag.Token, "tools/call", map[string]any{"name": "approve", "arguments": map[string]any{"tool_name": tool, "input": input}})
			ch <- out
		}()
		return ch
	}

	ch := call("Bash", map[string]any{"command": "ls"})
	p := waitPending(t, s)
	if p.Tool != "Bash" || !strings.Contains(p.Input, "ls") || p.AgentName != "agent" {
		t.Errorf("pending: %+v", p)
	}
	select {
	case <-ch:
		t.Fatal("must block until the owner decides")
	case <-time.After(50 * time.Millisecond):
	}
	if err := s.farm.Decide(p.ID, farm.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	r := callReply(t, <-ch)
	if r["behavior"] != "allow" || r["updatedInput"].(map[string]any)["command"] != "ls" {
		t.Errorf("allow: %v", r)
	}
	if err := s.farm.Decide(p.ID, farm.Decision{Allow: true}); err == nil {
		t.Error("can't decide twice")
	}

	ch = call("Bash", map[string]any{"command": "rm"})
	p = waitPending(t, s)
	if err := s.farm.Decide(p.ID, farm.Decision{Message: "no way"}); err != nil {
		t.Fatal(err)
	}
	if r := callReply(t, <-ch); r["behavior"] != "deny" || r["message"] != "no way" {
		t.Errorf("deny: %v", r)
	}

	// Answers to a question come back as the tool's input.
	ch = call("AskUserQuestion", map[string]any{"questions": []any{}})
	p = waitPending(t, s)
	if err := s.farm.Decide(p.ID, farm.Decision{Allow: true, Input: json.RawMessage(`{"questions":[],"answers":{"q":"B"}}`)}); err != nil {
		t.Fatal(err)
	}
	if r := callReply(t, <-ch); r["updatedInput"].(map[string]any)["answers"].(map[string]any)["q"] != "B" {
		t.Errorf("answers: %v", r)
	}

	// An agent that stops waiting leaves nothing to decide.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan farm.Decision, 1)
	go func() { done <- s.farm.RequestApproval(ctx, ag, "Bash", json.RawMessage(`{}`)) }()
	p = waitPending(t, s)
	cancel()
	<-done
	if err := s.farm.Decide(p.ID, farm.Decision{Allow: true}); err == nil {
		t.Error("a request nobody waits on can't be decided")
	}
	if list, _ := s.store.Approvals(true); len(list) != 0 {
		t.Errorf("should have expired: %+v", list)
	}
}
