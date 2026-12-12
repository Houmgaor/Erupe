package api

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cfg "erupe-ce/config"
	"erupe-ce/server/channelserver/compression/nullcomp"
)

// exportServer builds an APIServer with save export enabled and the given
// character repository state.
func exportServer(t *testing.T, repo *mockAPICharacterRepo) *APIServer {
	t.Helper()
	conf := NewExportTestConfig()
	return &APIServer{
		logger:      NewTestLogger(t),
		erupeConfig: conf,
		sessionRepo: &mockAPISessionRepo{userID: 1},
		charRepo:    repo,
	}
}

// compressedSave returns a nullcomp-compressed blob and its SHA-256.
func compressedSave(t *testing.T, raw []byte) (comp, hash []byte) {
	t.Helper()
	comp, err := nullcomp.Compress(raw)
	if err != nil {
		t.Fatalf("compress: %v", err)
	}
	sum := sha256.Sum256(raw)
	return comp, sum[:]
}

func exportRequest(t *testing.T, s *APIServer, method, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	router := newTestRouter(s)
	var req *http.Request
	if body != nil {
		req = httptest.NewRequest(method, path, bytes.NewReader(body))
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	req.Header.Set("Authorization", "Bearer valid-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestExportSave_Disabled(t *testing.T) {
	conf := NewTestConfig()
	conf.SavedataExport = cfg.SavedataExportOptions{Enabled: false}
	s := &APIServer{
		logger:      NewTestLogger(t),
		erupeConfig: conf,
		sessionRepo: &mockAPISessionRepo{userID: 1},
		charRepo:    &mockAPICharacterRepo{},
	}
	rec := exportRequest(t, s, "GET", "/v2/characters/5/export", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 when export is disabled", rec.Code)
	}
}

func TestExportSave_Success(t *testing.T) {
	comp, hash := compressedSave(t, []byte("raw save data"))
	repo := &mockAPICharacterRepo{
		isNewResult: false,
		saveState:   &CharacterSaveState{SavedataHash: hash},
		exportResult: map[string]interface{}{
			"name":          "Hunter",
			"savedata":      base64.StdEncoding.EncodeToString(comp),
			"savedata_hash": base64.StdEncoding.EncodeToString(hash),
		},
	}
	s := exportServer(t, repo)

	rec := exportRequest(t, s, "GET", "/v2/characters/5/export", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, "erupe-char-5.json") {
		t.Errorf("Content-Disposition = %q, want attachment filename", got)
	}

	var resp SaveExportResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Manifest.Format != saveExportFormat {
		t.Errorf("format = %q, want %q", resp.Manifest.Format, saveExportFormat)
	}
	if resp.Manifest.ClientMode != s.erupeConfig.ClientMode {
		t.Errorf("client mode = %q, want %q", resp.Manifest.ClientMode, s.erupeConfig.ClientMode)
	}
	if resp.Manifest.CharacterID != 5 || resp.Manifest.Name != "Hunter" {
		t.Errorf("manifest = %+v, want char 5 / Hunter", resp.Manifest)
	}
	if resp.Character["name"] != "Hunter" {
		t.Errorf("character name = %v, want Hunter", resp.Character["name"])
	}
}

func TestExportSave_NewCharacter(t *testing.T) {
	repo := &mockAPICharacterRepo{isNewResult: true}
	s := exportServer(t, repo)
	rec := exportRequest(t, s, "GET", "/v2/characters/5/export", nil)
	if rec.Code != http.StatusConflict {
		t.Errorf("status = %d, want 409 for an unfinished character", rec.Code)
	}
}

func TestExportSave_NotFound(t *testing.T) {
	repo := &mockAPICharacterRepo{isNewErr: sql.ErrNoRows}
	s := exportServer(t, repo)
	rec := exportRequest(t, s, "GET", "/v2/characters/999/export", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestExportSave_ForeignCharacterLooksMissing(t *testing.T) {
	// The repository scopes by user_id; a character owned by someone else
	// surfaces as sql.ErrNoRows and must not be distinguishable from a
	// non-existent one.
	repo := &mockAPICharacterRepo{
		isNewResult:  false,
		saveStateErr: sql.ErrNoRows,
	}
	s := exportServer(t, repo)
	rec := exportRequest(t, s, "GET", "/v2/characters/5/export", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestExportSave_IntegrityFailure(t *testing.T) {
	comp, _ := compressedSave(t, []byte("raw save data"))
	wrong := sha256.Sum256([]byte("something else"))
	repo := &mockAPICharacterRepo{
		saveState: &CharacterSaveState{SavedataHash: wrong[:]},
		exportResult: map[string]interface{}{
			"savedata": base64.StdEncoding.EncodeToString(comp),
		},
	}
	s := exportServer(t, repo)
	rec := exportRequest(t, s, "GET", "/v2/characters/5/export", nil)
	if rec.Code != http.StatusConflict {
		t.Errorf("status = %d, want 409 when the save fails its checksum", rec.Code)
	}
}

func TestExportSave_IntegrityFailureIgnoredWhenDisabled(t *testing.T) {
	comp, _ := compressedSave(t, []byte("raw save data"))
	wrong := sha256.Sum256([]byte("something else"))
	repo := &mockAPICharacterRepo{
		saveState: &CharacterSaveState{SavedataHash: wrong[:]},
		exportResult: map[string]interface{}{
			"savedata": base64.StdEncoding.EncodeToString(comp),
		},
	}
	s := exportServer(t, repo)
	s.erupeConfig.DisableSaveIntegrityCheck = true
	rec := exportRequest(t, s, "GET", "/v2/characters/5/export", nil)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 with DisableSaveIntegrityCheck", rec.Code)
	}
}

func TestExportSave_RateLimited(t *testing.T) {
	comp, hash := compressedSave(t, []byte("raw save data"))
	repo := &mockAPICharacterRepo{
		saveState: &CharacterSaveState{SavedataHash: hash},
		exportResult: map[string]interface{}{
			"savedata": base64.StdEncoding.EncodeToString(comp),
		},
	}
	s := exportServer(t, repo)
	s.erupeConfig.SavedataExport.MaxExportsPerHr = 2

	for i := 0; i < 2; i++ {
		if rec := exportRequest(t, s, "GET", "/v2/characters/5/export", nil); rec.Code != http.StatusOK {
			t.Fatalf("export %d: status = %d, want 200", i, rec.Code)
		}
	}
	rec := exportRequest(t, s, "GET", "/v2/characters/5/export", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429 on the third export", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 response should carry Retry-After")
	}
}

func TestExportSave_Unauthenticated(t *testing.T) {
	s := exportServer(t, &mockAPICharacterRepo{})
	router := newTestRouter(s)
	req := httptest.NewRequest("GET", "/v2/characters/5/export", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}

// --- import token ---

func TestIssueImportToken_Disabled(t *testing.T) {
	conf := NewTestConfig()
	conf.SavedataExport = cfg.SavedataExportOptions{Enabled: false}
	s := &APIServer{
		logger:      NewTestLogger(t),
		erupeConfig: conf,
		sessionRepo: &mockAPISessionRepo{userID: 1},
		charRepo:    &mockAPICharacterRepo{},
	}
	rec := exportRequest(t, s, "POST", "/v2/characters/5/import-token", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 when disabled", rec.Code)
	}
}

func TestIssueImportToken_Success(t *testing.T) {
	repo := &mockAPICharacterRepo{isNewResult: false}
	s := exportServer(t, repo)

	rec := exportRequest(t, s, "POST", "/v2/characters/5/import-token", nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var resp ImportTokenResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Token) < 32 {
		t.Errorf("token = %q, too short", resp.Token)
	}
	expiry, err := time.Parse(time.RFC3339, resp.ExpiresAt)
	if err != nil {
		t.Fatalf("expires_at = %q: %v", resp.ExpiresAt, err)
	}
	if d := time.Until(expiry); d < 59*time.Minute {
		t.Errorf("token expires in %v, want ~1h", d)
	}
}

func TestIssueImportToken_NotOwned(t *testing.T) {
	repo := &mockAPICharacterRepo{
		isNewResult:         false,
		grantImportTokenErr: sql.ErrNoRows,
	}
	s := exportServer(t, repo)
	rec := exportRequest(t, s, "POST", "/v2/characters/5/import-token", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 when the character is not the caller's", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "owned") {
		t.Error("error message should not reveal ownership details")
	}
}

func TestIssueImportToken_NewCharacter(t *testing.T) {
	repo := &mockAPICharacterRepo{isNewResult: true}
	s := exportServer(t, repo)
	rec := exportRequest(t, s, "POST", "/v2/characters/5/import-token", nil)
	if rec.Code != http.StatusConflict {
		t.Errorf("status = %d, want 409", rec.Code)
	}
}

func TestIssueImportToken_RateLimited(t *testing.T) {
	repo := &mockAPICharacterRepo{isNewResult: false}
	s := exportServer(t, repo)
	s.erupeConfig.SavedataExport.MaxTokensPerHr = 1

	if rec := exportRequest(t, s, "POST", "/v2/characters/5/import-token", nil); rec.Code != http.StatusCreated {
		t.Fatalf("first: status = %d, want 201", rec.Code)
	}
	if rec := exportRequest(t, s, "POST", "/v2/characters/5/import-token", nil); rec.Code != http.StatusTooManyRequests {
		t.Errorf("second: status = %d, want 429", rec.Code)
	}
}

// --- import checksum verification ---

func importBody(t *testing.T, character map[string]interface{}) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]interface{}{
		"import_token": "tok",
		"character":    character,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return body
}

func TestImportSave_ChecksumMatches(t *testing.T) {
	comp, hash := compressedSave(t, []byte("raw save data"))
	repo := &mockAPICharacterRepo{}
	s := exportServer(t, repo)
	router := newTestRouter(s)

	body := importBody(t, map[string]interface{}{
		"savedata":      base64.StdEncoding.EncodeToString(comp),
		"savedata_hash": base64.StdEncoding.EncodeToString(hash),
	})
	req := httptest.NewRequest("POST", "/v2/characters/5/import", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer valid-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if len(repo.Imports) != 1 {
		t.Fatalf("imports = %d, want 1", len(repo.Imports))
	}
	if !bytes.Equal(repo.Imports[0].SavedataHash, hash) {
		t.Error("stored hash should be recomputed from the blob")
	}
}

func TestImportSave_ChecksumMismatch(t *testing.T) {
	comp, _ := compressedSave(t, []byte("raw save data"))
	wrong := sha256.Sum256([]byte("tampered save"))
	repo := &mockAPICharacterRepo{}
	s := exportServer(t, repo)
	router := newTestRouter(s)

	body := importBody(t, map[string]interface{}{
		"savedata":      base64.StdEncoding.EncodeToString(comp),
		"savedata_hash": base64.StdEncoding.EncodeToString(wrong[:]),
	})
	req := httptest.NewRequest("POST", "/v2/characters/5/import", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer valid-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 on checksum mismatch", rec.Code)
	}
	if len(repo.Imports) != 0 {
		t.Error("nothing should be written when the checksum fails")
	}
}

func TestImportSave_NoHashIsAccepted(t *testing.T) {
	comp, hash := compressedSave(t, []byte("raw save data"))
	repo := &mockAPICharacterRepo{}
	s := exportServer(t, repo)
	router := newTestRouter(s)

	body := importBody(t, map[string]interface{}{
		"savedata": base64.StdEncoding.EncodeToString(comp),
	})
	req := httptest.NewRequest("POST", "/v2/characters/5/import", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer valid-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if len(repo.Imports) != 1 || !bytes.Equal(repo.Imports[0].SavedataHash, hash) {
		t.Error("hash should be computed when the export carries none (legacy saveutil file)")
	}
}

func TestNewSelfServiceToken(t *testing.T) {
	s := exportServer(t, &mockAPICharacterRepo{})
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tok, expiry := s.newSelfServiceToken(now, "")
	if len(tok) < 32 {
		t.Errorf("token too short: %q", tok)
	}
	if !expiry.Equal(now.Add(time.Hour)) {
		t.Errorf("expiry = %v, want one hour after now", expiry)
	}
	other, _ := s.newSelfServiceToken(now, "")
	if tok == other {
		t.Error("tokens must not repeat")
	}
	if got, _ := s.newSelfServiceToken(now, "fixed"); got != "fixed" {
		t.Errorf("override = %q, want fixed", got)
	}
}
