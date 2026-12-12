package api

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

var (
	errCovD       = errors.New("covd failure")
	covDErrNoRows = sql.ErrNoRows
)

// ── Login / Register ────────────────────────────────────────────────────────

func covDLoginServer(t *testing.T, user *mockAPIUserRepo, sess *mockAPISessionRepo, chars *mockAPICharacterRepo) *APIServer {
	t.Helper()
	return &APIServer{
		logger:      NewTestLogger(t),
		erupeConfig: NewTestConfig(),
		userRepo:    user,
		sessionRepo: sess,
		charRepo:    chars,
	}
}

func covDPost(t *testing.T, h http.HandlerFunc, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b)))
	return rec
}

func TestCovD_LoginFailures(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	okUser := func() *mockAPIUserRepo {
		return &mockAPIUserRepo{credentialsID: 1, credentialsPassword: string(hash),
			lastLogin: time.Now(), returnExpiry: time.Now().Add(time.Hour)}
	}
	cases := []struct {
		name  string
		user  *mockAPIUserRepo
		sess  *mockAPISessionRepo
		chars *mockAPICharacterRepo
		want  int
		code  string
	}{
		{"credentials error", &mockAPIUserRepo{credentialsErr: errCovD}, &mockAPISessionRepo{}, &mockAPICharacterRepo{}, 500, "internal_error"},
		{"token error", okUser(), &mockAPISessionRepo{createTokenErr: errCovD}, &mockAPICharacterRepo{}, 500, "internal_error"},
		{"characters error", okUser(), &mockAPISessionRepo{}, &mockAPICharacterRepo{charactersErr: errCovD}, 500, "internal_error"},
		{"no characters", okUser(), &mockAPISessionRepo{createTokenID: 3}, &mockAPICharacterRepo{}, 200, `"characters":[]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := covDLoginServer(t, tc.user, tc.sess, tc.chars)
			rec := covDPost(t, s.Login, "/login", map[string]string{"username": "u", "password": "pw"})
			if rec.Code != tc.want || !strings.Contains(rec.Body.String(), tc.code) {
				t.Fatalf("got %d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestCovD_RegisterFailures(t *testing.T) {
	cases := []struct {
		name string
		user *mockAPIUserRepo
		sess *mockAPISessionRepo
		want int
		code string
	}{
		{"username taken", &mockAPIUserRepo{registerErr: &pq.Error{Code: "23505", Constraint: "users_username_key"}}, &mockAPISessionRepo{}, 400, "username_exists"},
		{"other db error", &mockAPIUserRepo{registerErr: errCovD}, &mockAPISessionRepo{}, 500, "internal_error"},
		{"token error", &mockAPIUserRepo{registerID: 4}, &mockAPISessionRepo{createTokenErr: errCovD}, 500, "internal_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := covDLoginServer(t, tc.user, tc.sess, &mockAPICharacterRepo{})
			rec := covDPost(t, s.Register, "/register", map[string]string{"username": "u", "password": "pw"})
			if rec.Code != tc.want || !strings.Contains(rec.Body.String(), tc.code) {
				t.Fatalf("got %d %s", rec.Code, rec.Body)
			}
		})
	}
}

// ── Characters (legacy body-token paths) ────────────────────────────────────

func TestCovD_LegacyCharacterRoutes(t *testing.T) {
	badToken := &mockAPISessionRepo{userIDErr: errCovD}
	s := covDLoginServer(t, &mockAPIUserRepo{}, badToken, &mockAPICharacterRepo{})
	if rec := covDPost(t, s.CreateCharacter, "/character/create", map[string]string{"token": "x"}); rec.Code != http.StatusUnauthorized {
		t.Errorf("create with bad token: %d", rec.Code)
	}
	if rec := covDPost(t, s.DeleteCharacter, "/character/delete", map[string]any{"token": "x", "charId": 1}); rec.Code != http.StatusUnauthorized {
		t.Errorf("delete with bad token: %d", rec.Code)
	}
	if rec := covDPost(t, s.ExportSave, "/character/export", map[string]any{"token": "x", "charId": 1}); rec.Code != http.StatusNotFound {
		// export disabled in the default test config
		t.Errorf("export disabled: %d", rec.Code)
	}

	// Legacy delete with a valid token removes an unfinished character.
	s = covDLoginServer(t, &mockAPIUserRepo{}, &mockAPISessionRepo{userID: 2}, &mockAPICharacterRepo{isNewResult: true, hardDeleteErr: errCovD})
	if rec := covDPost(t, s.DeleteCharacter, "/character/delete", map[string]any{"token": "x", "charId": 1}); rec.Code != http.StatusInternalServerError {
		t.Errorf("delete hard-delete failure: %d %s", rec.Code, rec.Body)
	}

	// Legacy export: malformed body, bad token, valid token.
	s = exportServer(t, &mockAPICharacterRepo{isNewErr: errCovD})
	rec := httptest.NewRecorder()
	s.ExportSave(rec, httptest.NewRequest(http.MethodPost, "/character/export", strings.NewReader("{")))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("export malformed: %d", rec.Code)
	}
	s.sessionRepo = badToken
	if rec := covDPost(t, s.ExportSave, "/character/export", map[string]any{"token": "x", "charId": 1}); rec.Code != http.StatusUnauthorized {
		t.Errorf("export bad token: %d", rec.Code)
	}
	s.sessionRepo = &mockAPISessionRepo{userID: 1}
	if rec := covDPost(t, s.ExportSave, "/character/export", map[string]any{"token": "x", "charId": 1}); rec.Code != http.StatusInternalServerError {
		t.Errorf("export IsNew failure: %d %s", rec.Code, rec.Body)
	}
}

func TestCovD_V2DeleteCharacterBadID(t *testing.T) {
	s := exportServer(t, &mockAPICharacterRepo{})
	rec := exportRequest(t, s, http.MethodDelete, "/v2/characters/abc", nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Invalid character ID") {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	rec = exportRequest(t, s, http.MethodGet, "/v2/characters/abc/export", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("export bad id: %d %s", rec.Code, rec.Body)
	}
}

// ── Export ───────────────────────────────────────────────────────────────────

func TestCovD_ExportSaveBranches(t *testing.T) {
	comp, hash := compressedSave(t, []byte("raw"))
	good := map[string]interface{}{"savedata": base64.StdEncoding.EncodeToString(comp)}
	cases := []struct {
		name string
		repo *mockAPICharacterRepo
		want int
		code string
	}{
		{"isNew error", &mockAPICharacterRepo{isNewErr: errCovD}, 500, "internal_error"},
		{"state missing", &mockAPICharacterRepo{saveStateErr: covDNoRowsWrapped()}, 404, "not_found"},
		{"state error", &mockAPICharacterRepo{saveStateErr: errCovD}, 500, "internal_error"},
		{"import pending", &mockAPICharacterRepo{saveState: &CharacterSaveState{ImportTokenActive: true}}, 409, "import_pending"},
		{"export error", &mockAPICharacterRepo{saveState: &CharacterSaveState{SavedataHash: hash}, exportErr: errCovD}, 500, "internal_error"},
		{"bad blob", &mockAPICharacterRepo{saveState: &CharacterSaveState{SavedataHash: hash},
			exportResult: map[string]interface{}{"savedata": 5}}, 500, "internal_error"},
		{"ok", &mockAPICharacterRepo{saveState: &CharacterSaveState{SavedataHash: hash}, exportResult: good}, 200, "erupe-save"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := exportServer(t, tc.repo)
			rec := exportRequest(t, s, http.MethodGet, "/v2/characters/5/export", nil)
			if rec.Code != tc.want || !strings.Contains(rec.Body.String(), tc.code) {
				t.Fatalf("got %d %s", rec.Code, rec.Body)
			}
		})
	}
}

func covDNoRowsWrapped() error {
	// sql.ErrNoRows, wrapped so errors.Is is what the handler relies on.
	return &covDWrapped{inner: covDErrNoRows}
}

type covDWrapped struct{ inner error }

func (w *covDWrapped) Error() string { return "wrapped: " + w.inner.Error() }
func (w *covDWrapped) Unwrap() error { return w.inner }

func TestCovD_IssueImportTokenBranches(t *testing.T) {
	cases := []struct {
		name string
		path string
		repo *mockAPICharacterRepo
		want int
	}{
		{"bad id", "/v2/characters/x/import-token", &mockAPICharacterRepo{}, 400},
		{"missing", "/v2/characters/5/import-token", &mockAPICharacterRepo{isNewErr: covDErrNoRows}, 404},
		{"isNew error", "/v2/characters/5/import-token", &mockAPICharacterRepo{isNewErr: errCovD}, 500},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := exportServer(t, tc.repo)
			rec := exportRequest(t, s, http.MethodPost, tc.path, nil)
			if rec.Code != tc.want {
				t.Fatalf("got %d %s", rec.Code, rec.Body)
			}
		})
	}
	// Called without the auth middleware: no user in the context.
	s := exportServer(t, &mockAPICharacterRepo{})
	rec := httptest.NewRecorder()
	s.IssueImportToken(rec, httptest.NewRequest(http.MethodPost, "/v2/characters/5/import-token", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no user: %d", rec.Code)
	}
}

// ── Import ───────────────────────────────────────────────────────────────────

func TestCovD_ImportSaveBranches(t *testing.T) {
	cases := []struct {
		name string
		path string
		body string
		repo *mockAPICharacterRepo
		want int
		code string
	}{
		{"bad id", "/v2/characters/x/import", `{}`, &mockAPICharacterRepo{}, 400, "Invalid character ID"},
		{"malformed", "/v2/characters/5/import", `{`, &mockAPICharacterRepo{}, 400, "Malformed"},
		{"no token", "/v2/characters/5/import", `{"character":{}}`, &mockAPICharacterRepo{}, 400, "missing_token"},
		{"bad blob", "/v2/characters/5/import", `{"import_token":"t","character":{"partner":"!!!"}}`, &mockAPICharacterRepo{}, 400, "partner"},
		{"denied", "/v2/characters/5/import", `{"import_token":"t","character":{}}`, &mockAPICharacterRepo{importSaveErr: errCovD}, 403, "import_denied"},
		// A savedata shorter than the nullcomp header is truncated: refused.
		{"truncated savedata", "/v2/characters/5/import", `{"import_token":"t","character":{"savedata":"AQID"}}`, &mockAPICharacterRepo{}, 400, "savedata decompression failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := exportServer(t, tc.repo)
			rec := exportRequest(t, s, http.MethodPost, tc.path, []byte(tc.body))
			if rec.Code != tc.want || !strings.Contains(rec.Body.String(), tc.code) {
				t.Fatalf("got %d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestCovD_SaveBlobsFromMapEveryField(t *testing.T) {
	keys := []string{"savedata", "decomyset", "hunternavi", "otomoairou", "partner", "platebox",
		"platedata", "platemyset", "rengokudata", "savemercenary", "gacha_items", "house_info",
		"login_boost", "skin_hist", "scenariodata", "savefavoritequest", "mezfes", "savedata_hash"}
	full := map[string]interface{}{}
	for i, k := range keys {
		full[k] = base64.StdEncoding.EncodeToString([]byte{byte(i + 1)})
	}
	b, err := saveBlobsFromMap(full)
	if err != nil {
		t.Fatal(err)
	}
	if b.Savedata[0] != 1 || b.Mezfes[0] != 17 || b.SavedataHash[0] != 18 || b.GachaItems[0] != 11 {
		t.Fatalf("blobs = %+v", b)
	}
	for _, k := range keys {
		m := map[string]interface{}{}
		for kk, v := range full {
			m[kk] = v
		}
		m[k] = 42.0
		if _, err := saveBlobsFromMap(m); err == nil || !strings.Contains(err.Error(), k) {
			t.Errorf("%s: err = %v", k, err)
		}
		m[k] = "%%%"
		if _, err := saveBlobsFromMap(m); err == nil || !strings.Contains(err.Error(), "base64") {
			t.Errorf("%s bad base64: err = %v", k, err)
		}
	}
	if b, err := saveBlobsFromMap(map[string]interface{}{"savedata": nil}); err != nil || b.Savedata != nil {
		t.Fatalf("null field = %v, %v", b.Savedata, err)
	}
}

// ── Login notices ────────────────────────────────────────────────────────────

func TestCovD_LoginNoticesRepoErrorKeepsConfigNotices(t *testing.T) {
	s, _ := covDFailServer(t, errCovD, "ListNotices")
	s.erupeConfig.LoginNotices = []string{"static"}
	d := s.newAuthData(1, 0, 1, "tok", nil)
	if len(d.Notices) == 0 || !strings.Contains(d.Notices[len(d.Notices)-1], "static") {
		t.Fatalf("notices = %v", d.Notices)
	}
}

// ── Screenshots ──────────────────────────────────────────────────────────────

func covDScreenshotRequest(t *testing.T, token string, img []byte) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("token", token)
	if img != nil {
		fw, err := mw.CreateFormFile("img", "shot.jpg")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write(img)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/ss/bbs/upload.php", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func covDScreenshotCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var res struct {
		Code string `xml:"code"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("xml %q: %v", rec.Body.String(), err)
	}
	return res.Code
}

func covDJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCovD_ScreenShotUpload(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shots")
	c := NewTestConfig()
	c.Screenshots.Enabled = true
	c.Screenshots.OutputDir = dir
	c.Screenshots.UploadQuality = 80
	s := &APIServer{logger: NewTestLogger(t), erupeConfig: c}

	// Wrong method.
	rec := httptest.NewRecorder()
	s.ScreenShot(rec, httptest.NewRequest(http.MethodGet, "/api/ss/bbs/upload.php", nil))
	if got := covDScreenshotCode(t, rec); got != "405" {
		t.Errorf("GET: %s", got)
	}
	// Bad token.
	rec = httptest.NewRecorder()
	s.ScreenShot(rec, covDScreenshotRequest(t, "../etc", covDJPEG(t)))
	if got := covDScreenshotCode(t, rec); got != "401" {
		t.Errorf("bad token: %s", got)
	}
	// No image part.
	rec = httptest.NewRecorder()
	s.ScreenShot(rec, covDScreenshotRequest(t, "abc", nil))
	if got := covDScreenshotCode(t, rec); got != "400" {
		t.Errorf("no image: %s", got)
	}
	// Not an image.
	rec = httptest.NewRecorder()
	s.ScreenShot(rec, covDScreenshotRequest(t, "abc", []byte("not a jpeg")))
	if got := covDScreenshotCode(t, rec); got != "400" {
		t.Errorf("garbage image: %s", got)
	}
	// Success with a fresh token: the output directory and the file do not
	// exist yet and are both created.
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("output dir should not exist yet: %v", err)
	}
	rec = httptest.NewRecorder()
	s.ScreenShot(rec, covDScreenshotRequest(t, "abc123", covDJPEG(t)))
	if got := covDScreenshotCode(t, rec); got != "200" {
		t.Fatalf("upload: %s", got)
	}
	written, err := os.ReadFile(filepath.Join(dir, "abc123.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(written)); err != nil {
		t.Fatalf("stored file is not a jpeg: %v", err)
	}

	// And it can be served back.
	rec = httptest.NewRecorder()
	newTestRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ss/bbs/abc123", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(rec.Body.Bytes(), written) {
		t.Fatalf("serve: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	rec = httptest.NewRecorder()
	newTestRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ss/bbs/missing", nil))
	// A missing file answers 404 and serves no image.
	if rec.Code != http.StatusNotFound || rec.Header().Get("Content-Type") == "image/jpeg" {
		t.Fatalf("serve missing: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestCovD_ScreenShotUnwritableDir(t *testing.T) {
	// OutputDir is a regular file: MkdirAll fails.
	f := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := NewTestConfig()
	c.Screenshots.Enabled = true
	c.Screenshots.OutputDir = f
	s := &APIServer{logger: NewTestLogger(t), erupeConfig: c}
	rec := httptest.NewRecorder()
	s.ScreenShot(rec, covDScreenshotRequest(t, "abc", covDJPEG(t)))
	if got := covDScreenshotCode(t, rec); got != "500" {
		t.Fatalf("unwritable dir: %s", got)
	}

	// A directory already sitting at the target file name: Create fails.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "abc.jpg"), 0o755); err != nil {
		t.Fatal(err)
	}
	c.Screenshots.OutputDir = dir
	rec = httptest.NewRecorder()
	s.ScreenShot(rec, covDScreenshotRequest(t, "abc", covDJPEG(t)))
	if got := covDScreenshotCode(t, rec); got != "500" {
		t.Fatalf("create over directory: %s", got)
	}
}

// ── Server status / health ───────────────────────────────────────────────────

func TestCovD_ServerStatusRepoErrors(t *testing.T) {
	c := NewTestConfig()
	c.GameplayOptions.MezFesSwitchMinigame = true
	s := &APIServer{logger: NewTestLogger(t), erupeConfig: c,
		eventRepo: &mockAPIEventRepo{featureWeaponErr: errCovD, eventsErr: errCovD}}
	rec := httptest.NewRecorder()
	s.ServerStatus(rec, httptest.NewRequest(http.MethodGet, "/v2/server/status", nil))
	var resp ServerStatusResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.FeaturedWeapon != nil || resp.Events.FestaActive || resp.Events.DivaActive {
		t.Fatalf("resp = %+v", resp)
	}
	if resp.MezFes == nil || resp.MezFes.Stalls[4] != 2 {
		t.Fatalf("mezfes = %+v", resp.MezFes)
	}
}

func TestCovD_HealthWithDatabase(t *testing.T) {
	db := openTestDB(t)
	s := &APIServer{logger: NewTestLogger(t), erupeConfig: NewTestConfig(), db: db}
	rec := httptest.NewRecorder()
	s.Health(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Fatalf("health: %d %s", rec.Code, rec.Body)
	}
}

func TestCovD_HealthUnreachableDatabase(t *testing.T) {
	db, err := sqlx.Open("postgres", "host=127.0.0.1 port=1 user=x dbname=x sslmode=disable connect_timeout=1")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := &APIServer{logger: NewTestLogger(t), erupeConfig: NewTestConfig(), db: db}
	rec := httptest.NewRecorder()
	s.Health(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unhealthy") {
		t.Fatalf("health: %d %s", rec.Code, rec.Body)
	}
}
