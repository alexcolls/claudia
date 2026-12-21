package farm

import (
	"context"
	"encoding/json"
	"log"
	"regexp"
	"time"

	"github.com/alexcolls/claudia/internal/docker"
)

// SignIn returns who a subscription agent is signed in as. If it isn't, it returns the
// link `claude auth login` is showing in its terminal, if any: that's too long to
// copy out of a wrapped terminal, especially on a phone. The link holds no secret, and
// the sign-in itself still happens on Anthropic's page and in the CLI.
func (f *Farm) SignIn(ctx context.Context, agentID int64) (account, link string, err error) {
	if err := f.PrepareContainer(ctx, agentID); err != nil {
		return "", "", err
	}
	if account = f.checkAccount(ctx, agentID); account != "" {
		return account, "", nil
	}
	screen, err := docker.Screen(ctx, agentID)
	if err != nil {
		return "", "", nil // nobody has opened the terminal yet
	}
	return "", signinURL(screen), nil
}

// signedInCheck confirms a subscription agent has signed in, before a run fails
// with something less clear.
func (f *Farm) signedInCheck(agentID int64) string {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := f.agents.Ensure(ctx, agentID); err != nil {
		return "Couldn't start the container: " + err.Error()
	}
	if f.checkAccount(ctx, agentID) == "" {
		return "This agent isn't signed in. Open its Terminal tab and tap Sign in."
	}
	return ""
}

// checkAccount asks the CLI who the agent is signed in as, and remembers the answer
// for the agent list, which can't afford a docker exec per agent. "" means not signed
// in. A failed exec says nothing about the login, so it leaves the saved answer alone.
func (f *Farm) checkAccount(ctx context.Context, agentID int64) string {
	out, err := docker.Output(docker.Exec(ctx, agentID, "", nil, "claude", "auth", "status", "--json"))
	if err != nil {
		return ""
	}
	account := accountLabel(out)
	if err := f.store.SetAgentAccount(agentID, account); err != nil {
		log.Printf("agent %d: saving its account: %v", agentID, err)
	}
	return account
}

// accountLabel names a login from `claude auth status --json`.
func accountLabel(status string) string {
	var st struct {
		LoggedIn bool   `json:"loggedIn"`
		Email    string `json:"email"`
		Plan     string `json:"subscriptionType"`
	}
	if json.Unmarshal([]byte(status), &st) != nil || !st.LoggedIn {
		return ""
	}
	switch {
	case st.Email == "":
		return "signed in"
	case st.Plan == "":
		return st.Email
	}
	return st.Email + " (" + st.Plan + ")"
}

// signinRe only matches Anthropic's sign-in pages. Anything running in the container
// can print to this terminal, so a looser match would let a hijacked agent put a
// phishing link in front of the owner.
var signinRe = regexp.MustCompile(`https://(?:claude\.com|claude\.ai|platform\.claude\.com|console\.anthropic\.com)/\S*oauth/authorize\?\S+`)

// signinURL finds the newest sign-in link on a terminal screen.
func signinURL(screen string) string {
	m := signinRe.FindAllString(screen, -1)
	if len(m) == 0 {
		return ""
	}
	return m[len(m)-1]
}
