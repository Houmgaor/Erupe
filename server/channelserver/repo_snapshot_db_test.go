package channelserver

import (
	"fmt"
	"testing"
	"time"

	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
	"erupe-ce/server/channelserver/compression/nullcomp"

	"github.com/jmoiron/sqlx"
	"go.uber.org/zap"
)

// Snapshot DB tests run against PostgreSQL: the queries join characters and
// user_binary and rely on transaction visibility, none of which a mock tests.

func newSnapshotFixture(t *testing.T) (*sqlx.DB, uint32) {
	t.Helper()
	db := SetupTestDB(t)
	// Unique names: other packages can restore a snapshot of `users` while
	// these tests run, and a fixed name would then collide.
	userID := CreateTestUser(t, db, fmt.Sprintf("snapuser_%d", time.Now().UnixNano()))
	charID := CreateTestCharacter(t, db, userID, "SnapChar")
	// A house row, so the restore exercises the user_binary half.
	if _, err := db.Exec(`INSERT INTO user_binary (id, house_tier, house_data) VALUES ($1, '\x01', '\xaa')`,
		charID); err != nil {
		t.Fatalf("insert user_binary: %v", err)
	}
	return db, charID
}

// setSavedata writes a distinct blob and hash straight to the character, the
// way the save path would.
func setSavedata(t *testing.T, db *sqlx.DB, charID uint32, blob string, hr int, houseData string) {
	t.Helper()
	if _, err := db.Exec(`UPDATE characters SET savedata = $2, savedata_hash = $3, hr = $4 WHERE id = $1`,
		charID, []byte(blob), []byte("hash-"+blob), hr); err != nil {
		t.Fatalf("set savedata: %v", err)
	}
	if houseData != "" {
		if _, err := db.Exec(`UPDATE user_binary SET house_data = $2 WHERE id = $1`, charID, []byte(houseData)); err != nil {
			t.Fatalf("set house data: %v", err)
		}
	}
}

func TestSnapshotCaptureIsIntervalGated(t *testing.T) {
	db, charID := newSnapshotFixture(t)
	repo := NewSavedataSnapshotRepository(db)
	policy := SavedataSnapshotPolicy{Interval: 3 * time.Hour, MaxPerChar: 20, MaxAge: 30 * 24 * time.Hour}
	now := time.Now()

	taken, err := repo.CaptureSnapshotIfDue(charID, policy, now)
	if err != nil {
		t.Fatalf("first capture: %v", err)
	}
	if !taken {
		t.Fatal("first capture should always be due: a character has no history yet")
	}

	// Within the interval: nothing new.
	taken, err = repo.CaptureSnapshotIfDue(charID, policy, now.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("second capture: %v", err)
	}
	if taken {
		t.Fatal("captured inside the interval")
	}

	list, err := repo.ListSnapshots(charID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("snapshots = %d, want 1", len(list))
	}

	// Past the interval: a new one, newest first.
	taken, err = repo.CaptureSnapshotIfDue(charID, policy, now.Add(4*time.Hour))
	if err != nil || !taken {
		t.Fatalf("past-interval capture: taken=%v err=%v", taken, err)
	}
	list, _ = repo.ListSnapshots(charID)
	if len(list) != 2 {
		t.Fatalf("snapshots = %d, want 2", len(list))
	}
	if !list[0].TakenAt.After(list[1].TakenAt) {
		t.Errorf("listing is not newest-first: %v then %v", list[0].TakenAt, list[1].TakenAt)
	}
}

