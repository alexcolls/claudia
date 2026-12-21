package adapter

import "strings"

// Reasons an agent is paused until its owner steps in.
const (
	PauseUsageLimit  = "usage limit reached" // a subscription is out of quota
	PauseAuth        = "authentication failed"
	PauseBilling     = "billing problem"
	PauseRateLimited = "rate limited"
)

// PauseFromCategory says whether a CLI's error category needs the owner rather than a task
// retry. It returns the reason, or "" if a retry is fine.
func PauseFromCategory(category string) string {
	switch category {
	case "authentication_failed", "oauth_org_not_allowed", "cloud_credential_error":
		return PauseAuth
	case "billing_error", "account_on_hold":
		return PauseBilling
	case "rate_limit":
		return PauseRateLimited
	}
	return ""
}

// PauseFromText does the same for CLIs that report no error category. The strings
// are from real responses: OpenAI's 401 through Codex and Google's 400 through agy.
func PauseFromText(text string) string {
	t := strings.ToLower(text)
	switch {
	case strings.Contains(t, "hit your limit"), strings.Contains(t, "usage limit reached"):
		return PauseUsageLimit
	case strings.Contains(t, "401 unauthorized"), strings.Contains(t, "incorrect api key"), strings.Contains(t, "api key not valid"),
		strings.Contains(t, "invalid api key"), strings.Contains(t, "authentication failed"), strings.Contains(t, "authentication required"):
		return PauseAuth
	case strings.Contains(t, "insufficient_quota"), strings.Contains(t, "credit balance"), strings.Contains(t, "billing"):
		return PauseBilling
	case strings.Contains(t, "429 too many"), strings.Contains(t, "rate limit"), strings.Contains(t, "resource_exhausted"):
		return PauseRateLimited
	}
	return ""
}
