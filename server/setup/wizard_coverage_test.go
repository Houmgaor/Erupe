package setup

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"erupe-ce/server/binsync"

	_ "github.com/lib/pq"
	"go.uber.org/zap"
)

// covDDB describes the test PostgreSQL server from the TEST_DB_* variables
// (same defaults as the api and migrations tests).
type covDDB struct {
	host, user, password, name string
	port                       int
}

func covDEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// covDTestDB returns the connection parameters, skipping when the server
// cannot be reached.
func covDTestDB(t *testing.T) covDDB {
	t.Helper()
	port, err := strconv.Atoi(covDEnv("TEST_DB_PORT", "5433"))
	if err != nil {
		t.Skipf("bad TEST_DB_PORT: %v", err)
	}
	d := covDDB{
		host:     covDEnv("TEST_DB_HOST", "localhost"),
		port:     port,
		user:     covDEnv("TEST_DB_USER", "test"),
		password: covDEnv("TEST_DB_PASSWORD", "test"),
		name:     covDEnv("TEST_DB_NAME", "erupe_test"),
	}
	db, err := sql.Open("postgres", fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s sslmode=disable connect_timeout=3",
		d.host, d.port, d.user, d.password, d.name))
	if err != nil {
		t.Skipf("test database unavailable: %v", err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Ping(); err != nil {
		t.Skipf("test database unavailable: %v", err)
	}
	return d
}

func covDNewWizard() *wizardServer {
	return &wizardServer{logger: zap.NewNop(), done: make(chan struct{})}
}

func covDDropDB(t *testing.T, d covDDB, name string) {
	t.Helper()
	db, err := sql.Open("postgres", fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=postgres sslmode=disable",
		d.host, d.port, d.user, d.password))
	if err != nil {
		return
	}
	defer func() { _ = db.Close() }()
	_, _ = db.Exec(`DROP DATABASE IF EXISTS "` + name + `" WITH (FORCE)`)
}

func TestCovD_TestDBConnection(t *testing.T) {
	d := covDTestDB(t)

	// Existing database: its schema is whatever earlier tests left, so only
	// reachability and existence are pinned.
	st, err := testDBConnection(d.host, d.port, d.user, d.password, d.name)
	if err != nil || !st.ServerReachable || !st.DatabaseExists {
		t.Fatalf("existing db: %+v, %v", st, err)
	}
	if st.TablesExist != (st.TableCount > 0) {
		t.Fatalf("inconsistent table status %+v", st)
	}

	st, err = testDBConnection(d.host, d.port, d.user, d.password, "covd_no_such_database")
	if err != nil || !st.ServerReachable || st.DatabaseExists || st.TablesExist {
		t.Fatalf("missing db: %+v, %v", st, err)
	}

	if _, err := testDBConnection("127.0.0.1", 1, "x", "y", "z"); err == nil || !strings.Contains(err.Error(), "cannot reach") {
		t.Fatalf("unreachable server: %v", err)
	}
}

func TestCovD_HandleTestDB(t *testing.T) {
	d := covDTestDB(t)
	ws := covDNewWizard()
	body, _ := json.Marshal(testDBRequest{Host: d.host, Port: d.port, User: d.user, Password: d.password, DBName: d.name})
	w := httptest.NewRecorder()
	ws.handleTestDB(w, httptest.NewRequest(http.MethodPost, "/api/setup/test-db", strings.NewReader(string(body))))
	var resp map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	status, _ := resp["status"].(map[string]interface{})
	if w.Code != http.StatusOK || resp["error"] != nil || status["databaseExists"] != true {
		t.Fatalf("handleTestDB: %d %v", w.Code, resp)
	}

	body, _ = json.Marshal(testDBRequest{Host: "127.0.0.1", Port: 1, User: "x", DBName: "y"})
	w = httptest.NewRecorder()
	ws.handleTestDB(w, httptest.NewRequest(http.MethodPost, "/api/setup/test-db", strings.NewReader(string(body))))
	resp = nil
	_ = json.NewDecoder(w.Body).Decode(&resp)
	if w.Code != http.StatusOK || resp["error"] == nil {
		t.Fatalf("handleTestDB unreachable: %d %v", w.Code, resp)
	}
}

