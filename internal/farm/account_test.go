package farm

import (
	"strings"
	"testing"
)

func TestAccountLabel(t *testing.T) {
	for _, c := range []struct{ status, want string }{
		{`{"loggedIn":true,"authMethod":"claude.ai","email":"one@example.com","subscriptionType":"max"}`, "one@example.com (max)"},
		{`{"loggedIn":true,"email":"one@example.com"}`, "one@example.com"},
		{`{"loggedIn":true}`, "signed in"},
		{`{"loggedIn":false,"authMethod":"none"}`, ""},
		{`not json`, ""},
	} {
		if got := accountLabel(c.status); got != c.want {
			t.Errorf("accountLabel(%s) = %q, want %q", c.status, got, c.want)
		}
	}
}

func TestSigninURL(t *testing.T) {
	const link = "https://claude.com/cai/oauth/authorize?code=true&client_id=x&code_challenge=y&state=z"
	screen := "Opening browser to sign in…\nIf the browser didn't open, visit: " + link + "\n\nPaste code here if prompted >\n"
	if got := signinURL(screen); got != link {
		t.Errorf("got %q", got)
	}
	if got := signinURL(screen + "visit: https://claude.com/cai/oauth/authorize?state=newer\n"); !strings.HasSuffix(got, "state=newer") {
		t.Errorf("the newest link should win: %q", got)
	}
	// Anything in the container can print to this screen.
	for _, spoof := range []string{
		"https://evil.example/oauth/authorize?x=1",
		"https://claude.com.evil.example/oauth/authorize?x=1",
		"https://evil.example/claude.com/oauth/authorize?x=1",
		"https://claude.com@evil.example/oauth/authorize?x=1",
		"http://claude.com/oauth/authorize?x=1",
		"https://claude.com/somewhere-else?x=1",
	} {
		if got := signinURL("visit: " + spoof + "\n"); got != "" {
			t.Errorf("offered %q", got)
		}
	}
}