func TestSnapshotCapturesCharacterAndHouse(t *testing.T) {
	db, charID := newSnapshotFixture(t)
	repo := NewSavedataSnapshotRepository(db)
	setSavedata(t, db, charID, "blob-1", 311, "house-1")

	policy := SavedataSnapshotPolicy{}
	if _, err := repo.CaptureSnapshotIfDue(charID, policy, time.Now()); err != nil {
		t.Fatalf("capture: %v", err)
	}
	list, _ := repo.ListSnapshots(charID)
	if len(list) != 1 {
		t.Fatalf("snapshots = %d", len(list))
	}
	snap, err := repo.GetSnapshot(charID, list[0].ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if string(snap.Save) != "blob-1" {
		t.Errorf("savedata = %q, want the compressed blob as stored", snap.Save)
	}
	if snap.HR != 311 {
		t.Errorf("hr = %d, want 311", snap.HR)
	}
	if string(snap.HouseData) != "house-1" {
		t.Errorf("house data = %q, want the user_binary copy", snap.HouseData)
	}
	if !snap.HasHouse {
		t.Error("HasHouse should be true when a user_binary row exists")
	}
	if len(snap.Hash) == 0 {
		t.Error("the integrity hash should be copied so a restore keeps verification working")
	}
}

func TestSnapshotRestoreIsReversible(t *testing.T) {
	db, charID := newSnapshotFixture(t)
	repo := NewSavedataSnapshotRepository(db)
	policy := SavedataSnapshotPolicy{MaxPerChar: 20}
	now := time.Now()

	setSavedata(t, db, charID, "old", 100, "house-old")
	if _, err := repo.CaptureSnapshotIfDue(charID, policy, now); err != nil {
		t.Fatalf("capture: %v", err)
	}
	list, _ := repo.ListSnapshots(charID)
	oldID := list[0].ID

	// Move on: the live state now differs from the snapshot.
	setSavedata(t, db, charID, "new", 400, "house-new")

	if err := repo.RestoreSnapshot(charID, oldID, policy, now.Add(time.Minute)); err != nil {
		t.Fatalf("restore: %v", err)
	}

	var blob, house, hash []byte
	var hr int
	if err := db.QueryRow(`SELECT c.savedata, c.savedata_hash, c.hr, u.house_data
		FROM characters c JOIN user_binary u ON u.id = c.id WHERE c.id = $1`, charID).
		Scan(&blob, &hash, &hr, &house); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(blob) != "old" || hr != 100 || string(house) != "house-old" {
		t.Fatalf("after restore: savedata=%q hr=%d house=%q", blob, hr, house)
	}
	if string(hash) != "hash-old" {
		t.Errorf("hash = %q: a restore must take the snapshot's hash too, or the next login trips the integrity check", hash)
	}

	// The replaced state was captured first, so the restore can be undone.
	list, _ = repo.ListSnapshots(charID)
	if len(list) != 2 {
		t.Fatalf("snapshots = %d, want 2 (the original plus the pre-restore capture)", len(list))
	}
	newestID := list[0].ID
	if newestID == oldID {
		t.Fatal("newest snapshot is the restored one: the replaced state was not captured")
	}
	if err := repo.RestoreSnapshot(charID, newestID, policy, now.Add(2*time.Minute)); err != nil {
		t.Fatalf("undo restore: %v", err)
	}
	if err := db.QueryRow(`SELECT savedata FROM characters WHERE id = $1`, charID).Scan(&blob); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(blob) != "new" {
		t.Errorf("undo restored %q, want the state the first restore replaced", blob)
	}
}

func TestSnapshotRestoreRejectsForeignID(t *testing.T) {
	db, charID := newSnapshotFixture(t)
	repo := NewSavedataSnapshotRepository(db)
	if _, err := repo.CaptureSnapshotIfDue(charID, SavedataSnapshotPolicy{}, time.Now()); err != nil {
		t.Fatalf("capture: %v", err)
	}
	list, _ := repo.ListSnapshots(charID)

	userID := CreateTestUser(t, db, fmt.Sprintf("snapother_%d", time.Now().UnixNano()))
	other := CreateTestCharacter(t, db, userID, "OtherChar")

	if err := repo.RestoreSnapshot(other, list[0].ID, SavedataSnapshotPolicy{}, time.Now()); err != ErrSnapshotNotFound {
		t.Fatalf("restoring another character's snapshot: err = %v, want ErrSnapshotNotFound", err)
	}
	if _, err := repo.GetSnapshot(other, list[0].ID); err != ErrSnapshotNotFound {
		t.Fatalf("fetching another character's snapshot: err = %v, want ErrSnapshotNotFound", err)
	}
}

func TestSnapshotRetentionByCount(t *testing.T) {
	db, charID := newSnapshotFixture(t)
	repo := NewSavedataSnapshotRepository(db)
	policy := SavedataSnapshotPolicy{MaxPerChar: 3}
	base := time.Now()

	for i := 0; i < 6; i++ {
		setSavedata(t, db, charID, fmt.Sprintf("blob-%d", i), i, "")
		if _, err := repo.CaptureSnapshotIfDue(charID, policy, base.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatalf("capture %d: %v", i, err)
		}
	}

	list, _ := repo.ListSnapshots(charID)
	if len(list) != 3 {
		t.Fatalf("snapshots = %d, want 3 after pruning", len(list))
	}
	// The newest three survive: blob-5, blob-4, blob-3.
	newest, _ := repo.GetSnapshot(charID, list[0].ID)
	oldest, _ := repo.GetSnapshot(charID, list[2].ID)
	if string(newest.Save) != "blob-5" || string(oldest.Save) != "blob-3" {
		t.Errorf("kept %q..%q, want blob-5..blob-3", newest.Save, oldest.Save)
	}
}

func TestSnapshotRetentionByAgeKeepsNewest(t *testing.T) {
	db, charID := newSnapshotFixture(t)
	repo := NewSavedataSnapshotRepository(db)
	policy := SavedataSnapshotPolicy{MaxAge: 24 * time.Hour}
	now := time.Now()

	setSavedata(t, db, charID, "ancient", 0, "")
	if _, err := repo.CaptureSnapshotIfDue(charID, policy, now.Add(-10*24*time.Hour)); err != nil {
		t.Fatalf("capture: %v", err)
	}

	// Ten days later, the only snapshot is past the age limit but is the only
	// copy there is: pruning must keep it rather than leave the character
	// with no history at all.
	removed, err := repo.PruneSnapshots(charID, policy, now)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if removed != 0 {
		t.Errorf("pruned %d snapshots, want 0: the newest is always kept", removed)
	}
	list, _ := repo.ListSnapshots(charID)
	if len(list) != 1 {
		t.Fatalf("snapshots = %d, want 1", len(list))
	}

	// With a newer one present, the aged one goes.
	setSavedata(t, db, charID, "fresh", 0, "")
	if _, err := repo.CaptureSnapshotIfDue(charID, SavedataSnapshotPolicy{}, now); err != nil {
		t.Fatalf("capture newest: %v", err)
	}
	removed, err = repo.PruneSnapshots(charID, policy, now)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if removed != 1 {
		t.Errorf("pruned %d, want 1 aged snapshot", removed)
	}
}

// A real save through the handler is what triggers a snapshot: an operator
// never asks for one directly.
func TestSaveDataHandlerCapturesSnapshot(t *testing.T) {
	db, charID := newSnapshotFixture(t)
	mock := &MockCryptConn{sentPackets: make([][]byte, 0)}
	s := createTestSession(mock)
	s.charID = charID
	s.Name = "SnapChar"
	SetTestDB(s.server, db)
	logger, _ := zap.NewDevelopment()
	s.server.logger = logger
	s.server.erupeConfig.SavedataBackups = cfg.SavedataBackupsOptions{
		Enabled: true, Interval: "3h", MaxPerChar: 20, MaxAgeDays: 30,
	}

	save := make([]byte, 150000)
	copy(save[88:], []byte("SnapChar\x00"))
	compressed, err := nullcomp.Compress(save)
	if err != nil {
		t.Fatalf("compress: %v", err)
	}
	handleMsgMhfSavedata(s, &mhfpacket.MsgMhfSavedata{
		SaveType:       0,
		AckHandle:      1,
		RawDataPayload: compressed,
	})

	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM savedata_snapshots WHERE char_id = $1`, charID).Scan(&count); err != nil {
		t.Fatalf("count snapshots: %v", err)
	}
	if count != 1 {
		t.Fatalf("snapshots after a save = %d, want 1", count)
	}

	// The next save inside the interval must not add another.
	handleMsgMhfSavedata(s, &mhfpacket.MsgMhfSavedata{
		SaveType:       0,
		AckHandle:      2,
		RawDataPayload: compressed,
	})
	count = 0
	if err := db.QueryRow(`SELECT COUNT(*) FROM savedata_snapshots WHERE char_id = $1`, charID).Scan(&count); err != nil {
		t.Fatalf("count snapshots: %v", err)
	}
	if count != 1 {
		t.Fatalf("snapshots after two saves = %d, want 1 (interval not elapsed)", count)
	}
}

func TestSaveDataHandlerSkipsSnapshotWhenDisabled(t *testing.T) {
	db, charID := newSnapshotFixture(t)
	mock := &MockCryptConn{sentPackets: make([][]byte, 0)}
	s := createTestSession(mock)
	s.charID = charID
	s.Name = "SnapChar"
	SetTestDB(s.server, db)
	s.server.erupeConfig.SavedataBackups.Enabled = false

	save := make([]byte, 150000)
	copy(save[88:], []byte("SnapChar\x00"))
	compressed, _ := nullcomp.Compress(save)
	handleMsgMhfSavedata(s, &mhfpacket.MsgMhfSavedata{
		SaveType: 0, AckHandle: 1, RawDataPayload: compressed,
	})

	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM savedata_snapshots WHERE char_id = $1`, charID).Scan(&count); err != nil {
		t.Fatalf("count snapshots: %v", err)
	}
	if count != 0 {
		t.Fatalf("snapshots = %d, want 0 when SavedataBackups.Enabled is false", count)
	}
}

func TestSnapshotRestoreSkipsMissingUserBinary(t *testing.T) {
	db, charID := newSnapshotFixture(t)
	repo := NewSavedataSnapshotRepository(db)
	setSavedata(t, db, charID, "with-house", 0, "")
	if _, err := repo.CaptureSnapshotIfDue(charID, SavedataSnapshotPolicy{}, time.Now()); err != nil {
		t.Fatalf("capture: %v", err)
	}
	list, _ := repo.ListSnapshots(charID)

	// A character whose house row was never created: the restore must not
	// fail on it, only the character columns are written.
	if _, err := db.Exec(`DELETE FROM user_binary WHERE id = $1`, charID); err != nil {
		t.Fatalf("delete user_binary: %v", err)
	}
	if err := repo.RestoreSnapshot(charID, list[0].ID, SavedataSnapshotPolicy{}, time.Now()); err != nil {
		t.Fatalf("restore without a user_binary row: %v", err)
	}
	var blob []byte
	if err := db.QueryRow(`SELECT savedata FROM characters WHERE id = $1`, charID).Scan(&blob); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(blob) != "with-house" {
		t.Errorf("savedata = %q", blob)
	}
}
