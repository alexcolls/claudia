package farm

import (
	"strings"
	"testing"

	"github.com/alexcolls/claudia/internal/adapter"
	"github.com/alexcolls/claudia/internal/cost"
	"github.com/alexcolls/claudia/internal/store"
)

func TestBudgets(t *testing.T) {
	f, st := testFarm(t)
	openai := addCredential(t, st, "openai", "CODEX_API_KEY")
	anthropic := addCredential(t, st, "anthropic", "ANTHROPIC_API_KEY")
	known := addAgent(t, st, store.Agent{Name: "known", CLI: "codex", Mode: adapter.ModeFull, CredentialID: openai, Model: "gpt-6.1-sol"})
	unknown := addAgent(t, st, store.Agent{Name: "unknown", CLI: "codex", Mode: adapter.ModeFull, CredentialID: openai, Model: "gpt-unknown"})
	claude := addAgent(t, st, store.Agent{Name: "claude", CLI: "claude", Mode: adapter.ModeFull, CredentialID: anthropic})
	sub := addAgent(t, st, store.Agent{Name: "sub", CLI: "claude", Mode: adapter.ModeFull})
	// No budget set: nothing to protect yet.
	if why := f.priceBlock(unknown); why != "" {
		t.Errorf("no budget, no block: %s", why)
	}
	if err := st.SetSetting(store.SettingBudgetDailyUSD, "1"); err != nil {
		t.Fatal(err)
	}
	if why := f.priceBlock(unknown); why == "" {
		t.Error("an unpriced model must be blocked while a budget is active")
	}
	for _, ag := range []store.Agent{known, claude, sub} {
		if why := f.priceBlock(ag); why != "" {
			t.Errorf("%s shouldn't be blocked: %s", ag.Name, why)
		}
	}
	if why := f.budgetBlock(); why != "" {
		t.Errorf("nothing spent yet: %s", why)
	}
	run, err := st.StartRun(known, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRun(run, store.RunResult{Cost: cost.Settled{USD: 1.5}}, nil); err != nil {
		t.Fatal(err)
	}
	if why := f.budgetBlock(); !strings.Contains(why, "Daily budget") {
		t.Errorf("want a daily block, got %q", why)
	}
	if why := f.DispatchBlock(); why == "" {
		t.Error("the queue should stop at the cap")
	}
	if err := st.SetSetting(store.SettingBudgetDailyUSD, "0"); err != nil {
		t.Fatal(err)
	}
	if why := f.budgetBlock(); why != "" {
		t.Errorf("no cap now: %q", why)
	}
	f.minFree = 1 << 62
	if why := f.DispatchBlock(); !strings.Contains(why, "disk") {
		t.Errorf("low disk should stop dispatch: %q", why)
	}
	f.minFree = 0
	if why := f.DispatchBlock(); why != "" {
		t.Errorf("nothing should block: %q", why)
	}
	if err := st.SetSetting(store.SettingQueuePaused, "1"); err != nil {
		t.Fatal(err)
	}
	if why := f.DispatchBlock(); why == "" {
		t.Error("a paused queue blocks dispatch")
	}
	known.DailyBudgetUSD = 1
	if why := f.agentBudgetBlock(known); why == "" {
		t.Error("agent budget should block")
	}
	claude.DailyBudgetUSD = 1
	if why := f.agentBudgetBlock(claude); why != "" {
		t.Errorf("another agent's spend doesn't count: %q", why)
	}
}
