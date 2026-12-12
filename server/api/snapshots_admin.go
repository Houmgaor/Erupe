package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"erupe-ce/server/channelserver"

	"github.com/gorilla/mux"
	"go.uber.org/zap"
)

// Operator access to durable per-character savedata snapshots (#77).
//
// The endpoints only list, download and restore: taking a snapshot is the
// channel server's job, tied to a successful save. A restore always captures
// the state it replaces first, so it can be undone by restoring that capture.

// AdminSnapshot is the listing form of a snapshot: metadata only, never the
// blob (a save is a few hundred kilobytes and a listing carries up to
// MaxPerChar of them).
type AdminSnapshot struct {
	ID       int64     `json:"id"`
	CharID   uint32    `json:"charId"`
	TakenAt  time.Time `json:"takenAt"`
	Size     int       `json:"size"`
	HR       uint16    `json:"hr"`
	GR       uint16    `json:"gr"`
	HasHash  bool      `json:"hasHash"`
	HasHouse bool      `json:"hasHouse"`
}

// snapshotJSON renders a snapshot's metadata for the API.
func snapshotJSON(snap channelserver.SavedataSnapshot) AdminSnapshot {
	return AdminSnapshot{
		ID:       snap.ID,
		CharID:   snap.CharID,
		TakenAt:  snap.TakenAt,
		Size:     snap.Size,
		HR:       snap.HR,
		GR:       snap.GR,
		HasHash:  snap.Hash != nil,
		HasHouse: snap.HasHouse,
	}
}

// parseSnapshotID reads the {snapshotID} path variable.
func parseSnapshotID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(mux.Vars(r)["snapshotID"], 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "Invalid snapshot id")
		return 0, false
	}
	return id, true
}

// writeSnapshotError maps repository results to responses. A snapshot id that
// belongs to another character answers 404 rather than 403: the operator has
// no business learning that the id exists.
func (s *APIServer) writeSnapshotError(w http.ResponseWriter, err error, what string, charID uint32) {
	switch {
	case errors.Is(err, ErrSnapshotsDisabled):
		writeError(w, http.StatusNotFound, "snapshots_disabled",
			"Savedata snapshots are disabled on this server (SavedataBackups.Enabled)")
	case errors.Is(err, channelserver.ErrSnapshotNotFound):
		writeError(w, http.StatusNotFound, "not_found", "No such snapshot for this character")
	default:
		s.logger.Error("Failed to "+what, zap.Error(err), zap.Uint32("charID", charID))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
	}
}

// AdminListSnapshots handles GET /v2/admin/characters/{charID}/snapshots.
func (s *APIServer) AdminListSnapshots(w http.ResponseWriter, r *http.Request) {
	charID, ok := parseCharID(w, r)
	if !ok {
		return
	}
	snaps, err := s.listSnapshots(r.Context(), charID)
	if err != nil {
		s.writeSnapshotError(w, err, "list snapshots", charID)
		return
	}
	out := make([]AdminSnapshot, 0, len(snaps))
	for _, snap := range snaps {
		out = append(out, snapshotJSON(snap))
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"charId":    charID,
		"snapshots": out,
	})
}

// AdminGetSnapshot handles GET /v2/admin/characters/{charID}/snapshots/{snapshotID}.
//
// The body is the compressed blob exactly as it sits in characters.savedata,
// so it can be compared byte for byte with the live row, or kept offline.
func (s *APIServer) AdminGetSnapshot(w http.ResponseWriter, r *http.Request) {
	charID, ok := parseCharID(w, r)
	if !ok {
		return
	}
	id, ok := parseSnapshotID(w, r)
	if !ok {
		return
	}
	snap, err := s.getSnapshot(r.Context(), charID, id)
	if err != nil {
		s.writeSnapshotError(w, err, "read snapshot", charID)
		return
	}
	s.audit(r, "download savedata snapshot",
		zap.Uint32("char", charID), zap.Int64("snapshot", id), zap.Int("bytes", snap.Size))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition",
		"attachment; filename=\"erupe-char-"+strconv.FormatUint(uint64(charID), 10)+
			"-snapshot-"+strconv.FormatInt(id, 10)+".bin\"")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Snapshot-Taken-At", snap.TakenAt.UTC().Format(time.RFC3339))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(snap.Save)
}

// AdminRestoreSnapshot handles POST /v2/admin/characters/{charID}/snapshots/{snapshotID}/restore.
//
// The character must not be logged in: the client holds its own copy of the
// save and will send it back on its next periodic save, overwriting the
// restore a few minutes later. Kick or stop the session first.
func (s *APIServer) AdminRestoreSnapshot(w http.ResponseWriter, r *http.Request) {
	charID, ok := parseCharID(w, r)
	if !ok {
		return
	}
	id, ok := parseSnapshotID(w, r)
	if !ok {
		return
	}
	// The live registry is only consulted when it is wired (it is not in tests
	// or before the channel servers start): a restore is then allowed, and the
	// server's own save would win, which the response cannot prevent but the
	// audit line still records.
	if s.isCharacterOnline(charID) {
		writeError(w, http.StatusConflict, "character_online",
			"The character is logged in; a restore now would be overwritten by its next save. Kick it first.")
		return
	}
	snap, err := s.restoreSnapshot(r.Context(), charID, id)
	if err != nil {
		s.writeSnapshotError(w, err, "restore snapshot", charID)
		return
	}
	s.audit(r, "restore savedata snapshot",
		zap.Uint32("char", charID), zap.Int64("snapshot", id), zap.Time("takenAt", snap.TakenAt))
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"charId":       charID,
		"restoredFrom": id,
		"takenAt":      snap.TakenAt,
		// Stated in the response: the state that was replaced is a snapshot
		// now, so undoing this is one more restore.
		"undo": "the replaced state was captured as a new snapshot; list the snapshots to find it",
	})
}

// isCharacterOnline reports whether the character currently has a live session
// in any channel of this process.
func (s *APIServer) isCharacterOnline(charID uint32) bool {
	control := s.getGameControl()
	if control == nil {
		return false
	}
	for _, p := range control.Players() {
		if p.CharID == charID {
			return true
		}
	}
	return false
}
