package channelserver

import (
	"time"
)

// SavedataSnapshot is one durable, timestamped copy of everything the save
// transaction writes for a character (#77), so a restore through the operator
// API never leaves the character half-rolled back. It complements
// savedata_backups, which is a three-slot recovery aid rather than a history.
//
// The blob is stored as it sat in characters.savedata (nullcomp-compressed),
// never decompressed: sizes stay small and a restore writes it back verbatim.
type SavedataSnapshot struct {
	ID         int64
	CharID     uint32
	TakenAt    time.Time
	Save       []byte // nil on listings, where only the metadata is loaded
	Hash       []byte // SHA-256 of the decompressed save, NULL when unknown
	HR         uint16
	GR         uint16
	IsFemale   bool
	WeaponType uint8
	WeaponID   uint16
	HouseTier  []byte // nil when no user_binary row existed
	HouseData  []byte
	Bookshelf  []byte
	Gallery    []byte
	Tore       []byte
	Garden     []byte
	// Size of the compressed Save, for listings that carry no blob.
	Size int
	// HouseData reports whether a user_binary row existed when the snapshot
	// was taken. A restore only touches user_binary when it did.
	HasHouse bool
}

// SavedataSnapshotPolicy is the retention and cadence configuration for
// durable snapshots. A zero Interval means "take one on every modified save",
// a zero MaxPerChar or MaxAge means that limit is disabled.
type SavedataSnapshotPolicy struct {
	Interval   time.Duration
	MaxPerChar int
	MaxAge     time.Duration
}

// SavedataSnapshotRepo stores durable per-character snapshots. All methods
// take a context-free transaction internally so a snapshot insert and the
// pruning that follows it are atomic with respect to each other.
type SavedataSnapshotRepo interface {
	// ListSnapshots returns the character's snapshots, newest first, without
	// their blobs.
	ListSnapshots(charID uint32) ([]SavedataSnapshot, error)
	// GetSnapshot returns one snapshot including its blobs, scoped to charID
	// so an id from another character cannot be fetched.
	GetSnapshot(charID uint32, id int64) (SavedataSnapshot, error)
	// CaptureSnapshotIfDue copies the character's current saved data into a new
	// snapshot when `now` is at least policy.Interval past the newest one, then
	// prunes per policy. It reports whether a snapshot was written.
	CaptureSnapshotIfDue(charID uint32, policy SavedataSnapshotPolicy, now time.Time) (bool, error)
	// RestoreSnapshot writes the snapshot back over the character's live rows,
	// after taking a snapshot of the state being replaced so the restore is
	// itself reversible. Both happen in one transaction.
	RestoreSnapshot(charID uint32, id int64, policy SavedataSnapshotPolicy, now time.Time) error
	// PruneSnapshots applies the retention policy to one character.
	PruneSnapshots(charID uint32, policy SavedataSnapshotPolicy, now time.Time) (int64, error)
}
