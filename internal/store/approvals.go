package store

// Approval statuses.
const (
	ApprovalPending = "pending"
	ApprovalAllowed = "allowed"
	ApprovalDenied  = "denied"
	ApprovalExpired = "expired"
)

// Approval is a tool call waiting on the owner.
type Approval struct {
	ID        int64  `json:"id"`
	AgentID   int64  `json:"agent_id"`
	AgentName string `json:"agent_name"`
	Tool      string `json:"tool"`
	Input     string `json:"input"`
	Status    string `json:"status"`
	Message   string `json:"message"`
	CreatedAt int64  `json:"created_at"`
	DecidedAt int64  `json:"decided_at"`
}

// AddApproval records a request and returns its ID.
func (s *Store) AddApproval(agentID int64, tool, input string) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO approvals(agent_id,tool,input,created_at) VALUES(?,?,?,?)`, agentID, tool, input, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// CloseApproval settles a pending request. It returns false if that already happened.
func (s *Store) CloseApproval(id int64, status, message string) (bool, error) {
	res, err := s.db.Exec(`UPDATE approvals SET status=?,message=?,decided_at=? WHERE id=? AND status=?`, status, message, now(), id, ApprovalPending)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// PendingApprovals counts what an agent is waiting on.
func (s *Store) PendingApprovals(agentID int64) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM approvals WHERE agent_id=? AND status=?`, agentID, ApprovalPending).Scan(&n)
	return n, err
}

// Approvals lists the newest requests, or only the pending ones.
func (s *Store) Approvals(pendingOnly bool) ([]Approval, error) {
	return collect(s.db, scanApproval, `SELECT p.id,p.agent_id,COALESCE(g.name,''),p.tool,p.input,p.status,p.message,p.created_at,p.decided_at
		FROM approvals p LEFT JOIN agents g ON g.id=p.agent_id
		WHERE p.status=? OR NOT ? ORDER BY p.id DESC LIMIT 200`, ApprovalPending, pendingOnly)
}

func scanApproval(row scanner) (Approval, error) {
	var p Approval
	err := row.Scan(&p.ID, &p.AgentID, &p.AgentName, &p.Tool, &p.Input, &p.Status, &p.Message, &p.CreatedAt, &p.DecidedAt)
	return p, err
}
