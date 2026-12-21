// Package adapter knows how to drive each coding CLI: the command that starts a run, and
// how to read the stream it prints. Everything specific to one CLI lives here.
package adapter

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// CLIs an agent can run.
const (
	Claude      = "claude"
	Codex       = "codex"
	Antigravity = "agy"
)

// Permission modes an agent can run in. Which ones apply depends on the CLI
// and the provider, see Adapter.Modes.
const (
	ModeAsk       = "ask"       // every risky action waits for the owner
	ModeReviewed  = "reviewed"  // the CLI's own classifier decides
	ModeAllowlist = "allowlist" // listed tools run, anything else is denied
	ModeFull      = "full"      // no checks inside the container
)

// Kinds of Event.
const (
	KindUser       = "user"
	KindText       = "text"
	KindDelta      = "delta" // part of a text still being written; never stored
	KindToolCall   = "tool_call"
	KindToolResult = "tool_result"
	KindStatus     = "status"
	KindError      = "error"
	KindResult     = "result"
)

// Event is one normalized feed entry. Input is a string because tool input gets
// clipped, which can leave it as invalid JSON.
type Event struct {
	Kind    string `json:"kind"`
	Text    string `json:"text,omitempty"`
	Tool    string `json:"tool,omitempty"`
	ToolID  string `json:"tool_id,omitempty"`
	Input   string `json:"input,omitempty"`
	IsError bool   `json:"is_error,omitempty"`
}

// Result is what a CLI reports at the end of a turn.
type Result struct {
	OK         bool
	Reason     string
	Error      string
	Cumulative Usage // session-wide totals: every CLI restores them on resume
	Turns      int
	DurationMS int64
	APIMS      int64
	Denials    []string
}

// Update is what one line of CLI output adds to a run.
type Update struct {
	Events  []Event
	Session string
	Live    Usage   // tokens first seen on this line, for estimates during the run
	Retry   string  // non-empty when the CLI is retrying; holds its error category
	Pause   string  // non-empty when the CLI reports a limit that retrying can't get past
	Result  *Result // set when the line reports the end of a turn
}

// Parser reads one run's output. It keeps state, so each run needs its own.
type Parser interface {
	Parse(line []byte) Update
}

// Spec is what an adapter needs to build a command.
type Spec struct {
	Preset       string // the credential's provider, empty for a subscription
	Model        string
	Mode         string
	AllowedTools string
	Prompt       string
	Session      string // existing session to resume, or a new ID for CLIs that accept one
	Resume       bool
	MaxUSD       float64
	MCPURL       string // where to ask for approval, in ModeAsk
	MCPToken     string
}

// Adapter is everything specific to one CLI.
type Adapter interface {
	// Command returns the argv to run in the container and the text for stdin.
	Command(s Spec) (argv []string, stdin string)
	// Parser returns a parser for one run. The model is the agent's, for CLIs whose
	// output doesn't name one.
	Parser(model string) Parser
	// Modes lists permission modes valid for this CLI on a credential preset, safest first.
	Modes(preset string) []string
	// ReportsUSD says whether the CLI prices its own usage on this preset.
	ReportsUSD(preset string) bool
	// LingersAfterResult says the process can hang once it has reported a
	// result, so the run must end it.
	LingersAfterResult() bool
}

var adapters = map[string]Adapter{
	Claude:      claudeAdapter{},
	Codex:       codexAdapter{},
	Antigravity: agyAdapter{},
}

// For returns the adapter for a CLI, and false for a CLI that isn't supported.
func For(cli string) (Adapter, bool) {
	ad, ok := adapters[cli]
	return ad, ok
}

// ValidMode says whether a permission mode is available for a CLI on a preset.
func ValidMode(cli, preset, mode string) error {
	ad, ok := For(cli)
	if !ok {
		return fmt.Errorf("unknown CLI %q", cli)
	}
	modes := ad.Modes(preset)
	if slices.Contains(modes, mode) {
		return nil
	}
	return fmt.Errorf("mode %q isn't available for %s here; choose from %s", mode, cli, strings.Join(modes, ", "))
}

const maxEventText = 16 << 10

// Clip keeps stored events small. Tool output can be megabytes.
func Clip(s string) string {
	if len(s) <= maxEventText {
		return s
	}
	return s[:maxEventText] + "\n... [clipped]"
}

func clipRaw(b json.RawMessage) string { return Clip(string(b)) }
