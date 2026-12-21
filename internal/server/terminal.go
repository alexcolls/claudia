package server

import (
	"encoding/json"
	"log"
	"net/http"

	"github.com/coder/websocket"
	"github.com/creack/pty"

	"github.com/alexcolls/claudia/internal/docker"
)

// handleTerminal bridges a browser terminal to tmux in the agent's container. tmux
// keeps the session alive across dropped connections, so a sign-in survives a phone
// losing signal. The stream can hold secrets and is never logged. Credentials aren't
// in this environment either, which also lets a subscription login take effect.
func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.pathAgent(w, r)
	if !ok {
		return
	}
	if err := s.farm.PrepareContainer(r.Context(), ag.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't start the container: "+err.Error())
		return
	}
	// Rejects other origins by default.
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	ctx := r.Context()

	cmd := docker.Terminal(ag.ID)
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 30, Cols: 100})
	if err != nil {
		log.Printf("terminal %d: %v", ag.ID, err)
		_ = c.Close(websocket.StatusInternalError, "couldn't start the terminal")
		return
	}
	defer func() {
		_ = ptmx.Close()
		_ = cmd.Process.Kill() // ends this client; tmux and its session live on
		_ = cmd.Wait()
	}()

	go func() {
		defer c.CloseNow()
		buf := make([]byte, 32<<10)
		for {
			n, err := ptmx.Read(buf)
			if n > 0 {
				if c.Write(ctx, websocket.MessageBinary, buf[:n]) != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		if typ == websocket.MessageText { // control: {"cols":..,"rows":..}
			var size struct {
				Cols uint16 `json:"cols"`
				Rows uint16 `json:"rows"`
			}
			if json.Unmarshal(data, &size) == nil && size.Cols > 0 && size.Rows > 0 {
				_ = pty.Setsize(ptmx, &pty.Winsize{Rows: size.Rows, Cols: size.Cols})
			}
			continue
		}
		if _, err := ptmx.Write(data); err != nil {
			return
		}
	}
}
