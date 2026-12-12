package signserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"erupe-ce/common/byteframe"
	cfg "erupe-ce/config"

	"go.uber.org/zap"
)

// covEDSGNPacket builds a DSGN sign-in request.
func covEDSGNPacket(user, pass string) []byte {
	bf := byteframe.NewByteFrame()
	bf.WriteNullTerminatedBytes([]byte("DSGN:100"))
	bf.WriteNullTerminatedBytes([]byte(user))
	bf.WriteNullTerminatedBytes([]byte(pass))
	bf.WriteNullTerminatedBytes([]byte("unk"))
	return bf.Data()
}

// TestCovE_SignFlowAgainstPostgres drives a full sign-in (account
// auto-creation, character creation, token registration) and a character
// deletion through NewServer's real PostgreSQL repositories.
func TestCovE_SignFlowAgainstPostgres(t *testing.T) {
	db := covESetupDB(t)
	conf := &cfg.Config{RealClientMode: cfg.ZZ, AutoCreateAccount: true}
	server := NewServer(&Config{Logger: zap.NewNop(), DB: db, ErupeConfig: conf})
	if server.userRepo == nil || server.charRepo == nil || server.sessionRepo == nil || server.noticeRepo == nil {
		t.Fatal("NewServer with DB should wire all repositories")
	}
	spy := &spyConn{readData: covEDSGNPacket("covE_flow", "secret")}
	session := &Session{logger: zap.NewNop(), server: server, rawConn: newMockConn(), cryptConn: spy}

	// work() reads one packet and dispatches it.
	session.work()

	resp := spy.lastSent()
	if len(resp) < 24 || resp[0] != uint8(SIGN_SUCCESS) {
		t.Fatalf("sign response = %x; want SIGN_SUCCESS", resp)
	}
	if resp[3] != 1 {
		t.Errorf("character count = %d; want 1 (auto-created)", resp[3])
	}
	rbf := byteframe.NewByteFrameFromBytes(resp[4:])
	tokenID := rbf.ReadUint32()
	tok := string(rbf.ReadBytes(16))

	var uid uint32
	if err := db.QueryRow(`SELECT id FROM users WHERE username='covE_flow'`).Scan(&uid); err != nil {
		t.Fatalf("auto-created user missing: %v", err)
	}
	var lastLogin time.Time
	if err := db.QueryRow(`SELECT last_login FROM users WHERE id=$1`, uid).Scan(&lastLogin); err != nil || time.Since(lastLogin) > time.Minute {
		t.Errorf("last_login not updated: %v,%v", lastLogin, err)
	}
	var cid int
	if err := db.QueryRow(`SELECT id FROM characters WHERE user_id=$1`, uid).Scan(&cid); err != nil {
		t.Fatalf("auto-created character missing: %v", err)
	}
	var stored string
	if err := db.QueryRow(`SELECT token FROM sign_sessions WHERE id=$1`, tokenID).Scan(&stored); err != nil || stored != tok {
		t.Fatalf("sign session = %q,%v; want token %q", stored, err, tok)
	}

	// Second sign-in with the wrong password.
	spy.readData = covEDSGNPacket("covE_flow", "wrong")
	session.work()
	if got := spy.lastSent(); len(got) != 1 || got[0] != uint8(SIGN_EPASS) {
		t.Errorf("wrong password response = %x; want SIGN_EPASS", got)
	}

	// Delete the (new) character with the issued token: hard delete.
	del := byteframe.NewByteFrame()
	del.WriteNullTerminatedBytes([]byte("DELETE:100"))
	del.WriteNullTerminatedBytes([]byte(tok))
	del.WriteUint32(uint32(cid))
	del.WriteUint32(tokenID)
	if err := session.handlePacket(del.Data()); err != nil {
		t.Fatal(err)
	}
	if got := spy.lastSent(); len(got) != 1 || got[0] != 0x01 {
		t.Errorf("DELETE response = %x; want 01", got)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM characters WHERE id=$1`, cid).Scan(&n); err != nil || n != 0 {
		t.Errorf("character rows after delete = %d,%v", n, err)
	}
}

func TestCovE_RegisterDBAccount_PasswordTooLong(t *testing.T) {
	userRepo := &mockSignUserRepo{}
	s := &Server{logger: zap.NewNop(), erupeConfig: defaultConfig(), userRepo: userRepo}
	if _, err := s.registerDBAccount("covE", strings.Repeat("x", 100)); err == nil {
		t.Fatal("registerDBAccount with 100-byte password: expected bcrypt error")
	}
	if userRepo.registered {
		t.Error("Register must not be called when hashing fails")
	}
}

func TestCovE_GetReturnExpiry_Branches(t *testing.T) {
	stored := time.Now().Add(10 * 24 * time.Hour).Truncate(time.Second)
	tests := []struct {
		name       string
		repo       *mockSignUserRepo
		wantStored bool // returned value equals the stored expiry
		wantNew30  bool // returned value is ~now+30d
	}{
		{"last login error falls back to now", &mockSignUserRepo{lastLoginErr: errMockDB, returnExpiry: stored}, true, false},
		{"returning player gets 30 days, update fails", &mockSignUserRepo{lastLogin: time.Now().Add(-100 * 24 * time.Hour), updateReturnExpiryErr: errMockDB, updateLastLoginErr: errMockDB}, false, true},
		{"expiry lookup fails, fallback update fails", &mockSignUserRepo{lastLogin: time.Now(), returnExpiryErr: errMockDB, updateReturnExpiryErr: errMockDB}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Server{logger: zap.NewNop(), erupeConfig: defaultConfig(), userRepo: tt.repo}
			got := s.getReturnExpiry(1)
			if !tt.repo.updateLastLoginCalled {
				t.Error("UpdateLastLogin should always be called")
			}
			switch {
			case tt.wantStored:
				if !got.Equal(stored) {
					t.Errorf("got %v; want stored %v", got, stored)
				}
			case tt.wantNew30:
				if d := time.Until(got); d < 29*24*time.Hour || d > 31*24*time.Hour {
					t.Errorf("got %v; want ~30 days from now", got)
				}
				if !tt.repo.updateReturnExpiryCalled {
					t.Error("UpdateReturnExpiry should be called")
				}
			default:
				if time.Since(got) > time.Minute || !tt.repo.updateReturnExpiryCalled {
					t.Errorf("got %v (update called %v); want ~now and fallback update", got, tt.repo.updateReturnExpiryCalled)
				}
			}
		})
	}
}

func TestCovE_DeleteCharacter_IsNewError(t *testing.T) {
	charRepo := &mockSignCharacterRepo{isNewErr: errMockDB}
	s := &Server{logger: zap.NewNop(), erupeConfig: defaultConfig(), charRepo: charRepo,
		sessionRepo: &mockSignSessionRepo{validateResult: true}}
	if err := s.deleteCharacter(5, "tok", 1); err != errMockDB {
		t.Errorf("deleteCharacter err = %v; want errMockDB", err)
	}
	if charRepo.hardDeleteCalled || charRepo.softDeleteCalled {
		t.Error("no delete should happen when IsNewCharacter fails")
	}
}

func TestCovE_MakeSignResponse_RepoErrors(t *testing.T) {
	// GetForUser fails: response still built, with zero characters.
	charRepo := &mockSignCharacterRepo{getForUserErr: errMockDB, newCharCount: 1}
	session, _ := newHandlerSession(&mockSignUserRepo{}, charRepo, &mockSignSessionRepo{registerUIDTokenID: 9}, defaultConfig())
	resp := session.makeSignResponse(1)
	if len(resp) < 4 || resp[0] != uint8(SIGN_SUCCESS) || resp[3] != 0 {
		t.Errorf("response head = %x; want success with 0 chars", resp[:4])
	}

	// Friends / guildmates lookups fail per character: those are skipped.
	charRepo = &mockSignCharacterRepo{
		characters:       []character{{ID: 7, Name: "covE"}},
		getFriendsErr:    errMockDB,
		getGuildmatesErr: errMockDB,
	}
	session, _ = newHandlerSession(&mockSignUserRepo{}, charRepo, &mockSignSessionRepo{}, defaultConfig())
	if got := session.server.getFriendsForCharacters(charRepo.characters); len(got) != 0 {
		t.Errorf("friends = %v; want empty", got)
	}
	if got := session.server.getGuildmatesForCharacters(charRepo.characters); len(got) != 0 {
		t.Errorf("guildmates = %v; want empty", got)
	}
	resp = session.makeSignResponse(1)
	if len(resp) < 4 || resp[0] != uint8(SIGN_SUCCESS) || resp[3] != 1 {
		t.Errorf("response head = %x; want success with 1 char", resp[:4])
	}
}

func TestCovE_StartSignCapture_Failures(t *testing.T) {
	newServer := func(dir string) *Server {
		return &Server{logger: zap.NewNop(), erupeConfig: &cfg.Config{
			Capture: cfg.CaptureOptions{Enabled: true, CaptureSign: true, OutputDir: dir},
		}}
	}
	conn := &spyConn{}
	addr := newMockConn().RemoteAddr()

	// OutputDir below a regular file: MkdirAll fails.
	file := filepath.Join(t.TempDir(), "covE_file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got, cleanup := startSignCapture(newServer(filepath.Join(file, "sub")), conn, addr)
	cleanup()
	if got != conn {
		t.Error("MkdirAll failure should return the original conn")
	}

	// Read-only directory: os.Create fails (not enforced for root).
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission checks are bypassed")
	}
	ro := filepath.Join(t.TempDir(), "covE_ro")
	if err := os.Mkdir(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	got, cleanup = startSignCapture(newServer(ro), conn, addr)
	cleanup()
	if got != conn {
		t.Error("Create failure should return the original conn")
	}
	if entries, _ := os.ReadDir(ro); len(entries) != 0 {
		t.Errorf("no capture file expected, got %d entries", len(entries))
	}
}
