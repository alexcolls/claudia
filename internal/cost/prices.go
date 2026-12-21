package cost

// checkedAt is when defaults was last compared with the providers' pricing pages.
const checkedAt = "2026-11-04"

// defaults go stale, which is why the UI shows each price's date and lets the owner edit
// it. Gemini's published increases are already included (Dec 2026 and Jan 2027), since a
// budget that runs slightly high is safer than one that quietly undercounts.
var defaults = []Price{
	{Model: "claude-fable-5-1", Input: 10, Output: 50, CacheRead: 0.25, CacheWrite: 12.5},
	{Model: "claude-opus-5-5", Input: 4, Output: 20, CacheRead: 0.20, CacheWrite: 5},
	{Model: "claude-sonnet-5-5", Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2.5},
	{Model: "claude-haiku-5-5", Input: 0.10, Output: 0.50, CacheRead: 0.01, CacheWrite: 0.125}, // prompts up to 100k tokens
	{Model: "claude-sonnet-4-5", Input: 3, Output: 15, CacheRead: 0.30, CacheWrite: 3.75},
	{Model: "gpt-6.1-sol", Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2},
	{Model: "gpt-6.1-terra", Input: 1, Output: 5, CacheRead: 0.05, CacheWrite: 1},
	{Model: "gpt-6-luna", Input: 0.10, Output: 0.50, CacheRead: 0.01, CacheWrite: 0.10},
	{Model: "gpt-5.3-codex", Input: 1.75, Output: 14, CacheRead: 0.175, CacheWrite: 1.75},
	{Model: "gemini-4-argon", Input: 4, Output: 20, CacheRead: 0.20},
	{Model: "gemini-3.8-flash", Input: 1.50, Output: 7.50, CacheRead: 0.15},
	{Model: "gemini-3.5-flash-lite", Input: 0.30, Output: 2.50, CacheRead: 0.03},
}

// Defaults returns the prices a new installation starts with.
func Defaults() []Price {
	out := make([]Price, len(defaults))
	for i, p := range defaults {
		p.CheckedAt = checkedAt
		out[i] = p
	}
	return out
}
