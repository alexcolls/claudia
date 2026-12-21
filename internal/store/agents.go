package store

import (
	"errors"
	"fmt"
	"strings"

	"github.com/alexcolls/claudia/internal/adapter"
)

// Agent is one CLI in its own container, with the credential and limits it runs under.
type Agent struct {
	ID             int64   `json:"id"`
	Name           string  `json:"name"`
	CLI            string  `json:"cli"`
	Model          string  `json:"model"`
	Mode           string  `json:"mode"`
	AllowedTools   string  `json:"allowed_tools"`
	CredentialID   int64   `json:"credential_id"`
	Preset         string  `json:"preset"`  // empty means signed in from the terminal, on a subscription
	Account        string  `json:"account"` // who a subscription agent was last seen signed in as; never a token
	AcceptsQueue   bool    `json:"accepts_queue"`
	Token          string  `json:"-"`
	MaxRunUSD      float64 `json:"max_run_usd"`
	DailyBudgetUSD float64 `json:"daily_budget_usd"`
	RunLimitSec    int     `json:"run_limit_sec"`
	PauseReason    string  `json:"pause_reason"`
	Session        string  `json:"session"`
	CreatedAt      int64   `json:"created_at"`
	Running        bool    `json:"running"`
}

// Subscription says the agent bills to a plan rather than per token.
func (ag Agent) Subscription() bool { return ag.CredentialID == 0 }

const agentQuery = `SELECT a.id,a.name,a.cli,a.model,a.mode,a.allowed_tools,COALESCE(a.credential_id,0),COALESCE(c.preset,''),
	a.accepts_queue,a.token,a.max_run_usd,a.daily_budget_usd,a.run_limit_sec,a.pause_reason,a.session,a.created_at,a.account
	FROM agents a LEFT JOIN credentials c ON c.id=a.credential_id `

func scanAgent(row scanner) (Agent, error) {
	var ag Agent
	err := row.Scan(&ag.ID, &ag.Name, &ag.CLI, &ag.Model, &ag.Mode, &ag.AllowedTools, &ag.CredentialID, &ag.Preset,
		&ag.AcceptsQueue, &ag.Token, &ag.MaxRunUSD, &ag.DailyBudgetUSD, &ag.RunLimitSec, &ag.PauseReason, &ag.Session, &ag.CreatedAt, &ag.Account)
	return ag, err
}

// Agent returns one agent.
func (s *Store) Agent(id int64) (Agent, error) {
	return scanAgent(s.db.QueryRow(agentQuery+`WHERE a.id=?`, id))
}

// AgentByToken returns the agent an approval request comes from.
func (s *Store) AgentByToken(token string) (Agent, error) {
	return scanAgent(s.db.QueryRow(agentQuery+`WHERE a.token=?`, token))
}

// Agents lists every agent.
func (s *Store) Agents() ([]Agent, error) {
	return collect(s.db, scanAgent, agentQuery+`ORDER BY a.id`)
}

// validateAgent checks an agent before it's saved, and fills in its defaults. Trust boundary: the model
// and tool lists end up as CLI arguments.
func (s *Store) validateAgent(ag *Agent) error {
	if strings.TrimSpace(ag.Name) == "" {
		return errors.New("a name is required")
	}
	if ag.CredentialID != 0 {
		preset, err := s.credentialPreset(ag.CredentialID)
		if err != nil {
			return errors.New("that credential doesn't exist")
		}
		if p, _ := PresetByKey(preset); p.CLI != ag.CLI {
			return fmt.Errorf("a %s credential can't be used with %s", preset, ag.CLI)
		}
		ag.Preset = preset
	} else if ag.CLI != adapter.Claude {
		return fmt.Errorf("%s agents need a credential: subscription sign-in is only offered for Claude Code", ag.CLI)
	}
	if err := adapter.ValidMode(ag.CLI, ag.Preset, ag.Mode); err != nil {
		return err
	}
	if strings.HasPrefix(ag.Model, "-") || strings.ContainsAny(ag.Model, " \n\t") {
		return errors.New("that model name isn't valid")
	}
	// Usage the CLI doesn't price itself is priced by model.
	if ad, _ := adapter.For(ag.CLI); ag.Model == "" && !ad.ReportsUSD(ag.Preset) {
		return errors.New("this agent needs a model name so its usage can be priced")
	}
	if ag.Mode == adapter.ModeAllowlist && strings.TrimSpace(ag.AllowedTools) == "" {
		return errors.New("allowlist mode needs a list of allowed tools")
	}
	if ag.RunLimitSec <= 0 {
		ag.RunLimitSec = 3600
	}
	if ag.MaxRunUSD < 0 || ag.DailyBudgetUSD < 0 {
		return errors.New("budgets can't be negative")
	}
	return nil
}

// CreateAgent validates and saves a new agent, and sets its ID and token.
func (s *Store) CreateAgent(ag *Agent) error {
	if err := s.validateAgent(ag); err != nil {
		return err
	}
	ag.Token = RandomToken()
	res, err := s.db.Exec(`INSERT INTO agents(name,cli,model,mode,allowed_tools,credential_id,accepts_queue,token,max_run_usd,daily_budget_usd,run_limit_sec,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, ag.Name, ag.CLI, ag.Model, ag.Mode, ag.AllowedTools, nullID(ag.CredentialID), ag.AcceptsQueue, ag.Token, ag.MaxRunUSD, ag.DailyBudgetUSD, ag.RunLimitSec, now())
	if err != nil {
		return fmt.Errorf("couldn't save the agent: %w", err)
	}
	ag.ID, err = res.LastInsertId()
	return err
}

// UpdateAgent validates and saves an agent's settings. Its CLI never changes, because its
// session belongs to that CLI.
func (s *Store) UpdateAgent(ag *Agent) error {
	if err := s.validateAgent(ag); err != nil {
		return err
	}
	if _, err := s.db.Exec(`UPDATE agents SET name=?,model=?,mode=?,allowed_tools=?,credential_id=?,accepts_queue=?,max_run_usd=?,daily_budget_usd=?,run_limit_sec=? WHERE id=?`,
		ag.Name, ag.Model, ag.Mode, ag.AllowedTools, nullID(ag.CredentialID), ag.AcceptsQueue, ag.MaxRunUSD, ag.DailyBudgetUSD, ag.RunLimitSec, ag.ID); err != nil {
		return fmt.Errorf("couldn't save the agent: %w", err)
	}
	return nil
}

// DeleteAgent deletes an agent. Its runs stay, so cost history survives it.
func (s *Store) DeleteAgent(id int64) error {
	_, err := s.db.Exec(`DELETE FROM agents WHERE id=?`, id)
	return err
}

// SetAgentAccount remembers who a subscription agent is signed in as.
func (s *Store) SetAgentAccount(id int64, account string) error {
	_, err := s.db.Exec(`UPDATE agents SET account=? WHERE id=?`, account, id)
	return err
}

// SetAgentSession records the session the agent's next message resumes. "" starts a new one.
func (s *Store) SetAgentSession(id int64, session string) error {
	_, err := s.db.Exec(`UPDATE agents SET session=? WHERE id=?`, session, id)
	return err
}

// SetAgentPause pauses an agent with a reason, or resumes it with "".
func (s *Store) SetAgentPause(id int64, reason string) error {
	_, err := s.db.Exec(`UPDATE agents SET pause_reason=? WHERE id=?`, reason, id)
	return err
}