func TestCovD_HandleInitDBCreatesAndSeeds(t *testing.T) {
	d := covDTestDB(t)
	name := fmt.Sprintf("%s_covd_wizard_%d", d.name, time.Now().UnixNano()%1000000)
	covDDropDB(t, d, name)
	t.Cleanup(func() { covDDropDB(t, d, name) })

	ws := covDNewWizard()
	req := initDBRequest{Host: d.host, Port: d.port, User: d.user, Password: d.password, DBName: name,
		CreateDB: true, ApplySchema: true, ApplyBundled: true}
	body, _ := json.Marshal(req)
	w := httptest.NewRecorder()
	ws.handleInitDB(w, httptest.NewRequest(http.MethodPost, "/api/setup/init-db", strings.NewReader(string(body))))
	var resp struct {
		Success bool     `json:"success"`
		Log     []string `json:"log"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Success {
		if strings.Contains(strings.Join(resp.Log, " "), "permission denied") {
			t.Skipf("test role cannot create databases: %v", resp.Log)
		}
		t.Fatalf("init failed: %v", resp.Log)
	}
	joined := strings.Join(resp.Log, "\n")
	for _, want := range []string{"Database created successfully", "Schema migrations applied", "Bundled data applied", "complete"} {
		if !strings.Contains(joined, want) {
			t.Errorf("log lacks %q: %v", want, resp.Log)
		}
	}
	st, err := testDBConnection(d.host, d.port, d.user, d.password, name)
	if err != nil || !st.TablesExist {
		t.Fatalf("created db status: %+v, %v", st, err)
	}

	// Creating it a second time fails and stops before migrating.
	req.ApplySchema, req.ApplyBundled = false, false
	body, _ = json.Marshal(req)
	w = httptest.NewRecorder()
	ws.handleInitDB(w, httptest.NewRequest(http.MethodPost, "/api/setup/init-db", strings.NewReader(string(body))))
	resp.Success, resp.Log = true, nil
	_ = json.NewDecoder(w.Body).Decode(&resp)
	if resp.Success || !strings.Contains(strings.Join(resp.Log, " "), "ERROR") {
		t.Fatalf("duplicate create: %+v", resp)
	}
	if err := createDatabase(d.host, d.port, d.user, d.password, name); err == nil {
		t.Fatal("createDatabase over an existing database succeeded")
	}
}

func TestCovD_HandleInitDBUnreachable(t *testing.T) {
	ws := covDNewWizard()
	for _, req := range []initDBRequest{
		{Host: "127.0.0.1", Port: 1, User: "x", DBName: "y", ApplySchema: true},
		{Host: "127.0.0.1", Port: 1, User: "x", DBName: "y", ApplyBundled: true},
	} {
		body, _ := json.Marshal(req)
		w := httptest.NewRecorder()
		ws.handleInitDB(w, httptest.NewRequest(http.MethodPost, "/api/setup/init-db", strings.NewReader(string(body))))
		var resp struct {
			Success bool     `json:"success"`
			Log     []string `json:"log"`
		}
		if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
			t.Fatal(err)
		}
		if resp.Success || !strings.Contains(resp.Log[len(resp.Log)-1], "ERROR") {
			t.Fatalf("unreachable init %+v: %+v", req, resp)
		}
	}
}

func TestCovD_CheckQuestFiles(t *testing.T) {
	dir := t.TempDir()
	if st := checkQuestFiles(dir); st.QuestsFound || st.QuestCount != 0 || st.Dir != dir {
		t.Fatalf("no quests dir: %+v", st)
	}
	qd := filepath.Join(dir, "quests")
	if err := os.MkdirAll(filepath.Join(qd, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"a.bin", "b.bin"} {
		if err := os.WriteFile(filepath.Join(qd, f), []byte{1}, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if st := checkQuestFiles(dir); !st.QuestsFound || st.QuestCount != 2 {
		t.Fatalf("two quests: %+v", st)
	}
}

func TestCovD_HandleCheckQuestsAndPresets(t *testing.T) {
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })
	dir := t.TempDir()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	ws := covDNewWizard()
	h := routes(ws)

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/setup/check-quests", nil))
	var qs QuestStatus
	if err := json.NewDecoder(w.Body).Decode(&qs); err != nil {
		t.Fatalf("check-quests %d: %v", w.Code, err)
	}
	if w.Code != http.StatusOK || qs.QuestsFound || qs.Dir == "" {
		t.Fatalf("check-quests: %d %+v", w.Code, qs)
	}

	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/setup/presets", nil))
	var pr struct {
		Presets []PresetInfo `json:"presets"`
	}
	if err := json.NewDecoder(w.Body).Decode(&pr); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, p := range pr.Presets {
		ids[p.ID] = true
		if p.Channels <= 0 || p.Name == "" {
			t.Errorf("preset %+v", p)
		}
	}
	for _, id := range []string{"solo", "small", "community", "rebalanced"} {
		if !ids[id] {
			t.Errorf("missing preset %s", id)
		}
	}
}

func TestCovD_BuildDefaultConfigPresets(t *testing.T) {
	solo := buildDefaultConfig(FinishRequest{Preset: "solo"})
	gp, ok := solo["GameplayOptions"].(map[string]interface{})
	if !ok || gp["HRPMultiplier"] != 3.0 {
		t.Fatalf("solo gameplay = %v", solo["GameplayOptions"])
	}
	if _, ok := solo["Entrance"]; !ok {
		t.Fatal("solo has no Entrance override")
	}
	community := buildDefaultConfig(FinishRequest{Preset: "community"})
	if _, ok := community["GameplayOptions"]; ok {
		t.Fatal("community preset should add no gameplay overrides")
	}
	// Every preset the wizard offers, except community, has overrides.
	for _, p := range availablePresets() {
		_, has := presetConfigs()[p.ID]
		if has == (p.ID == "community") {
			t.Errorf("preset %s overrides present = %v", p.ID, has)
		}
	}
}

func TestCovD_SyncBinDataFailures(t *testing.T) {
	dir := t.TempDir()
	// Unreachable manifest.
	st := syncBinData(dir, "http://127.0.0.1:1/manifest.json")
	if st.Success || len(st.Log) == 0 || !strings.Contains(st.Log[len(st.Log)-1], "ERROR") {
		t.Fatalf("unreachable manifest: %+v", st)
	}

	// A manifest whose file cannot be fetched: reported as failed.
	content := []byte("{}")
	sum := sha256.Sum256(content)
	mux := http.NewServeMux()
	mux.HandleFunc("/manifest.json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(binsync.Manifest{
			Version: binsync.ManifestVersion,
			Files: map[string]binsync.FileEntry{
				"rengoku_data.json": {SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))},
			},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	st = syncBinData(dir, srv.URL+"/manifest.json")
	if st.Success {
		t.Fatalf("missing file reported success: %+v", st)
	}
	if !strings.Contains(strings.Join(st.Log, "\n"), "FAILED rengoku_data.json") {
		t.Fatalf("log = %v", st.Log)
	}
}

func TestCovD_WriteConfigErrors(t *testing.T) {
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })
	dir := t.TempDir()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	// Unmarshalable value.
	if err := writeConfig(map[string]interface{}{"x": make(chan int)}); err == nil || !strings.Contains(err.Error(), "marshalling") {
		t.Fatalf("marshal error: %v", err)
	}
	// config.json is a directory: the write fails, and handleFinish says so.
	if err := os.Mkdir(filepath.Join(dir, "config.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeConfig(map[string]interface{}{}); err == nil || !strings.Contains(err.Error(), "writing") {
		t.Fatalf("write error: %v", err)
	}
	ws := covDNewWizard()
	w := httptest.NewRecorder()
	ws.handleFinish(w, httptest.NewRequest(http.MethodPost, "/api/setup/finish", strings.NewReader(`{"host":"1.2.3.4"}`)))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("finish: %d %s", w.Code, w.Body)
	}
	select {
	case <-ws.done:
		t.Fatal("done closed after a failed write")
	default:
	}
}
