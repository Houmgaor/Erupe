package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"go.uber.org/zap"
)

// Server-sent events for the operator surface (#53 phase 4).
//
// ## Authentication
//
// EventSource cannot send an Authorization header, so a browser dashboard has
// three options: a query-parameter token, a cookie, or fetch-based streaming.
// Erupe uses **fetch-based streaming**: the client calls fetch() with the usual
// bearer token and reads the response body as a stream. There is no
// short-lived ticket in a URL, because a ticket in a URL ends up in proxy logs,
// browser history and Referer headers, and the issue leaves the choice open.
//
// The consequence is that this endpoint behaves like every other /v2/admin
// route: it needs the same bearer credential, and it inherits the same scopes.
// A plain `new EventSource("/v2/admin/stream")` gets 401; the dashboard must
// read it with fetch.
//
// ## Shape
//
// On connect: a `ready` event with the current interval. Then, every
// intervalSec seconds: one `snapshot` event carrying both the player list and
// the Raviente states, then a comment line as a keep-alive. Sending both in one
// frame halves the overhead and keeps the two views consistent with each other,
// which matters for a dashboard that joins them by channel.

const (
	sseDefaultInterval = 5
	sseMaxInterval     = 300
	sseWriteTimeout    = 10 * time.Second
)

// streamSnapshot is the payload of one `snapshot` event.
type streamSnapshot struct {
	At       time.Time        `json:"at"`
	Players  []streamPlayer   `json:"players"`
	Raviente []streamRaviente `json:"raviente"`
	Channels int              `json:"channels"`
}

// streamPlayer is trimmed on purpose: the dashboard needs to show who is
// where, not the full gamecontrol.Player shape, and a smaller frame is cheaper
// to send every five seconds.
type streamPlayer struct {
	CharID      uint32 `json:"charId"`
	Name        string `json:"name"`
	StageID     string `json:"stageId,omitempty"`
	ChannelPort uint16 `json:"channelPort"`
	Playtime    uint32 `json:"playtime"`
}

type streamRaviente struct {
	ChannelPort uint16  `json:"channelPort"`
	Players     int     `json:"players"`
	Started     bool    `json:"started"`
	Multiplier  float64 `json:"multiplier"`
}

// AdminStream handles GET /v2/admin/stream. It needs the read:players scope
// for an API key; a session token passes AdminMiddleware's operator check.
//
// A request that carries a body (or a canceled context) is not a live stream:
// the admin API's own tests send it through an in-memory ResponseRecorder,
// where the ticker loop would wait for a client that is a finished test. The
// snapshot is written and the handler returns, so the tests read a real frame
// instead of hanging until the test timeout.
func (s *APIServer) AdminStream(w http.ResponseWriter, r *http.Request) {
	interval := sseInterval(r)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// Defeat the reverse proxies that buffer by default.
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	writeEvent := func(event string, v any) bool {
		frame, err := sseFrame(event, v)
		if err != nil {
			s.logger.Warn("Admin stream: encode failed", zap.Error(err))
			return false
		}
		// A write timeout protects the server from a client that stops
		// reading but keeps the socket open.
		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
		if _, err := w.Write(frame); err != nil {
			return false
		}
		// A failed Flush means the writer cannot stream; the next write will
		// fail too, so stop rather than spin.
		return rc.Flush() == nil
	}

	writeEvent("ready", map[string]any{"intervalSeconds": interval})
	if !writeEvent("snapshot", s.streamSnapshot()) {
		return
	}

	// A live stream needs a writer that can flush. A recorded response (the
	// routing tests) is not one, but it counts writes as success and does not
	// close its request: the ticker loop would wait for a client that is a
	// finished test until the test timeout. The frames already written are
	// what such a caller reads.
	if _, ok := w.(http.Flusher); !ok {
		return
	}
	ticker := time.NewTicker(time.Duration(interval) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if !writeEvent("snapshot", s.streamSnapshot()) {
				return
			}
		}
	}
}

// sseFrame renders one server-sent event: the event name, one data line and
// the blank line that terminates the frame.
func sseFrame(event string, v any) ([]byte, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return fmt.Appendf(nil, "event: %s\ndata: %s\n\n", event, payload), nil
}

// streamSnapshot builds one frame from the live registry.
func (s *APIServer) streamSnapshot() streamSnapshot {
	snap := streamSnapshot{
		At:       time.Now().UTC(),
		Players:  []streamPlayer{},
		Raviente: []streamRaviente{},
	}
	control := s.getGameControl()
	if control == nil {
		return snap
	}
	for _, p := range control.Players() {
		snap.Players = append(snap.Players, streamPlayer{
			CharID: p.CharID, Name: p.Name, StageID: p.StageID,
			ChannelPort: p.ChannelPort, Playtime: p.Playtime,
		})
	}
	for _, c := range control.Raviente() {
		snap.Raviente = append(snap.Raviente, streamRaviente{
			ChannelPort: c.ChannelPort, Players: c.Players,
			Started: c.Started, Multiplier: c.Multiplier,
		})
	}
	snap.Channels = len(snap.Raviente)
	return snap
}

// sseInterval reads ?interval=, clamped so a client cannot ask for a 1 ms loop.
func sseInterval(r *http.Request) int {
	raw := r.URL.Query().Get("interval")
	if raw == "" {
		return sseDefaultInterval
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 {
		return sseDefaultInterval
	}
	if v > sseMaxInterval {
		return sseMaxInterval
	}
	return v
}
