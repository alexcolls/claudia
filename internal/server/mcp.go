package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/alexcolls/claudia/internal/store"
)

// maxApprovalBody is large because a tool call can carry a whole file.
const maxApprovalBody = 16 << 20

// JSON-RPC error codes.
const (
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
)

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		ProtocolVersion string `json:"protocolVersion"`
		Name            string `json:"name"`
		Arguments       struct {
			ToolName string          `json:"tool_name"`
			Input    json.RawMessage `json:"input"`
		} `json:"arguments"`
	} `json:"params"`
}

type rpcResponse struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// approveTool is what tools/list returns: the one tool agents get.
var approveTool = json.RawMessage(`{"tools":[{
	"name": "approve",
	"description": "Ask the owner whether a tool call may run",
	"inputSchema": {
		"type": "object",
		"properties": {"tool_name": {"type": "string"}, "input": {"type": "object"}, "tool_use_id": {"type": "string"}},
		"required": ["tool_name", "input"]
	}
}]}`)

// MCPHandler serves the one route agents can reach. It stays on its own listener,
// away from the UI and API. An agent's token can create a request and wait: it can
// never decide one.
func (s *Server) MCPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", s.handleMCP)
	return mux
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.agentFromToken(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed) // no server-initiated stream
		return
	}
	var req rpcRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxApprovalBody)).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if len(req.ID) == 0 { // a notification needs no reply
		w.WriteHeader(http.StatusAccepted)
		return
	}
	resp := rpcResponse{Version: "2.0", ID: req.ID}
	switch {
	case req.Method == "initialize":
		resp.Result = map[string]any{
			"protocolVersion": req.Params.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "claudia", "version": "1"},
		}
	case req.Method == "ping":
		resp.Result = map[string]any{}
	case req.Method == "tools/list":
		resp.Result = approveTool
	case req.Method == "tools/call" && req.Params.Name == "approve":
		resp.Result = s.approve(r, ag, req)
	case req.Method == "tools/call":
		resp.Error = &rpcError{rpcInvalidParams, "unknown tool"}
	default:
		resp.Error = &rpcError{rpcMethodNotFound, "method not found"}
	}
	writeJSON(w, resp)
}

func (s *Server) agentFromToken(r *http.Request) (store.Agent, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return store.Agent{}, false
	}
	ag, err := s.store.AgentByToken(token)
	return ag, err == nil
}

// approve waits for the owner's answer, and words it the way Claude Code expects from a
// permission prompt tool.
func (s *Server) approve(r *http.Request, ag store.Agent, req rpcRequest) any {
	args := req.Params.Arguments
	d := s.farm.RequestApproval(r.Context(), ag, args.ToolName, args.Input)
	reply := map[string]any{"behavior": "deny", "message": d.Message}
	if d.Allow {
		input := d.Input
		if len(input) == 0 {
			input = args.Input
		}
		reply = map[string]any{"behavior": "allow", "updatedInput": input}
	}
	text, _ := json.Marshal(reply) // already-parsed JSON and strings always marshal
	return map[string]any{"content": []any{map[string]string{"type": "text", "text": string(text)}}}
}
