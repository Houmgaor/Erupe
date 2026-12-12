package api

import (
	"errors"
	"net/http"
	"testing"
	"time"

	cfg "erupe-ce/config"
	"erupe-ce/server/channelserver"
	"erupe-ce/server/gamecontrol"
)

// mockSnapshotRepo stands in for the channel server's snapshot repository.
type mockSnapshotRepo struct {
	snapshots []channelserver.SavedataSnapshot
	// captured is set when a restore went through.
	restored   []int64
	restoreErr error
}

func (m *mockSnapshotRepo) ListSnapshots(charID uint32) ([]channelserver.SavedataSnapshot, error) {
	out := make([]channelserver.SavedataSnapshot, 0, len(m.snapshots))
	for _, s := range m.snapshots {
		if s.CharID == charID {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *mockSnapshotRepo) GetSnapshot(charID uint32, id int64) (channelserver.SavedataSnapshot, error) {
	for _, s := range m.snapshots {
		if s.ID == id && s.CharID == charID {
			return s, nil
		}
	}
	return channelserver.SavedataSnapshot{}, channelserver.ErrSnapshotNotFound
}

func (m *mockSnapshotRepo) CaptureSnapshotIfDue(uint32, channelserver.SavedataSnapshotPolicy, time.Time) (bool, error) {
	return false, nil
}

func (m *mockSnapshotRepo) RestoreSnapshot(charID uint32, id int64, _ channelserver.SavedataSnapshotPolicy, _ time.Time) error {
	if m.restoreErr != nil {
		return m.restoreErr
	}
	if _, err := m.GetSnapshot(charID, id); err != nil {
		return err
	}
	m.restored = append(m.restored, id)
	return nil
}

func (m *mockSnapshotRepo) PruneSnapshots(uint32, channelserver.SavedataSnapshotPolicy, time.Time) (int64, error) {
	return 0, nil
}

// snapshotTestServer wires the operator test server with a snapshot repository
// holding one snapshot for character 10 and one for character 11.
func snapshotTestServer(t *testing.T) (*APIServer, *mockSnapshotRepo) {
	t.Helper()
	s, _ := adminTestServer(t)
	s.erupeConfig.SavedataBackups = cfgSavedataBackups()
	taken := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	repo := &mockSnapshotRepo{snapshots: []channelserver.SavedataSnapshot{
		{ID: 7, CharID: 10, TakenAt: taken, Size: 4096, HR: 300, GR: 120, Hash: []byte{1}, HasHouse: true, Save: []byte("blob-7")},
		{ID: 8, CharID: 11, TakenAt: taken, Size: 4096},
	}}
	s.snapshotRepo = repo
	return s, repo
}

func TestAdminListSnapshots(t *testing.T) {
	s, _ := snapshotTestServer(t)

	rr := adminRequest(t, s, http.MethodGet, "/v2/admin/characters/10/snapshots", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var body struct {
		CharID    uint32          `json:"charId"`
		Snapshots []AdminSnapshot `json:"snapshots"`
	}
	decodeInto(t, rr, &body)
	if body.CharID != 10 || len(body.Snapshots) != 1 || body.Snapshots[0].ID != 7 {
		t.Fatalf("unexpected body %+v", body)
	}
	// A listing carries no blob and never claims to.
	if rr.Body.Len() > 1024 {
		t.Errorf("listing is suspiciously large (%d bytes): blob included?", rr.Body.Len())
	}
	if !body.Snapshots[0].HasHouse || !body.Snapshots[0].HasHash {
		t.Errorf("flags not reported: %+v", body.Snapshots[0])
	}
}

func TestAdminListSnapshotsDisabled(t *testing.T) {
	s, _ := snapshotTestServer(t)
	s.erupeConfig.SavedataBackups.Enabled = false

	rr := adminRequest(t, s, http.MethodGet, "/v2/admin/characters/10/snapshots", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rr.Code)
	}
}

func TestAdminGetSnapshot(t *testing.T) {
	s, _ := snapshotTestServer(t)

	rr := adminRequest(t, s, http.MethodGet, "/v2/admin/characters/10/snapshots/7", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	if got := rr.Body.String(); got != "blob-7" {
		t.Errorf("body = %q, want the stored blob verbatim", got)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("Content-Type = %q", ct)
	}
	if at := rr.Header().Get("X-Snapshot-Taken-At"); at != "2026-12-01T12:00:00Z" {
		t.Errorf("X-Snapshot-Taken-At = %q", at)
	}
}

// A snapshot id that belongs to another character is 404, not 403: the
// operator should not learn that the id exists.
func TestAdminGetSnapshotOtherCharacter(t *testing.T) {
	s, _ := snapshotTestServer(t)

	rr := adminRequest(t, s, http.MethodGet, "/v2/admin/characters/10/snapshots/8", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rr.Code)
	}
}

func TestAdminSnapshotInvalidID(t *testing.T) {
	s, _ := snapshotTestServer(t)

	rr := adminRequest(t, s, http.MethodGet, "/v2/admin/characters/10/snapshots/0", nil)
	// {snapshotID:[0-9]+} does not match "0"? It does, so the handler rejects it.
	if rr.Code != http.StatusBadRequest && rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 400 or 404", rr.Code)
	}
}

func TestAdminRestoreSnapshot(t *testing.T) {
	s, repo := snapshotTestServer(t)

	rr := adminRequest(t, s, http.MethodPost, "/v2/admin/characters/10/snapshots/7/restore", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	if len(repo.restored) != 1 || repo.restored[0] != 7 {
		t.Fatalf("restored = %v", repo.restored)
	}
	var body struct {
		RestoredFrom int64  `json:"restoredFrom"`
		Undo         string `json:"undo"`
	}
	decodeInto(t, rr, &body)
	if body.RestoredFrom != 7 || body.Undo == "" {
		t.Errorf("response does not explain how to undo: %+v", body)
	}
}

// A restore while the character is logged in would be overwritten by the
// client's next save, so it is refused before anything is written.
func TestAdminRestoreSnapshotRefusesOnlineCharacter(t *testing.T) {
	s, repo := snapshotTestServer(t)
	s.SetGameControl(&fakeGameControl{players: []gamecontrol.Player{
		{CharID: 42, Name: "Other"}, {CharID: 10, Name: "Hunter"},
	}})

	rr := adminRequest(t, s, http.MethodPost, "/v2/admin/characters/10/snapshots/7/restore", nil)
	if rr.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409, body = %s", rr.Code, rr.Body.String())
	}
	if len(repo.restored) != 0 {
		t.Errorf("restore went through for an online character: %v", repo.restored)
	}
}

func TestAdminRestoreSnapshotMissing(t *testing.T) {
	s, repo := snapshotTestServer(t)

	rr := adminRequest(t, s, http.MethodPost, "/v2/admin/characters/10/snapshots/999/restore", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rr.Code)
	}
	if len(repo.restored) != 0 {
		t.Errorf("a missing snapshot was restored: %v", repo.restored)
	}
}

