package channelserver

import (
	"time"

	cfg "erupe-ce/config"

	"go.uber.org/zap"
)

// savedataSnapshotPolicy turns the operator's configuration into the policy the
// repository reads. A disabled section reports nil, meaning "never capture".
func savedataSnapshotPolicy(c *cfg.Config) *SavedataSnapshotPolicy {
	if c == nil {
		return nil
	}
	o := c.SavedataBackups
	if !o.Enabled {
		return nil
	}
	return &SavedataSnapshotPolicy{
		Interval:   o.IntervalDuration(),
		MaxPerChar: o.MaxPerChar,
		MaxAge:     o.MaxAgeDuration(),
	}
}

// captureSnapshotIfDue takes a durable snapshot of a character's saved state,
// unless the server disabled snapshots or one was taken recently.
//
// The caller holds the character's save lock (CharacterLocks is not
// re-entrant), which is what keeps the copy consistent with the save that
// triggered it, and keeps two saves of the same character from capturing twice.
//
// Failures are logged, never returned: a snapshot is an operator convenience,
// and a player's save must not be refused because the history could not be
// written.
func (s *Server) captureSnapshotIfDue(charID uint32) {
	policy := savedataSnapshotPolicy(s.erupeConfig)
	if policy == nil || s.snapshotRepo == nil {
		return
	}
	taken, err := s.snapshotRepo.CaptureSnapshotIfDue(charID, *policy, time.Now())
	if s.logger == nil {
		return
	}
	if err != nil {
		s.logger.Warn("Failed to capture savedata snapshot",
			zap.Uint32("charID", charID), zap.Error(err))
		return
	}
	if taken {
		s.logger.Debug("Captured savedata snapshot", zap.Uint32("charID", charID))
	}
}
