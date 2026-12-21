package store

import (
	"encoding/json"

	"github.com/alexcolls/claudia/internal/adapter"
)

// Message is one item on the live feed. ID is zero for items that aren't stored.
type Message struct {
	ID      int64           `json:"id,omitempty"`
	AgentID int64           `json:"agent_id"`
	RunID   int64           `json:"run_id,omitempty"`
	TS      int64           `json:"ts,omitempty"`
	Data    json.RawMessage `json:"data"`
}

// AddEvent stores a feed entry and returns it as a message. Deltas aren't stored. The
// message is usable even when there's an error: it just won't be there after a reload.
func (s *Store) AddEvent(agentID, runID int64, e adapter.Event) (Message, error) {
	data, err := json.Marshal(e)
	m := Message{AgentID: agentID, RunID: runID, TS: now(), Data: data}
	if err != nil || e.Kind == adapter.KindDelta {
		return m, err
	}
	res, err := s.db.Exec(`INSERT INTO events(agent_id,run_id,ts,data) VALUES(?,?,?,?)`, agentID, runID, m.TS, string(data))
	if err != nil {
		return m, err
	}
	m.ID, err = res.LastInsertId()
	return m, err
}

// EventsAfter returns an agent's newest events with an ID above after, oldest first.
func (s *Store) EventsAfter(agentID, after int64, limit int) ([]Message, error) {
	return collect(s.db, scanMessage, `SELECT id,agent_id,run_id,ts,data FROM
		(SELECT * FROM events WHERE agent_id=? AND id>? ORDER BY id DESC LIMIT ?) ORDER BY id`, agentID, after, limit)
}

func scanMessage(row scanner) (Message, error) {
	var m Message
	var data string
	err := row.Scan(&m.ID, &m.AgentID, &m.RunID, &m.TS, &data)
	m.Data = json.RawMessage(data)
	return m, err
}
