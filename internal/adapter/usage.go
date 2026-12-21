package adapter

// BasisUnknown is the Tokens.Basis of a USD figure the CLI couldn't really know.
const BasisUnknown = "unknown"

// Tokens counts usage for one model. USD is only set when the CLI reported it.
// Input excludes cached input, so each field is priced at its own rate.
type Tokens struct {
	Input      int64   `json:"input"`
	Output     int64   `json:"output"`
	CacheRead  int64   `json:"cache_read"`
	CacheWrite int64   `json:"cache_write"`
	USD        float64 `json:"usd,omitempty"`
	Basis      string  `json:"basis,omitempty"` // Claude Code's costBasis: list, managed or unknown
}

// Total is every token, of any kind.
func (t Tokens) Total() int64 { return t.Input + t.Output + t.CacheRead + t.CacheWrite }

func (t Tokens) plus(o Tokens) Tokens {
	t.Input += o.Input
	t.Output += o.Output
	t.CacheRead += o.CacheRead
	t.CacheWrite += o.CacheWrite
	t.USD += o.USD
	if o.Basis != "" {
		t.Basis = o.Basis
	}
	return t
}

// Usage is token counts by model.
type Usage map[string]Tokens

// Sum adds up every model.
func (u Usage) Sum() Tokens {
	var sum Tokens
	for _, t := range u {
		sum = sum.plus(t)
	}
	return sum
}

// Total is every token of every model.
func (u Usage) Total() int64 { return u.Sum().Total() }

// Add folds other into u.
func (u Usage) Add(other Usage) {
	for model, t := range other {
		u[model] = u[model].plus(t)
	}
}

// AdvanceMarks returns what a run added, given the session's high-water marks,
// and moves the marks up. Every CLI reports session-wide totals, so a run's own
// usage is the difference. Marks never go down, because a crash can report
// zeros and a resume can restore less than was actually spent.
func AdvanceMarks(marks, cumulative Usage) Usage {
	delta := Usage{}
	for model, c := range cumulative {
		m := marks[model]
		d := Tokens{
			Input:      max(c.Input-m.Input, 0),
			Output:     max(c.Output-m.Output, 0),
			CacheRead:  max(c.CacheRead-m.CacheRead, 0),
			CacheWrite: max(c.CacheWrite-m.CacheWrite, 0),
			USD:        max(c.USD-m.USD, 0),
			Basis:      c.Basis,
		}
		if d.Total() > 0 || d.USD > 0 {
			delta[model] = d
		}
		marks[model] = Tokens{
			Input:      max(c.Input, m.Input),
			Output:     max(c.Output, m.Output),
			CacheRead:  max(c.CacheRead, m.CacheRead),
			CacheWrite: max(c.CacheWrite, m.CacheWrite),
			USD:        max(c.USD, m.USD),
		}
	}
	return delta
}
