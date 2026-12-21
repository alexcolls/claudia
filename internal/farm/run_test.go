package farm

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/alexcolls/claudia/internal/adapter"
	"github.com/alexcolls/claudia/internal/docker"
	"github.com/alexcolls/claudia/internal/store"
)

func TestVerdict(t *testing.T) {
	ok, failed := &adapter.Result{OK: true}, &adapter.Result{Error: "boom"}
	capped := &adapter.Result{Reason: adapter.ReasonBudget, Error: "over budget"}
	cases := []struct {
		name     string
		res      *adapter.Result
		stop     string
		exitCode int
		stderr   string
		status   string
		err      string // part of it
	}{
		{"success", ok, "", 0, "", store.RunSucceeded, ""},
		{"finished before the stop took effect", ok, store.RunStopped, 0, "", store.RunSucceeded, ""},
		{"owner's stop", failed, store.RunStopped, 130, "", store.RunStopped, "owner"},
		{"budget stop", nil, store.RunBudgetStopped, 130, "", store.RunBudgetStopped, "budget cap"},
		{"work time used up", failed, store.RunTimedOut, 130, "", store.RunTimedOut, "60 second"},
		{"timeout", failed, "", docker.TimedOut, "", store.RunTimedOut, "60 second"},
		{"timeout that had to kill", nil, "", docker.Killed, "", store.RunTimedOut, "60 second"},
		{"killed after a result", failed, "", docker.Killed, "", store.RunFailed, "boom"},
		{"per-run cap", capped, "", 1, "", store.RunBudgetStopped, "per-run"},
		{"failure", failed, "", 1, "ignored", store.RunFailed, "boom"},
		{"no result", nil, "", 1, "warning\nfatal: bad flag\n", store.RunFailed, "fatal: bad flag"},
		{"no result and no stderr", nil, "", 3, "", store.RunFailed, "code 3"},
	}
	for _, c := range cases {
		o := verdict(c.res, c.stop, c.exitCode, c.stderr, 60)
		if o.status != c.status || !strings.Contains(o.err, c.err) || (o.err == "") != (c.err == "") {
			t.Errorf("%s: got %s %q", c.name, o.status, o.err)
		}
		if o.perRunCap != (c.res == capped) {
			t.Errorf("%s: perRunCap = %v", c.name, o.perRunCap)
		}
	}
}

func TestLineReaderLongLines(t *testing.T) {
	long := strings.Repeat("x", 3<<20) // past Scanner's limit and the reader's buffer
	input := long + "\nshort\nlast"
	lines := newLineReader(strings.NewReader(input))
	got, err := lines.next()
	if err != nil || len(got) != len(long)+1 {
		t.Fatalf("long line: %d %v", len(got), err)
	}
	got, _ = lines.next()
	if string(got) != "short\n" {
		t.Errorf("next line: %q", got)
	}
	got, err = lines.next()
	if string(got) != "last" || !errors.Is(err, io.EOF) {
		t.Errorf("last line: %q %v", got, err)
	}
}
