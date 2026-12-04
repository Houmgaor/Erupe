package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestAPI(t *testing.T, token string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()

	mux.HandleFunc("/v2/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"token": token})
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/v2/version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"name": "Erupe-CE", "version": "9.6.2", "commit": "abc", "clientMode": "ZZ",
		})
	})
	admin := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+token {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized", "message": "bad token"})
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("/v2/admin/players", admin(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"players": []map[string]interface{}{
				{"charId": 42, "name": "Hunter", "channelPort": 54004, "stageId": "hs_l0", "playtime": 3660},
			},
		})
	}))
	mux.HandleFunc("/v2/admin/raviente", admin(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"channels": []map[string]interface{}{
				{"channelPort": 54004, "semaphore": "hs_l0u111111k5", "players": 3, "started": false, "multiplier": 1.33},
			},
		})
	}))
	mux.HandleFunc("/v2/admin/raviente/start", admin(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"channelPort": 54004, "players": 3, "started": true, "multiplier": 1,
		})
	}))
	mux.HandleFunc("/v2/admin/raviente/stop", admin(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	return httptest.NewServer(mux)
}

func TestCLILoginAndCommands(t *testing.T) {
	srv := newTestAPI(t, "test-token")
	defer srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "cli.json")
	t.Setenv("ERUPE_CLI_CONFIG", cfgPath)
	t.Setenv("ERUPE_API_TOKEN", "")
	t.Setenv("ERUPE_SERVER", "")
	t.Setenv("ERUPE_PASSWORD", "")

	var out, errOut bytes.Buffer

	// login stores the token
	code := run([]string{"login", "--server", srv.URL, "--username", "admin", "--password", "pass"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("login exit=%d stderr=%s", code, errOut.String())
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("config not saved: %v", err)
	}
	if !strings.Contains(string(data), "test-token") {
		t.Fatalf("token not saved: %s", data)
	}

	// players uses the saved token
	out.Reset()
	errOut.Reset()
	code = run([]string{"players", "--server", srv.URL}, &out, &errOut)
	if code != 0 {
		t.Fatalf("players exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Hunter") {
		t.Errorf("players output = %q", out.String())
	}

	// status combines /health and /v2/version
	out.Reset()
	code = run([]string{"status", "--server", srv.URL}, &out, &errOut)
	if code != 0 {
		t.Fatalf("status exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "9.6.2") || !strings.Contains(out.String(), "ZZ") {
		t.Errorf("status output = %q", out.String())
	}
}

func TestCLIRaviente(t *testing.T) {
	srv := newTestAPI(t, "test-token")
	defer srv.Close()

	t.Setenv("ERUPE_CLI_CONFIG", filepath.Join(t.TempDir(), "cli.json"))
	t.Setenv("ERUPE_API_TOKEN", "test-token")
	t.Setenv("ERUPE_SERVER", "")

	var out, errOut bytes.Buffer
	if code := run([]string{"ravi", "status", "--server", srv.URL}, &out, &errOut); code != 0 {
		t.Fatalf("ravi status exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "hs_l0u111111k5") {
		t.Errorf("ravi status output = %q", out.String())
	}

	out.Reset()
	if code := run([]string{"ravi", "start", "--server", srv.URL, "--channel", "54004"}, &out, &errOut); code != 0 {
		t.Fatalf("ravi start exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "started on channel 54004") {
		t.Errorf("ravi start output = %q", out.String())
	}

	out.Reset()
	if code := run([]string{"ravi", "stop", "--server", srv.URL, "--channel", "54004", "--force"}, &out, &errOut); code != 0 {
		t.Fatalf("ravi stop exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "reset") {
		t.Errorf("ravi stop output = %q", out.String())
	}
}

func TestCLIReportsAPIError(t *testing.T) {
	srv := newTestAPI(t, "test-token")
	defer srv.Close()

	t.Setenv("ERUPE_CLI_CONFIG", filepath.Join(t.TempDir(), "cli.json"))
	t.Setenv("ERUPE_API_TOKEN", "wrong-token")
	t.Setenv("ERUPE_SERVER", "")

	var out, errOut bytes.Buffer
	code := run([]string{"players", "--server", srv.URL}, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "bad token") {
		t.Errorf("stderr = %q", errOut.String())
	}
}

func TestOrDash(t *testing.T) {
	if orDash("") != "-" || orDash("x") != "x" {
		t.Error("orDash")
	}
}
