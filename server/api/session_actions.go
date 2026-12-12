package api

import (
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"

	"erupe-ce/server/gamecontrol"

	"github.com/gorilla/mux"
	"go.uber.org/zap"
)

// Session actions (#53 phase 3): kick, stage reload, courses, key quest and
// teleport. Each is an explicit endpoint, never a generic "run this chat
// command" call, so a key can be scoped to exactly one of them and the audit
// trail names what actually happened.
//
// Two of them are destructive enough to be off unless the operator turns them
// on in SessionActions: key quest changes what the client believes about its
// progress, and teleport drops a player into a stage by name. Both also need
// the admin session scope, so a read-only or player-monitoring key can never
// reach them.

const (
	sessionMaxReasonLength = 200
)

type kickRequest struct {
	// Reason is logged and audited; it is not sent to the client.
	Reason string `json:"reason"`
}

type reloadStageRequest struct {
	StageID string `json:"stageId"`
	// Channel restricts the reload to one channel port; 0 means every channel.
	Channel uint16 `json:"channel"`
}

type courseRequest struct {
	Course  string `json:"course"`
	Enabled *bool  `json:"enabled"`
}

type keyQuestRequest struct {
	// KQF is the 16-byte key quest, hex-encoded (32 hex characters).
	KQF string `json:"kqf"`
}

type teleportRequest struct {
	StageID string `json:"stageId"`
}

// AdminKickPlayer handles POST /v2/admin/players/{charID}/kick.
func (s *APIServer) AdminKickPlayer(w http.ResponseWriter, r *http.Request) {
	control, ok := s.sessionControl(w)
	if !ok {
		return
	}
	charID, ok := parseCharID(w, r)
	if !ok {
		return
	}
	var body kickRequest
	// An empty body is fine: the reason is optional.
	if r.ContentLength > 0 {
		if !decodeBody(w, r, &body) {
			return
		}
	}
	reason := strings.TrimSpace(body.Reason)
	if len(reason) > sessionMaxReasonLength {
		writeError(w, http.StatusBadRequest, "invalid_value", "Reason is too long")
		return
	}
	if err := control.KickPlayer(charID, reason); err != nil {
		s.writeGameControlError(w, err, "kick player")
		return
	}
	s.audit(r, "kick player", zap.Uint32("char", charID), zap.String("reason", reason))
	w.WriteHeader(http.StatusNoContent)
}

// AdminReloadStage handles POST /v2/admin/channels/{port}/reload.
//
// The equivalent of the in-game !reload for a whole stage rather than for the
// caller's own view: every session in the stage gets its neighbours re-sent.
func (s *APIServer) AdminReloadStage(w http.ResponseWriter, r *http.Request) {
	control, ok := s.sessionControl(w)
	if !ok {
		return
	}
	port, err := strconv.ParseUint(mux.Vars(r)["port"], 10, 16)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Invalid channel port")
		return
	}
	var body reloadStageRequest
	if !decodeBody(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.StageID) == "" {
		writeError(w, http.StatusBadRequest, "missing_fields", "stageId is required")
		return
	}
	stageID := strings.TrimSpace(body.StageID)
	reloaded, err := control.ReloadStage(stageID, uint16(port))
	if err != nil {
		s.writeGameControlError(w, err, "reload stage")
		return
	}
	s.audit(r, "reload stage", zap.String("stage", stageID), zap.Int("sessions", reloaded))
	writeJSON(w, http.StatusOK, map[string]any{"stageId": stageID, "sessions": reloaded})
}

// AdminSetCourse handles POST /v2/admin/users/{id}/courses.
//
// It speaks course names ("HL", "NBoost"), not rights masks: the bit is computed
// through the mhfcourse mapping, so an operator cannot corrupt the mask by hand
// and the audit trail says which course changed.
func (s *APIServer) AdminSetCourse(w http.ResponseWriter, r *http.Request) {
	control, ok := s.sessionControl(w)
	if !ok {
		return
	}
	userID, err := strconv.ParseUint(mux.Vars(r)["id"], 10, 32)
	if err != nil || userID == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "Invalid user id")
		return
	}
	var body courseRequest
	if !decodeBody(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Course) == "" {
		writeError(w, http.StatusBadRequest, "missing_fields", "course is required")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	change, err := control.SetCourse(uint32(userID), strings.TrimSpace(body.Course), enabled)
	if err != nil {
		s.writeGameControlError(w, err, "set course")
		return
	}
	s.audit(r, "set course", zap.Uint32("user", uint32(userID)),
		zap.String("course", change.Course), zap.Bool("enabled", change.Enabled))
	writeJSON(w, http.StatusOK, change)
}

