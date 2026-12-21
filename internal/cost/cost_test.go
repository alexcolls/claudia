package cost

import (
	"math"
	"testing"

	"github.com/alexcolls/claudia/internal/adapter"
)

func TestSettleStates(t *testing.T) {
	prices := Table{"m": {Input: 10, Output: 20}}
	ok := &adapter.Result{OK: true}
	cases := []struct {
		name  string
		res   *adapter.Result
		delta adapter.Usage
		live  adapter.Usage
		sub   bool
		state string
		usd   float64
	}{
		{"CLI's figure", ok, adapter.Usage{"m": {Input: 1e6, USD: 3, Basis: "list"}}, nil, false, StateReported, 3},
		{"unknown basis uses the table", ok, adapter.Usage{"m": {Input: 1e6, USD: 99, Basis: "unknown"}}, nil, false, StatePriced, 10},
		{"no USD from the CLI", ok, adapter.Usage{"m": {Input: 1e6, Output: 1e6}}, nil, false, StatePriced, 30},
		{"unknown model is not $0", ok, adapter.Usage{"x": {Input: 5}}, nil, false, StateUnpriced, 0},
		{"subscription", ok, adapter.Usage{"m": {Input: 5, USD: 3, Basis: "list"}}, nil, true, StateSubscription, 0},
		{"no result", nil, adapter.Usage{}, adapter.Usage{"m": {Input: 1e6}}, false, StateEstimated, 10},
		{"failed, stream larger", &adapter.Result{}, adapter.Usage{}, adapter.Usage{"m": {Input: 1e6}}, false, StateEstimated, 10},
		{"failed, result larger", &adapter.Result{}, adapter.Usage{"m": {Input: 2e6, USD: 7, Basis: "list"}}, adapter.Usage{"m": {Input: 1e6}}, false, StateReported, 7},
	}
	for _, c := range cases {
		s := Settle(c.res, c.delta, c.live, c.sub, prices)
		if s.State != c.state || math.Abs(s.USD-c.usd) > 1e-9 {
			t.Errorf("%s: got %s $%v, want %s $%v", c.name, s.State, s.USD, c.state, c.usd)
		}
	}
}

// What a model's row shows has to match how the whole run was priced.
func TestTableModel(t *testing.T) {
	prices := Table{"m": {Input: 10}}
	for _, c := range []struct {
		name, model string
		tokens      adapter.Tokens
		want        float64
	}{
		{"CLI's figure", "m", adapter.Tokens{Input: 1e6, USD: 3, Basis: "list"}, 3},
		{"unknown basis uses the table", "m", adapter.Tokens{Input: 1e6, USD: 99, Basis: adapter.BasisUnknown}, 10},
		{"no USD from the CLI", "m", adapter.Tokens{Input: 1e6}, 10},
		{"unknown model", "x", adapter.Tokens{Input: 1e6}, 0},
	} {
		if got := prices.Model(c.model, c.tokens); got != c.want {
			t.Errorf("%s: got $%v, want $%v", c.name, got, c.want)
		}
	}
}
