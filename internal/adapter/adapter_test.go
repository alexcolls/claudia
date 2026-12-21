package adapter

import (
	"bufio"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// replay feeds a recorded stream through a parser. See testdata/README.md.
func replay(t *testing.T, p Parser, name string) (ups []Update, last *Result, live Usage) {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	live = Usage{}
	s := bufio.NewScanner(f)
	s.Buffer(nil, 16<<20)
	for s.Scan() {
		u := p.Parse(s.Bytes())
		ups = append(ups, u)
		if u.Result != nil {
			last = u.Result
		}
		live.Add(u.Live)
	}
	return ups, last, live
}

func kinds(ups []Update) map[string]int {
	k := map[string]int{}
	for _, u := range ups {
		for _, e := range u.Events {
			k[e.Kind]++
		}
	}
	return k
}

func session(ups []Update) string {
	for _, u := range ups {
		if u.Session != "" {
			return u.Session
		}
	}
	return ""
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func newClaude() Parser { return claudeAdapter{}.Parser("") }

func TestClaudeSuccess(t *testing.T) {
	ups, res, live := replay(t, newClaude(), "claude_first")
	if res == nil || !res.OK {
		t.Fatalf("want a successful result, got %+v", res)
	}
	if session(ups) == "" {
		t.Error("no session ID")
	}
	k := kinds(ups)
	if k["text"] != 1 || k["delta"] == 0 || k["result"] != 1 {
		t.Errorf("events: %v", k)
	}
	m := res.Cumulative["claude-sonnet-4-5"]
	if m.Input != 100 || m.Output != 7 || m.CacheRead != 40 || m.CacheWrite != 10 || m.Basis != "list" || m.USD <= 0 {
		t.Errorf("usage: %+v", m)
	}
	// The stream's count must match the result: one response, counted once.
	l := live["claude-sonnet-4-5"]
	if l.Input != 100 || l.Output != 7 || l.CacheRead != 40 || l.CacheWrite != 10 {
		t.Errorf("live: %+v", l)
	}
}

func TestClaudeToolCall(t *testing.T) {
	ups, res, live := replay(t, newClaude(), "claude_tool")
	k := kinds(ups)
	if k["tool_call"] != 1 || k["tool_result"] != 1 {
		t.Errorf("events: %v", k)
	}
	if !res.OK || res.Turns != 2 {
		t.Errorf("result: %+v", res)
	}
	if got := live["claude-sonnet-4-5"].Input; got != 200 {
		t.Errorf("two responses should count 200 input tokens, got %d", got)
	}
}

// Exit 0 and a success result, but the tool never ran.
func TestClaudeDenied(t *testing.T) {
	for _, name := range []string{"claude_manual_denied", "claude_allowlist_denied", "claude_approve_deny"} {
		_, res, _ := replay(t, newClaude(), name)
		if !res.OK || len(res.Denials) != 1 || res.Denials[0] != "Bash" {
			t.Errorf("%s: %+v", name, res)
		}
	}
}

func TestClaudeSigint(t *testing.T) {
	_, res, live := replay(t, newClaude(), "claude_sigint")
	if res == nil || res.OK || res.Reason != "aborted_streaming" {
		t.Fatalf("result: %+v", res)
	}
	if res.Cumulative.Total() != 0 {
		t.Errorf("recording shows a zeroed result, got %+v", res.Cumulative)
	}
	if live.Total() == 0 {
		t.Error("the stream should still show the aborted response's input tokens")
	}
}

func TestClaudeNoResult(t *testing.T) {
	_, res, live := replay(t, newClaude(), "claude_sigterm")
	if res != nil {
		t.Fatalf("SIGTERM should leave no result, got %+v", res)
	}
	if live.Total() == 0 {
		t.Error("the stream should still show what was used")
	}
}

func TestClaudeBudgetStop(t *testing.T) {
	_, res, _ := replay(t, newClaude(), "claude_budget")
	if res.OK || res.Reason != "budget_exhausted" {
		t.Errorf("%+v", res)
	}
	if res.Cumulative["claude-sonnet-4-5"].USD <= 0 {
		t.Error("a budget stop still carries its cost")
	}
}

// Reaching a subscription's limit must pause the agent, not burn task retries.
func TestClaudePlanLimit(t *testing.T) {
	ups, res, _ := replay(t, newClaude(), "claude_planlimit")
	pause := ""
	for _, u := range ups {
		if u.Pause != "" {
			pause = u.Pause
		}
	}
	if pause != PauseUsageLimit {
		t.Errorf("pause = %q", pause)
	}
	if res == nil || res.OK {
		t.Fatalf("a limit fails the run: %+v", res)
	}
	if !strings.Contains(res.Error, "resets") {
		t.Errorf("the owner should see when it resets: %q", res.Error)
	}
	// The wording is the fallback if the event ever changes shape.
	if got := PauseFromText(res.Error); got != PauseUsageLimit {
		t.Errorf("PauseFromText(%q) = %q", res.Error, got)
	}
	// Every subscription run reports this event. Most of them aren't at a limit.
	for _, status := range []string{"allowed", "allowed_warning"} {
		line := `{"type":"rate_limit_event","rate_limit_info":{"status":"` + status + `"}}`
		if u := newClaude().Parse([]byte(line)); u.Pause != "" {
			t.Errorf("%s paused the agent", status)
		}
	}
}

// A crash loses a run's spend from the CLI's totals. The next run's cost must
// be only its own.
func TestClaudeCrashThenResume(t *testing.T) {
	marks := Usage{}
	_, r0, _ := replay(t, newClaude(), "claude_crash_0")
	d0 := AdvanceMarks(marks, r0.Cumulative)
	first := d0["claude-sonnet-4-5"].USD
	if first <= 0 {
		t.Fatal("first run has no cost")
	}
	_, r1, _ := replay(t, newClaude(), "claude_crash_1")
	if r1 != nil {
		t.Fatalf("SIGKILL should leave no result, got %+v", r1)
	}
	_, r2, _ := replay(t, newClaude(), "claude_crash_2")
	d2 := AdvanceMarks(marks, r2.Cumulative)
	if got := d2["claude-sonnet-4-5"].USD; !near(got, first) {
		t.Errorf("resumed run should cost one response (%v), got %v", first, got)
	}
	if got := d2["claude-sonnet-4-5"].Input; got != 100 {
		t.Errorf("resumed run should add 100 input tokens, got %d", got)
	}
}

func TestAdvanceMarksNeverLowers(t *testing.T) {
	marks := Usage{"m": {Input: 500, USD: 5}}
	if d := AdvanceMarks(marks, Usage{"m": {}}); len(d) != 0 {
		t.Errorf("zeroed totals must add nothing: %+v", d)
	}
	if marks["m"].Input != 500 || marks["m"].USD != 5 {
		t.Errorf("marks moved down: %+v", marks["m"])
	}
	d := AdvanceMarks(marks, Usage{"m": {Input: 700, USD: 7}})
	if d["m"].Input != 200 || !near(d["m"].USD, 2) {
		t.Errorf("delta: %+v", d["m"])
	}
}

// Recorded across a resume: Codex's usage is cumulative for the thread.
func TestCodexCumulative(t *testing.T) {
	model := "gpt-test"
	p := func() Parser { return codexAdapter{}.Parser(model) }
	marks := Usage{}
	ups, r1, _ := replay(t, p(), "codex_first")
	if !r1.OK || session(ups) == "" {
		t.Fatalf("%+v session=%q", r1, session(ups))
	}
	first := r1.Cumulative[model]
	if first.Input != 60 || first.CacheRead != 40 || first.Output != 7 {
		t.Errorf("input should exclude cached: %+v", first)
	}
	AdvanceMarks(marks, r1.Cumulative)
	_, r2, _ := replay(t, p(), "codex_resume")
	d := AdvanceMarks(marks, r2.Cumulative)
	if d[model].Input != 60 || d[model].Output != 7 {
		t.Errorf("resumed turn should add one response: %+v", d[model])
	}
}

func TestCodexToolAndFailure(t *testing.T) {
	ups, res, _ := replay(t, codexAdapter{}.Parser("m"), "codex_tool")
	k := kinds(ups)
	if k["tool_call"] != 1 || k["tool_result"] != 1 || k["text"] != 1 || !res.OK {
		t.Errorf("events: %v result %+v", k, res)
	}
	ups, res, _ = replay(t, codexAdapter{}.Parser("m"), "codex_fail")
	if res != nil {
		t.Errorf("recorded run never ended: %+v", res)
	}
	retries := 0
	for _, u := range ups {
		if u.Retry != "" {
			retries++
		}
	}
	if retries == 0 {
		t.Error("reconnect errors should count as retries")
	}
}

func TestAgy(t *testing.T) {
	p := func() Parser { return agyAdapter{}.Parser("gemini-test") }
	ups, res, live := replay(t, p(), "agy_first")
	k := kinds(ups)
	if !res.OK || session(ups) == "" || k["text"] != 1 || k["delta"] != 1 {
		t.Fatalf("result %+v events %v", res, k)
	}
	if u := res.Cumulative["gemini-test"]; u.Input != 60 || u.Output != 9 || u.CacheRead != 40 {
		t.Errorf("usage: %+v", u)
	}
	if u := live["gemini-test"]; u.Input != 60 || u.Output != 9 {
		t.Errorf("live: %+v", u)
	}
	marks := Usage{}
	AdvanceMarks(marks, res.Cumulative)
	_, r2, _ := replay(t, p(), "agy_resume")
	if d := AdvanceMarks(marks, r2.Cumulative); d["gemini-test"].Input != 60 {
		t.Errorf("resume should add one turn: %+v", d)
	}
	_, res, _ = replay(t, p(), "agy_fakekey")
	if res.OK || !strings.Contains(res.Error, "API key not valid") {
		t.Errorf("invalid key: %+v", res)
	}
	_, res, _ = replay(t, p(), "agy_noauth")
	if res.OK || !strings.Contains(res.Error, "authentication") {
		t.Errorf("no auth: %+v", res)
	}
	if !(agyAdapter{}).LingersAfterResult() {
		t.Error("agy hangs after an auth failure, so the run must end it")
	}
}

func TestAgyTools(t *testing.T) {
	p := func() Parser { return agyAdapter{}.Parser("m") }
	ups, res, live := replay(t, p(), "agy_tool")
	var call, result *Event
	for _, u := range ups {
		for i := range u.Events {
			switch u.Events[i].Kind {
			case "tool_call":
				call = &u.Events[i]
			case "tool_result":
				result = &u.Events[i]
			}
		}
	}
	if call == nil || call.Tool != "run_command" || !strings.Contains(call.Input, "CommandLine") {
		t.Errorf("tool call: %+v", call)
	}
	if result == nil || result.ToolID != call.ToolID || !strings.Contains(result.Text, "from-agy") {
		t.Errorf("tool output should reach the feed: %+v", result)
	}
	if k := kinds(ups); k["tool_call"] != 1 || k["tool_result"] != 1 {
		t.Errorf("one step, announced once: %v", k)
	}
	// Per-step usage must add up to the run's total.
	if u := live["m"]; u.Input != res.Cumulative["m"].Input || u.Output != res.Cumulative["m"].Output {
		t.Errorf("live %+v, result %+v", u, res.Cumulative["m"])
	}
	// Exit 0 and SUCCESS, but the tool never ran.
	_, res, _ = replay(t, p(), "agy_denied")
	if !res.OK || len(res.Denials) == 0 {
		t.Errorf("a soft denial should be counted: %+v", res)
	}
}

// Junk on stdout must never break a run.
func TestParsersIgnoreJunk(t *testing.T) {
	for _, p := range []Parser{newClaude(), codexAdapter{}.Parser(""), agyAdapter{}.Parser("")} {
		for _, line := range []string{"", "not json", "{", "[]", `{"type":5}`, `{"event":null}`} {
			if u := p.Parse([]byte(line)); u.Result != nil {
				t.Errorf("%q produced a result", line)
			}
		}
	}
}

func TestCommands(t *testing.T) {
	argv, stdin := claudeAdapter{}.Command(Spec{Mode: ModeAsk, Model: "m", Prompt: "hi", Session: "s", MCPURL: "http://x/mcp", MCPToken: "tok", MaxUSD: 2})
	joined := strings.Join(argv, " ")
	for _, want := range []string{"--setting-sources=user", "--strict-mcp-config", "--session-id=s", "--max-budget-usd=2.0000",
		`"timeout":86400000`, "--permission-prompt-tool=mcp__claudia__approve", "--permission-mode=manual", "Bearer tok"} {
		if !strings.Contains(joined, want) {
			t.Errorf("claude argv lacks %s: %s", want, joined)
		}
	}
	if stdin != "hi" || strings.Contains(joined, " hi") {
		t.Error("the prompt belongs on stdin")
	}
	argv, _ = claudeAdapter{}.Command(Spec{Mode: ModeFull, Session: "s", Resume: true})
	if !strings.Contains(strings.Join(argv, " "), "--resume=s") {
		t.Error("resume flag missing")
	}
	argv, stdin = codexAdapter{}.Command(Spec{Model: "m", Prompt: "hi", Session: "t", Resume: true})
	if got := strings.Join(argv, " "); !strings.HasPrefix(got, "codex exec resume --json") || !strings.HasSuffix(got, "t -") || stdin != "hi" {
		t.Errorf("codex resume argv: %s", got)
	}
	argv, _ = agyAdapter{}.Command(Spec{Preset: "gemini", Mode: ModeFull, Prompt: "hi", Session: "c", Resume: true})
	got := strings.Join(argv, " ")
	for _, want := range []string{"--conversation c", `"modelProvider":"gemini"`, "--dangerously-skip-permissions"} {
		if !strings.Contains(got, want) {
			t.Errorf("agy argv lacks %s: %s", want, got)
		}
	}
}

func TestModes(t *testing.T) {
	if err := ValidMode("codex", "openai", ModeAsk); err == nil {
		t.Error("Codex is full auto only")
	}
	if err := ValidMode("claude", "gateway", ModeReviewed); err == nil {
		t.Error("auto mode isn't offered on generic gateways")
	}
	if err := ValidMode("claude", "anthropic", ModeReviewed); err != nil {
		t.Error(err)
	}
	if err := ValidMode("agy", "gemini", ModeAsk); err == nil {
		t.Error("agy has no human approval path")
	}
	if err := ValidMode("nope", "", ModeFull); err == nil {
		t.Error("unknown CLI")
	}
}

func TestPauseFromText(t *testing.T) {
	// Real wording from OpenAI and Google, as seen through the CLIs.
	_, res, _ := replay(t, agyAdapter{}.Parser(""), "agy_fakekey")
	cases := map[string]string{
		"unexpected status 401 Unauthorized: Incorrect API key provided: x": "authentication failed",
		res.Error:                                 "authentication failed",
		"authentication failed or timed out":      "authentication failed",
		"insufficient_quota: you exceeded it":     "billing problem",
		"Your credit balance is too low":          "billing problem",
		"unexpected status 429 Too Many Requests": "rate limited",
		"the build failed on line 3":              "",
		"":                                        "",
	}
	for text, want := range cases {
		if got := PauseFromText(text); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}
