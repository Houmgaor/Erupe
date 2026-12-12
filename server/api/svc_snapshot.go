package api

import (
	"context"
	"errors"
	"time"

	cfg "erupe-ce/config"
	"erupe-ce/server/channelserver"
)

// ErrSnapshotsDisabled is returned when SavedataBackups.Enabled is false: the
// operator API then answers 404, like any endpoint the server does not offer.
var ErrSnapshotsDisabled = errors.New("savedata snapshots are disabled on this server")

// snapshotPolicy builds the retention policy from configuration. The channel
// server converts the same options in its own package (savedataSnapshotPolicy),
// which is unexported, so the conversion lives once per side rather than forcing
// a public helper whose only purpose would be to avoid four lines of mapping.
func snapshotPolicy(c *cfg.Config) (channelserver.SavedataSnapshotPolicy, bool) {
	if c == nil || !c.SavedataBackups.Enabled {
		return channelserver.SavedataSnapshotPolicy{}, false
	}
	return channelserver.SavedataSnapshotPolicy{
		Interval:   c.SavedataBackups.IntervalDuration(),
		MaxPerChar: c.SavedataBackups.MaxPerChar,
		MaxAge:     c.SavedataBackups.MaxAgeDuration(),
	}, true
}

// listSnapshots returns the character's snapshots without blobs.
func (s *APIServer) listSnapshots(_ context.Context, charID uint32) ([]channelserver.SavedataSnapshot, error) {
	if _, ok := snapshotPolicy(s.erupeConfig); !ok {
		return nil, ErrSnapshotsDisabled
	}
	if s.snapshotRepo == nil {
		return nil, ErrSnapshotsDisabled
	}
	return s.snapshotRepo.ListSnapshots(charID)
}

// getSnapshot returns one snapshot with its blobs, scoped to the character.
func (s *APIServer) getSnapshot(_ context.Context, charID uint32, id int64) (channelserver.SavedataSnapshot, error) {
	if _, ok := snapshotPolicy(s.erupeConfig); !ok || s.snapshotRepo == nil {
		return channelserver.SavedataSnapshot{}, ErrSnapshotsDisabled
	}
	return s.snapshotRepo.GetSnapshot(charID, id)
}

// restoreSnapshot writes a snapshot back over the character's live rows. The
// repository captures the replaced state first, so a mistaken restore is undone
// by restoring that capture.
func (s *APIServer) restoreSnapshot(_ context.Context, charID uint32, id int64) (channelserver.SavedataSnapshot, error) {
	policy, ok := snapshotPolicy(s.erupeConfig)
	if !ok || s.snapshotRepo == nil {
		return channelserver.SavedataSnapshot{}, ErrSnapshotsDisabled
	}
	// Read the snapshot first: the repository reports a missing id during the
	// transaction, but the handler wants its timestamp for the audit line.
	snap, err := s.snapshotRepo.GetSnapshot(charID, id)
	if err != nil {
		return snap, err
	}
	if err := s.snapshotRepo.RestoreSnapshot(charID, id, policy, time.Now()); err != nil {
		return snap, err
	}
	return snap, nil
}
