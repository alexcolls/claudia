package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/alexcolls/claudia/internal/adapter"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	return openStore(t, t.TempDir())
}

func openStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// A database from v0.3 has no account column, and opening one twice must also work.
func TestAgentAccountColumnMigrates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`CREATE TABLE agents (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE NOT NULL, cli TEXT NOT NULL, model TEXT NOT NULL DEFAULT '',
		mode TEXT NOT NULL, allowed_tools TEXT NOT NULL DEFAULT '', credential_id INTEGER, accepts_queue INTEGER NOT NULL DEFAULT 1, token TEXT NOT NULL,
		max_run_usd REAL NOT NULL DEFAULT 0, daily_budget_usd REAL NOT NULL DEFAULT 0, run_limit_sec INTEGER NOT NULL DEFAULT 3600,
		pause_reason TEXT NOT NULL DEFAULT '', session TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
		INSERT INTO agents(name,cli,mode,token,created_at) VALUES('old','claude','full','t',1)`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	for range 2 {
		db, err := openDB(path)
		if err != nil {
			t.Fatal(err)
		}
		var account string
		if err := db.QueryRow(`SELECT account FROM agents WHERE name='old'`).Scan(&account); err != nil || account != "" {
			t.Errorf("account = %q, %v", account, err)
		}
		db.Close()
	}
}

func cred(t *testing.T, s *Store, name, preset string, env map[string]string) int64 {
	t.Helper()
	id, err := s.AddCredential(name, preset, Bundle{Env: env})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func apiAgent(t *testing.T, s *Store, name, cli, mode string, credID int64, model string) Agent {
	t.Helper()
	ag := Agent{Name: name, CLI: cli, Mode: mode, CredentialID: credID, Model: model, AcceptsQueue: true}
	if err := s.CreateAgent(&ag); err != nil {
		t.Fatal(err)
	}
	return ag
}

func TestClaudeTokensAreRejected(t *testing.T) {
	s := testStore(t)
	for _, env := range []map[string]string{
		{"CLAUDE_CODE_OAUTH_TOKEN": "anything"},
		{"ANTHROPIC_API_KEY": "sk-ant-oat01-abc"},
		{"OTHER_NAME": "sk-ant-oat01-abc"},
	} {
		if _, err := s.AddCredential("x", "anthropic", Bundle{Env: env}); err == nil {
			t.Errorf("should reject %v", env)
		}
	}
	if _, err := s.AddCredential("bad", "anthropic", Bundle{Env: map[string]string{"bad name": "x"}}); err == nil {
		t.Error("should reject an invalid variable name")
	}
}

func TestCredentialsEncryptedAtRest(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir)
	secret := "sk-ant-api-THIS-IS-THE-SECRET"
	id := cred(t, s, "main", "anthropic", map[string]string{"ANTHROPIC_API_KEY": secret})
	var box []byte
	if err := s.db.QueryRow(`SELECT secret FROM credentials WHERE id=?`, id).Scan(&box); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(box, []byte(secret)) {
		t.Error("secret is stored in plain text")
	}
	b, err := s.Bundle(id)
	if err != nil || b.Env["ANTHROPIC_API_KEY"] != secret {
		t.Errorf("round trip: %v %v", b, err)
	}
	list, err := s.Credentials()
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(list)
	if bytes.Contains(out, []byte(secret)) {
		t.Error("API leaks the secret")
	}
	if !bytes.Contains(out, []byte("ANTHROPIC_API_KEY")) {
		t.Error("API should list variable names")
	}
	info, err := os.Stat(filepath.Join(dir, "master.key"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("master key: %v %v", info, err)
	}
	// A different key can't read it.
	if _, err := unseal(make([]byte, 32), box); err == nil {
		t.Error("decrypted with the wrong key")
	}
}

func TestAgentValidation(t *testing.T) {
	s := testStore(t)
	c := cred(t, s, "c", "anthropic", map[string]string{"ANTHROPIC_API_KEY": "k"})
	o := cred(t, s, "o", "openai", map[string]string{"CODEX_API_KEY": "k"})
	gw := cred(t, s, "g", "gateway", map[string]string{"ANTHROPIC_BASE_URL": "http://x", "ANTHROPIC_AUTH_TOKEN": "k"})
	bad := []Agent{
		{Name: "", CLI: "claude", Mode: adapter.ModeFull, CredentialID: c},
		{Name: "a", CLI: "claude", Mode: adapter.ModeFull, CredentialID: o}, // wrong provider for this CLI
		{Name: "a", CLI: "codex", Mode: adapter.ModeAsk, CredentialID: o, Model: "m"},
		{Name: "a", CLI: "codex", Mode: adapter.ModeFull, CredentialID: o}, // can't be priced with no model
		{Name: "a", CLI: "codex", Mode: adapter.ModeFull, Model: "m"},      // subscription is Claude Code only
		{Name: "a", CLI: "claude", Mode: adapter.ModeReviewed, CredentialID: gw, Model: "m"},
		{Name: "a", CLI: "claude", Mode: adapter.ModeFull, CredentialID: c, Model: "--evil"},
		{Name: "a", CLI: "claude", Mode: adapter.ModeAllowlist, CredentialID: c},
		{Name: "a", CLI: "nope", Mode: adapter.ModeFull},
	}
	for i, ag := range bad {
		if err := s.validateAgent(&ag); err == nil {
			t.Errorf("case %d should fail: %+v", i, ag)
		}
	}
	sub := Agent{Name: "s", CLI: "claude", Mode: adapter.ModeFull}
	if err := s.validateAgent(&sub); err != nil || !sub.Subscription() {
		t.Errorf("subscription agent: %v", err)
	}
}

func TestDeleteCredentialInUse(t *testing.T) {
	s := testStore(t)
	id := cred(t, s, "c", "anthropic", map[string]string{"ANTHROPIC_API_KEY": "k"})
	ag := apiAgent(t, s, "a", "claude", adapter.ModeFull, id, "")
	if err := s.DeleteCredential(id); !errors.Is(err, ErrCredentialInUse) {
		t.Errorf("an agent still uses it: %v", err)
	}
	if err := s.DeleteAgent(ag.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCredential(id); err != nil {
		t.Error(err)
	}
}

func TestIDsAreNeverReused(t *testing.T) {
	s := testStore(t)
	first := addTask(t, s, "first")
	if err := s.DeleteTask(first.ID); err != nil {
		t.Fatal(err)
	}
	if again := addTask(t, s, "again"); again.ID == first.ID {
		t.Errorf("task ID %d was reused, so the new task would inherit the old one's branch", again.ID)
	}
	ag := apiAgent(t, s, "x", "claude", adapter.ModeFull, 0, "")
	if err := s.DeleteAgent(ag.ID); err != nil {
		t.Fatal(err)
	}
	if next := apiAgent(t, s, "y", "claude", adapter.ModeFull, 0, ""); next.ID == ag.ID {
		t.Errorf("agent ID %d was reused, so the new agent would inherit the old one's cost history", ag.ID)
	}
}

// Deleting a default price has to outlast a restart.
func TestPricesAreSeededOnce(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir)
	prices, err := s.Prices()
	if err != nil || len(prices) == 0 {
		t.Fatalf("no default prices: %v", err)
	}
	for model := range prices {
		if err := s.DeletePrice(model); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if prices, err = openStore(t, dir).Prices(); err != nil || len(prices) != 0 {
		t.Errorf("prices came back: %v %v", prices, err)
	}
}
