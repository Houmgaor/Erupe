package api

import (
	"errors"
	"net/http"
	"strconv"

	"erupe-ce/server/gamecontrol"

	"go.uber.org/zap"
)

// SetGameControl wires the live channel state into the API. It is called from
// main.go once the channel servers are running; before that, the game-control
// endpoints reply 503.
func (s *APIServer) SetGameControl(control gamecontrol.Control) {
	s.gameControlMu.Lock()
	s.gameControl = control
	s.gameControlMu.Unlock()
}

func (s *APIServer) getGameControl() gamecontrol.Control {
	s.gameControlMu.RLock()
	defer s.gameControlMu.RUnlock()
	return s.gameControl
}

// AdminListPlayers handles GET /v2/admin/players.
func (s *APIServer) AdminListPlayers(w http.ResponseWriter, r *http.Request) {
	control := s.getGameControl()
	if control == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Game control is not available")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"players": control.Players()})
}

// AdminRaviente handles GET /v2/admin/raviente, returning one state per channel.
func (s *APIServer) AdminRaviente(w http.ResponseWriter, r *http.Request) {
	control := s.getGameControl()
	if control == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Game control is not available")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"channels": control.Raviente()})
}

// ravienteRequest is the optional body shared by the start/stop endpoints.
type ravienteRequest struct {
	Channel uint16 `json:"channel"`
	Force   bool   `json:"force"`
}

func parseRavienteRequest(w http.ResponseWriter, r *http.Request) (ravienteRequest, bool) {
	var req ravienteRequest
	if raw := r.URL.Query().Get("channel"); raw != "" {
		port, err := strconv.ParseUint(raw, 10, 16)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_channel", "channel must be a port number")
			return req, false
		}
		req.Channel = uint16(port)
	}
	if r.ContentLength != 0 && r.Body != nil {
		if !decodeBody(w, r, &req) {
			return req, false
		}
	}
	if raw := r.URL.Query().Get("force"); raw != "" {
		req.Force = raw == "1" || raw == "true"
	}
	return req, true
}

// AdminStartRaviente handles PUT/POST /v2/admin/raviente/start. With no
// channel it starts on the channel that has the most players signed up.
func (s *APIServer) AdminStartRaviente(w http.ResponseWriter, r *http.Request) {
	control := s.getGameControl()
	if control == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Game control is not available")
		return
	}
	req, ok := parseRavienteRequest(w, r)
	if !ok {
		return
	}

	state, err := control.StartRaviente(req.Channel)
	if err != nil {
		s.writeGameControlError(w, err, "start raviente")
		return
	}
	s.audit(r, "start raviente",
		zap.Uint16("channel", state.ChannelPort),
		zap.Int("players", state.Players))
	writeJSON(w, http.StatusOK, state)
}

// AdminStopRaviente handles DELETE/POST /v2/admin/raviente/stop. Without force
// it refuses to reset while players are signed up.
func (s *APIServer) AdminStopRaviente(w http.ResponseWriter, r *http.Request) {
	control := s.getGameControl()
	if control == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Game control is not available")
		return
	}
	req, ok := parseRavienteRequest(w, r)
	if !ok {
		return
	}

	if err := control.StopRaviente(req.Channel, req.Force); err != nil {
		s.writeGameControlError(w, err, "stop raviente")
		return
	}
	s.audit(r, "stop raviente",
		zap.Uint16("channel", req.Channel),
		zap.Bool("force", req.Force))
	w.WriteHeader(http.StatusNoContent)
}

func gameControlStatus(err error) int {
	switch {
	case errors.Is(err, gamecontrol.ErrChannelNotFound),
		errors.Is(err, gamecontrol.ErrPlayerNotFound),
		errors.Is(err, gamecontrol.ErrStageNotFound),
		errors.Is(err, gamecontrol.ErrUnknownCourse):
		return http.StatusNotFound
	case errors.Is(err, gamecontrol.ErrNoPlayers),
		errors.Is(err, gamecontrol.ErrAlreadyStarted),
		errors.Is(err, gamecontrol.ErrPlayersSignedUp):
		return http.StatusConflict
	case errors.Is(err, gamecontrol.ErrTeleportDisabled),
		errors.Is(err, gamecontrol.ErrKeyQuestDisabled),
		errors.Is(err, gamecontrol.ErrKeyQuestUnsupported),
		errors.Is(err, gamecontrol.ErrCourseDisabled):
		return http.StatusForbidden
	case errors.Is(err, gamecontrol.ErrInvalidKQF):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func (s *APIServer) writeGameControlError(w http.ResponseWriter, err error, action string) {
	switch status := gameControlStatus(err); status {
	case http.StatusNotFound:
		writeError(w, status, "not_found", err.Error())
	case http.StatusForbidden:
		writeError(w, status, "forbidden", err.Error())
	case http.StatusBadRequest:
		writeError(w, status, "invalid_request", err.Error())
	case http.StatusConflict:
		writeError(w, status, "conflict", err.Error())
	default:
		s.logger.Error("Admin: "+action+" failed", zap.Error(err))
		writeError(w, status, "internal_error", "Internal server error")
	}
}
