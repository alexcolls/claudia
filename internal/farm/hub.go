package farm

import (
	"encoding/json"
	"log"
	"sync"

	"github.com/alexcolls/claudia/internal/adapter"
	"github.com/alexcolls/claudia/internal/store"
)

// hub fans messages out to open feeds. A feed that falls behind is closed, and the
// browser reconnects with Last-Event-ID, so it loses nothing that was stored.
type hub struct {
	mu   sync.Mutex
	subs map[chan store.Message]struct{}
}

func (h *hub) subscribe() chan store.Message {
	ch := make(chan store.Message, 1024)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.subs[ch] = struct{}{}
	return ch
}

// drop closes a feed, unless that already happened. The caller holds h.mu.
func (h *hub) drop(ch chan store.Message) {
	if _, ok := h.subs[ch]; ok {
		delete(h.subs, ch)
		close(ch)
	}
}

func (h *hub) publish(m store.Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- m:
		default:
			h.drop(ch)
		}
	}
}

// Subscribe opens a live feed of every agent. The channel closes if its reader falls
// behind. Call cancel when done with it.
func (f *Farm) Subscribe() (feed <-chan store.Message, cancel func()) {
	ch := f.hub.subscribe()
	return ch, func() {
		f.hub.mu.Lock()
		defer f.hub.mu.Unlock()
		f.hub.drop(ch)
	}
}

const statePing = `{"kind":"state"}`

// publishState tells open pages that something changed and they should refresh.
func (f *Farm) publishState(agentID int64) {
	f.hub.publish(store.Message{AgentID: agentID, Data: json.RawMessage(statePing)})
}

// IsStatePing says a message only means that something changed.
func IsStatePing(m store.Message) bool { return string(m.Data) == statePing }

// addEvent stores a feed entry and publishes it.
func (f *Farm) addEvent(agentID, runID int64, e adapter.Event) {
	m, err := f.store.AddEvent(agentID, runID, e)
	if err != nil {
		log.Printf("agent %d: saving an event: %v", agentID, err)
	}
	f.hub.publish(m)
}

func (f *Farm) addStatus(agentID, runID int64, text string) {
	f.addEvent(agentID, runID, adapter.Event{Kind: adapter.KindStatus, Text: text})
}

func (f *Farm) addError(agentID, runID int64, text string) {
	f.addEvent(agentID, runID, adapter.Event{Kind: adapter.KindError, Text: text})
}
