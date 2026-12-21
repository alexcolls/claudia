package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"

	"github.com/alexcolls/claudia/internal/adapter"
)

// PresetGit is the one preset that's for git rather than a CLI.
const PresetGit = "git"

// Preset fills in a credential form. Variable names come from each provider's docs.
type Preset struct {
	Key   string            `json:"key"`
	Label string            `json:"label"`
	CLI   string            `json:"cli"` // empty for git tokens
	Note  string            `json:"note,omitempty"`
	Env   []string          `json:"env"`
	Files []string          `json:"files,omitempty"` // env vars that hold a path to a secret file
	Fixed map[string]string `json:"fixed,omitempty"`
}

var presets = []Preset{
	{Key: "anthropic", Label: "Anthropic API", CLI: adapter.Claude, Env: []string{"ANTHROPIC_API_KEY"}},
	{Key: "bedrock", Label: "Amazon Bedrock", CLI: adapter.Claude, Env: []string{"AWS_REGION", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"},
		Fixed: map[string]string{"CLAUDE_CODE_USE_BEDROCK": "1"}},
	{Key: "vertex", Label: "Google Cloud", CLI: adapter.Claude, Env: []string{"CLOUD_ML_REGION", "ANTHROPIC_VERTEX_PROJECT_ID"},
		Files: []string{"GOOGLE_APPLICATION_CREDENTIALS"}, Fixed: map[string]string{"CLAUDE_CODE_USE_VERTEX": "1"}},
	{Key: "foundry", Label: "Microsoft Foundry", CLI: adapter.Claude, Env: []string{"ANTHROPIC_FOUNDRY_RESOURCE", "ANTHROPIC_FOUNDRY_API_KEY"},
		Fixed: map[string]string{"CLAUDE_CODE_USE_FOUNDRY": "1"}},
	{Key: "gateway", Label: "Anthropic-format gateway (Claude models)", CLI: adapter.Claude, Env: []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN"}},
	{Key: "gateway_other", Label: "Gateway with non-Claude models", CLI: adapter.Claude, Env: []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN"},
		Note: "Anthropic doesn't support Claude Code on non-Claude models. Tool use and cost figures can break."},
	{Key: "openai", Label: "OpenAI API", CLI: adapter.Codex, Env: []string{"CODEX_API_KEY"}},
	{Key: "gemini", Label: "Gemini API key", CLI: adapter.Antigravity, Env: []string{"GEMINI_API_KEY"}, Note: "Experimental."},
	{Key: "gcp_adc", Label: "Google Application Default Credentials", CLI: adapter.Antigravity, Env: []string{"GOOGLE_CLOUD_QUOTA_PROJECT", "GOOGLE_CLOUD_LOCATION"},
		Files: []string{"GOOGLE_APPLICATION_CREDENTIALS"}, Fixed: map[string]string{"AGY_ADC_AUTH": "true"}, Note: "Experimental."},
	{Key: PresetGit, Label: "Git token (fine-grained, one repo)", Env: []string{"GIT_TOKEN"}},
}

// Presets lists every provider a credential can be for.
func Presets() []Preset { return presets }

// PresetByKey finds a preset, and returns false if there is none.
func PresetByKey(key string) (Preset, bool) {
	for _, p := range presets {
		if p.Key == key {
			return p, true
		}
	}
	return Preset{}, false
}

// Bundle is a credential's secret contents.
type Bundle struct {
	Env   map[string]string `json:"env"`
	Files map[string]string `json:"files,omitempty"` // env var name to file contents
}

var envNameRe = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// validateBundle rejects Claude subscription tokens. Anthropic's terms bar
// collecting or storing them: sign-in happens in the agent's terminal instead.
func validateBundle(b Bundle) error {
	for k, v := range b.Env {
		if !envNameRe.MatchString(k) {
			return fmt.Errorf("%q isn't a valid variable name", k)
		}
		if k == "CLAUDE_CODE_OAUTH_TOKEN" || strings.HasPrefix(v, "sk-ant-oat") {
			return errors.New("Claude subscription tokens can't be stored here. Sign in from the agent's terminal tab instead") //nolint:staticcheck // Claude is a name
		}
	}
	for k := range b.Files {
		if !envNameRe.MatchString(k) {
			return fmt.Errorf("%q isn't a valid variable name", k)
		}
	}
	return nil
}

// Credential is the public view: values never leave the server.
type Credential struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	Preset    string   `json:"preset"`
	Vars      []string `json:"vars"`
	CreatedAt int64    `json:"created_at"`
}

// AddCredential encrypts and saves a credential.
func (s *Store) AddCredential(name, preset string, b Bundle) (int64, error) {
	p, ok := PresetByKey(preset)
	if !ok {
		return 0, fmt.Errorf("unknown preset %q", preset)
	}
	if strings.TrimSpace(name) == "" {
		return 0, errors.New("a name is required")
	}
	if err := validateBundle(b); err != nil {
		return 0, err
	}
	if b.Env == nil {
		b.Env = map[string]string{}
	}
	maps.Copy(b.Env, p.Fixed)
	plain, _ := json.Marshal(b)
	box, err := seal(s.key, plain)
	if err != nil {
		return 0, err
	}
	res, err := s.db.Exec(`INSERT INTO credentials(name,preset,secret,created_at) VALUES(?,?,?,?)`, name, preset, box, now())
	if err != nil {
		return 0, fmt.Errorf("couldn't save credential: %w", err)
	}
	return res.LastInsertId()
}

// Bundle decrypts a credential. ID 0 is no credential, which has an empty bundle.
func (s *Store) Bundle(id int64) (Bundle, error) {
	var b Bundle
	if id == 0 {
		return b, nil
	}
	var box []byte
	if err := s.db.QueryRow(`SELECT secret FROM credentials WHERE id=?`, id).Scan(&box); err != nil {
		return b, fmt.Errorf("credential %d: %w", id, err)
	}
	plain, err := unseal(s.key, box)
	if err != nil {
		return b, fmt.Errorf("credential %d can't be decrypted: %w", id, err)
	}
	return b, json.Unmarshal(plain, &b)
}

// Credentials lists every credential, without its values.
func (s *Store) Credentials() ([]Credential, error) {
	return collect(s.db, s.scanCredential, `SELECT id,name,preset,secret,created_at FROM credentials ORDER BY id`)
}

func (s *Store) scanCredential(row scanner) (Credential, error) {
	c := Credential{Vars: []string{}}
	var box []byte
	if err := row.Scan(&c.ID, &c.Name, &c.Preset, &box, &c.CreatedAt); err != nil {
		return c, err
	}
	var b Bundle
	plain, err := unseal(s.key, box)
	if err != nil || json.Unmarshal(plain, &b) != nil {
		return c, nil // still listed, so the owner can delete it
	}
	for k := range b.Env {
		c.Vars = append(c.Vars, k)
	}
	for k := range b.Files {
		c.Vars = append(c.Vars, k)
	}
	return c, nil
}

// credentialPreset returns which provider a credential is for.
func (s *Store) credentialPreset(id int64) (string, error) {
	var preset string
	err := s.db.QueryRow(`SELECT preset FROM credentials WHERE id=?`, id).Scan(&preset)
	return preset, err
}

// ErrCredentialInUse means an agent or a pending task still needs the credential.
var ErrCredentialInUse = errors.New("an agent or a pending task still uses this credential")

// DeleteCredential deletes a credential nothing uses.
func (s *Store) DeleteCredential(id int64) error {
	var used bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM agents WHERE credential_id=?)
		OR EXISTS(SELECT 1 FROM tasks WHERE git_credential_id=? AND status IN (?,?))`, id, id, TaskQueued, TaskRunning).Scan(&used); err != nil {
		return err
	}
	if used {
		return ErrCredentialInUse
	}
	_, err := s.db.Exec(`DELETE FROM credentials WHERE id=?`, id)
	return err
}