func TestAdminRestoreSnapshotRepositoryError(t *testing.T) {
	s, repo := snapshotTestServer(t)
	repo.restoreErr = errors.New("boom")

	rr := adminRequest(t, s, http.MethodPost, "/v2/admin/characters/10/snapshots/7/restore", nil)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rr.Code)
	}
}

// Snapshot routes sit under admin:users: a key issued for content editing or
// live monitoring must not be able to rewrite a save.
func TestAdminSnapshotScopes(t *testing.T) {
	s, _ := snapshotTestServer(t)
	s.apiKeyRepo = newMockAPIKeyRepo()
	s.erupeConfig.SavedataBackups = cfgSavedataBackups()

	cases := []struct {
		name   string
		scopes []string
		method string
		target string
		want   int
	}{
		{"admin:users lists", []string{ScopeAdminUsers}, http.MethodGet, "/v2/admin/characters/10/snapshots", http.StatusOK},
		{"admin:users downloads", []string{ScopeAdminUsers}, http.MethodGet, "/v2/admin/characters/10/snapshots/7", http.StatusOK},
		{"read:players denies list", []string{ScopeReadPlayers}, http.MethodGet, "/v2/admin/characters/10/snapshots", http.StatusForbidden},
		{"admin:content denies restore", []string{ScopeAdminContent}, http.MethodPost, "/v2/admin/characters/10/snapshots/7/restore", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tok, _ := createTestKey(t, s, tc.name, tc.scopes...)
			rr := doWithToken(t, s, tok, tc.method, tc.target, nil)
			if rr.Code != tc.want {
				t.Errorf("%s %s = %d, want %d (body %s)", tc.method, tc.target, rr.Code, tc.want, rr.Body.String())
			}
		})
	}
}

// cfgSavedataBackups is the section the snapshot tests switch on.
func cfgSavedataBackups() cfg.SavedataBackupsOptions {
	return cfg.SavedataBackupsOptions{Enabled: true, Interval: "3h", MaxPerChar: 20, MaxAgeDays: 30}
}
