package farm

import (
	"fmt"
	"log"
	"time"

	"github.com/alexcolls/claudia/internal/adapter"
	"github.com/alexcolls/claudia/internal/store"
)

// Budget is estimated spend against the owner's caps. A cap of zero isn't set.
type Budget struct {
	SpentToday float64 `json:"spent_today"`
	SpentMonth float64 `json:"spent_month"`
	DailyUSD   float64 `json:"budget_daily_usd"`
	MonthlyUSD float64 `json:"budget_monthly_usd"`
}

// Budget returns spend across every agent. In-flight runs count, as estimates.
func (f *Farm) Budget() Budget {
	return Budget{
		SpentToday: f.spentSince(dayStart(), 0),
		SpentMonth: f.spentSince(monthStart(), 0),
		DailyUSD:   f.store.SettingFloat(store.SettingBudgetDailyUSD),
		MonthlyUSD: f.store.SettingFloat(store.SettingBudgetMonthlyUSD),
	}
}

// spentSince sums an agent's spend, or everyone's with ID 0.
func (f *Farm) spentSince(since, agentID int64) float64 {
	usd, err := f.store.SpentSince(since, agentID)
	if err != nil {
		log.Printf("reading spend: %v", err)
	}
	return usd
}

func dayStart() int64 {
	t := time.Now()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location()).Unix()
}

func monthStart() int64 {
	t := time.Now()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location()).Unix()
}

// budgetBlock says why nothing new can start, if anything stops it.
func (f *Farm) budgetBlock() string {
	if why := f.capReached("Daily", f.store.SettingFloat(store.SettingBudgetDailyUSD), dayStart(), 0); why != "" {
		return why
	}
	return f.capReached("Monthly", f.store.SettingFloat(store.SettingBudgetMonthlyUSD), monthStart(), 0)
}

func (f *Farm) agentBudgetBlock(ag store.Agent) string {
	return f.capReached("Agent's daily", ag.DailyBudgetUSD, dayStart(), ag.ID)
}

// capReached says so if spend since a time has reached a cap. A cap of zero isn't set.
func (f *Farm) capReached(name string, limit float64, since, agentID int64) string {
	if limit <= 0 {
		return ""
	}
	if spent := f.spentSince(since, agentID); spent >= limit {
		return fmt.Sprintf("%s budget reached ($%.2f of $%.2f)", name, spent, limit)
	}
	return ""
}

// priceBlock refuses an agent whose spend can't be measured while a USD budget
// is active: unpriced usage would never count against the cap.
func (f *Farm) priceBlock(ag store.Agent) string {
	cli, _ := adapter.For(ag.CLI)
	if ag.Subscription() || cli.ReportsUSD(ag.Preset) || !f.anyUSDBudget(ag) {
		return ""
	}
	prices, err := f.store.Prices()
	if err != nil {
		return "Couldn't read the price table"
	}
	if _, ok := prices[ag.Model]; !ok {
		return fmt.Sprintf("No price for model %q, so its spend can't count against your budget. Add one in Settings.", ag.Model)
	}
	return ""
}

// anyUSDBudget says a USD cap is in force, which makes unpriced usage a blind spot.
func (f *Farm) anyUSDBudget(ag store.Agent) bool {
	return ag.DailyBudgetUSD > 0 || ag.MaxRunUSD > 0 ||
		f.store.SettingFloat(store.SettingBudgetDailyUSD) > 0 || f.store.SettingFloat(store.SettingBudgetMonthlyUSD) > 0
}

// agentBlock says why one agent can't start right now, if anything stops it.
func (f *Farm) agentBlock(ag store.Agent) string {
	if why := f.agentBudgetBlock(ag); why != "" {
		return why
	}
	return f.priceBlock(ag)
}

// EnforceBudgets stops whatever a cap applies to. Runs save live usage, so
// the spend it reads includes in-flight estimates.
func (f *Farm) EnforceBudgets() {
	if f.budgetBlock() != "" {
		f.StopAll(store.RunBudgetStopped)
		return
	}
	for _, id := range f.runningAgents() {
		if ag, err := f.store.Agent(id); err == nil && f.agentBudgetBlock(ag) != "" {
			f.Stop(id, store.RunBudgetStopped)
		}
	}
}
