package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// sessionAPIServer records session-action calls and answers minimal bodies.
func sessionAPIServer(t *testing.T) (*httptest.Server, *[]recordedCall) {
	t.Helper()
	var mu sync.Mutex
	var calls []recordedCall

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer op-token" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized", "message": "bad token"})
			return
		}
		call := recordedCall{Method: r.Method, Path: r.URL.RequestURI()}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			_ = json.Unmarshal(raw, &call.Body)
		}
		mu.Lock()
		calls = append(calls, call)
		mu.Unlock()

		if strings.HasPrefix(r.URL.Path, "/v2/admin/channels/") {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"stageId": "hs_l0u1", "sessions": 4})
			return
		}
		if strings.HasSuffix(r.URL.Path, "/courses") {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"course": "NBoost", "enabled": true, "rightsBefore": 12, "rightsAfter": 4108,
			})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestCLIKick(t *testing.T) {
	srv, calls := sessionAPIServer(t)
	code, out, errOut := runCLI(t, srv, "kick", "42", "--reason", "afk")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if len(*calls) != 1 || (*calls)[0].Method != http.MethodPost || (*calls)[0].Path != "/v2/admin/players/42/kick" {
		t.Fatalf("calls = %+v", *calls)
	}
	if (*calls)[0].Body["reason"] != "afk" {
		t.Errorf("reason = %v", (*calls)[0].Body["reason"])
	}
	if !strings.Contains(out, "not a ban") {
		t.Errorf("output should warn that a kick is not a ban: %q", out)
	}
}

func TestCLIKickRejectsBadID(t *testing.T) {
	srv, calls := sessionAPIServer(t)
	if code, _, _ := runCLI(t, srv, "kick", "abc"); code != 2 {
		t.Errorf("exit = %d, want 2", code)
	}
	if len(*calls) != 0 {
		t.Errorf("a request was made for an invalid id: %+v", *calls)
	}
}

func TestCLIReloadStage(t *testing.T) {
	srv, calls := sessionAPIServer(t)
	code, out, errOut := runCLI(t, srv, "reload-stage", "hs_l0u1", "--channel", "54001")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if (*calls)[0].Path != "/v2/admin/channels/54001/reload" {
		t.Errorf("path = %s", (*calls)[0].Path)
	}
	if (*calls)[0].Body["stageId"] != "hs_l0u1" {
		t.Errorf("body = %+v", (*calls)[0].Body)
	}
	if !strings.Contains(out, "4 session") {
		t.Errorf("out = %q", out)
	}
}

func TestCLICourse(t *testing.T) {
	srv, calls := sessionAPIServer(t)
	code, out, errOut := runCLI(t, srv, "course", "7", "--name", "NBoost")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if (*calls)[0].Path != "/v2/admin/users/7/courses" || (*calls)[0].Body["enabled"] != true {
		t.Errorf("call = %+v", (*calls)[0])
	}
	if !strings.Contains(out, "NBoost enabled") {
		t.Errorf("out = %q", out)
	}

	if code, _, e := runCLI(t, srv, "course", "7", "--name", "HL", "--off"); code != 0 {
		t.Fatalf("--off: %d %s", code, e)
	}
	if (*calls)[1].Body["enabled"] != false || (*calls)[1].Body["course"] != "HL" {
		t.Errorf("--off call = %+v", (*calls)[1])
	}
}

func TestCLIKeyQuestAndTeleport(t *testing.T) {
	srv, calls := sessionAPIServer(t)
	kqf := "00112233445566778899aabbccddeeff"
	if code, _, e := runCLI(t, srv, "keyquest", "42", "--kqf", kqf); code != 0 {
		t.Fatalf("keyquest: %d %s", code, e)
	}
	if (*calls)[0].Method != http.MethodPut || (*calls)[0].Body["kqf"] != kqf {
		t.Errorf("keyquest call = %+v", (*calls)[0])
	}
	if code, _, _ := runCLI(t, srv, "keyquest", "42", "--kqf", "0011"); code != 2 {
		t.Errorf("short kqf: exit = %d, want 2", code)
	}

	if code, _, e := runCLI(t, srv, "teleport", "42", "--stage", "hs_l0u1"); code != 0 {
		t.Fatalf("teleport: %d %s", code, e)
	}
	if (*calls)[1].Path != "/v2/admin/players/42/teleport" {
		t.Errorf("teleport call = %+v", (*calls)[1])
	}
	if code, _, _ := runCLI(t, srv, "teleport", "42"); code != 2 {
		t.Errorf("missing --stage: exit = %d, want 2", code)
	}
}

func TestCLITeleportDisabledIsReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "forbidden", "message": "teleport is disabled by server configuration",
		})
	}))
	t.Cleanup(srv.Close)
	code, _, errOut := runCLI(t, srv, "teleport", "42", "--stage", "x")
	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	if !strings.Contains(errOut, "disabled") {
		t.Errorf("stderr should explain it is disabled: %q", errOut)
	}
}