// AdminSetKeyQuest handles PUT /v2/admin/characters/{id}/keyquest.
//
// High risk, hence the separate SessionActions.AllowKeyQuest switch on top of
// the admin:users scope. The body carries 32 hex characters, the same format
// the in-game `kqf set` command takes.
func (s *APIServer) AdminSetKeyQuest(w http.ResponseWriter, r *http.Request) {
	control, ok := s.sessionControl(w)
	if !ok {
		return
	}
	charID, ok := parseCharID(w, r)
	if !ok {
		return
	}
	var body keyQuestRequest
	if !decodeBody(w, r, &body) {
		return
	}
	raw := strings.TrimSpace(body.KQF)
	if len(raw) != 32 {
		writeError(w, http.StatusBadRequest, "invalid_request", "kqf must be 32 hex characters (16 bytes)")
		return
	}
	kqf, err := hex.DecodeString(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "kqf is not valid hex")
		return
	}
	if err := control.SetKeyQuest(charID, kqf); err != nil {
		s.writeGameControlError(w, err, "set key quest")
		return
	}
	// The value itself is not a secret, but it is long: log its first bytes.
	s.audit(r, "set key quest", zap.Uint32("char", charID), zap.String("kqf", raw))
	w.WriteHeader(http.StatusNoContent)
}

// AdminTeleportPlayer handles POST /v2/admin/players/{charID}/teleport.
//
// Disabled unless SessionActions.AllowTeleport is set. The response says so
// explicitly (403 teleport_disabled) rather than pretending the route does not
// exist, so an operator knows it is a configuration choice.
func (s *APIServer) AdminTeleportPlayer(w http.ResponseWriter, r *http.Request) {
	control, ok := s.sessionControl(w)
	if !ok {
		return
	}
	charID, ok := parseCharID(w, r)
	if !ok {
		return
	}
	var body teleportRequest
	if !decodeBody(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.StageID) == "" {
		writeError(w, http.StatusBadRequest, "missing_fields", "stageId is required")
		return
	}
	stageID := strings.TrimSpace(body.StageID)
	if err := control.Teleport(charID, stageID); err != nil {
		s.writeGameControlError(w, err, "teleport player")
		return
	}
	s.audit(r, "teleport player", zap.Uint32("char", charID), zap.String("stage", stageID))
	w.WriteHeader(http.StatusNoContent)
}

// sessionControl returns the live game control, or answers 503 when the API
// runs without channel state.
func (s *APIServer) sessionControl(w http.ResponseWriter) (controlWithSessions, bool) {
	control := s.getGameControl()
	if control == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Game control is not available")
		return nil, false
	}
	sc, ok := control.(controlWithSessions)
	if !ok {
		// A registry that does not implement session actions (a remote one,
		// later) cannot serve these routes.
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Session actions are not available on this registry")
		return nil, false
	}
	return sc, true
}

// controlWithSessions is the part of gamecontrol.Control the session actions
// need. Declared here so the API depends on the methods it uses, not on the
// full interface, which keeps test fakes small.
type controlWithSessions interface {
	KickPlayer(charID uint32, reason string) error
	ReloadStage(stageID string, channelPort uint16) (int, error)
	SetCourse(userID uint32, course string, enabled bool) (gamecontrol.CourseChange, error)
	SetKeyQuest(charID uint32, kqf []byte) error
	Teleport(charID uint32, stageID string) error
}

// parseCharID reads the {charID} path variable, or {id} on the character
// routes, which follow the existing /v2/admin/characters/{id} naming.
func parseCharID(w http.ResponseWriter, r *http.Request) (uint32, bool) {
	vars := mux.Vars(r)
	raw := vars["charID"]
	if raw == "" {
		raw = vars["id"]
	}
	id, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || id == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "Invalid character id")
		return 0, false
	}
	return uint32(id), true
}
