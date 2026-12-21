// Package cost prices token usage. Every figure is an estimate: even a CLI's own is
// computed client-side.
package cost

import "github.com/alexcolls/claudia/internal/adapter"

// How a run's USD figure was reached, from most to least trustworthy.
const (
	StateReported     = "reported"     // the CLI's own figure
	StatePriced       = "priced"       // tokens times the price table
	StateEstimated    = "estimated"    // no usable result: tokens seen in the stream
	StateUnpriced     = "unpriced"     // no price known for at least one model
	StateSubscription = "subscription" // tokens only: a plan, not per-token billing
)

// Price is USD per million tokens.
type Price struct {
	Model      string  `json:"model"`
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cache_read"`
	CacheWrite float64 `json:"cache_write"`
	CheckedAt  string  `json:"checked_at"`
}

// Of prices one model's tokens.
func (p Price) Of(t adapter.Tokens) float64 {
	return (float64(t.Input)*p.Input + float64(t.Output)*p.Output +
		float64(t.CacheRead)*p.CacheRead + float64(t.CacheWrite)*p.CacheWrite) / 1e6
}

// Table is prices by model.
type Table map[string]Price

// Estimate prices usage from the table alone. Unknown models count as zero, which is
// why dispatch refuses them while a USD budget is active.
func (tbl Table) Estimate(u adapter.Usage) float64 {
	var total float64
	for model, t := range u {
		total += tbl[model].Of(t)
	}
	return total
}

// Model prices one model's part of a run: the CLI's own figure if it has one, or else
// the table's.
func (tbl Table) Model(model string, t adapter.Tokens) float64 {
	if t.USD > 0 && t.Basis != adapter.BasisUnknown {
		return t.USD
	}
	return tbl[model].Of(t)
}

// Settled is the final accounting for a run.
type Settled struct {
	Usage adapter.Usage
	USD   float64
	State string
}

// Settle decides a run's cost. res is nil when the CLI never reported a result.
// delta is what the result added and live is what the stream showed.
//
// A result that isn't a success can undercount: Claude Code reports zero for a
// response it aborted, or for a crash. In that case the stream's count wins if
// it's larger, and the run is flagged as estimated.
func Settle(res *adapter.Result, delta, live adapter.Usage, subscription bool, prices Table) Settled {
	usage, estimated := delta, false
	if res == nil || (!res.OK && live.Total() > delta.Total()) {
		usage, estimated = live, true
	}
	s := Settled{Usage: usage}
	if subscription {
		s.State = StateSubscription
		return s
	}
	unpriced, priced := false, false
	for model, t := range usage {
		if !estimated && t.USD > 0 && t.Basis != adapter.BasisUnknown {
			s.USD += t.USD
			continue
		}
		p, ok := prices[model]
		if !ok {
			unpriced = unpriced || t.Total() > 0
			continue
		}
		s.USD += p.Of(t)
		priced = true
	}
	switch {
	case unpriced:
		s.State = StateUnpriced
	case estimated:
		s.State = StateEstimated
	case priced:
		s.State = StatePriced
	default:
		s.State = StateReported
	}
	return s
}
