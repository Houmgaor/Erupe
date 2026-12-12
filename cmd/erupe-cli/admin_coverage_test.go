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

type covECall struct {
	Method string
	Path   string
	Body   map[string]interface{}
}

// covEServer answers every request with the given status and body, recording calls.
func covEServer(t *testing.T, status int, body string) (*httptest.Server, func() []covECall) {
	t.Helper()
	var mu sync.Mutex
	var calls []covECall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := covECall{Method: r.Method, Path: r.URL.RequestURI()}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			_ = json.Unmarshal(raw, &c.Body)
		}
		mu.Lock()
		calls = append(calls, c)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []covECall {
		mu.Lock()
		defer mu.Unlock()
		return append([]covECall(nil), calls...)
	}
}

// TestCovE_AdminUsageErrors: argument problems are rejected locally with
// exit code 2 and no request reaches the server.
func TestCovE_AdminUsageErrors(t *testing.T) {
	srv, calls := covEServer(t, http.StatusOK, `{}`)
	cases := [][]string{
		{"ban", "--bogus"},
		{"ban"},
		{"unban", "--bogus"},
		{"unban", "x"},
		{"op", "--bogus"},
		{"op", "4"},
		{"op", "abc", "on"},
		{"op", "4", "maybe"},
		{"rights", "--bogus"},
		{"rights", "4"},
		{"rights", "abc", "12"},
		{"rights", "4", "-x1"},
		{"rights", "4", "notamask"},
		{"users", "--bogus"},
		{"notice"},
		{"notice", "list", "--bogus"},
		{"notice", "add", "--bogus"},
		{"notice", "add"},
		{"distribution"},
		{"distribution", "list", "--bogus"},
		{"distribution", "get", "0"},
		{"distribution", "add", "--bogus"},
		{"distribution", "add", "--items", "1:0"},
		{"distribution", "frob"},
		{"event"},
		{"event", "list", "--bogus"},
		{"event", "start", "--bogus"},
		{"event", "start"},
		{"event", "start", "carnival"},
		{"event", "stop", "--bogus"},
		{"event", "stop", "carnival"},
		{"event", "frob"},
		{"content"},
		{"content", "reload", "--bogus"},
		{"audit", "--bogus"},
		{"config", "show", "--bogus"},
		{"version", "--bogus"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			before := len(calls())
			code, out, errOut := runCLI(t, srv, args...)
			if code != 2 {
				t.Errorf("exit = %d, want 2 (stdout %q, stderr %q)", code, out, errOut)
			}
			if errOut == "" {
				t.Error("expected a usage message on stderr")
			}
			if n := len(calls()) - before; n != 0 {
				t.Errorf("%d request(s) sent for invalid input", n)
			}
		})
	}
}

// TestCovE_AdminServerErrors: an API error surfaces on stderr with exit 1.
func TestCovE_AdminServerErrors(t *testing.T) {
	srv, _ := covEServer(t, http.StatusInternalServerError, `{"error":"internal","message":"covE boom"}`)
	cases := [][]string{
		{"ban", "4"},
		{"unban", "4"},
		{"op", "4", "off"},
		{"rights", "4", "12"},
		{"notice", "list"},
		{"notice", "add", "hello"},
		{"distribution", "list"},
		{"distribution", "add", "--items", "1:1"},
		{"event", "list"},
		{"event", "start", "diva"},
		{"event", "stop", "vs"},
		{"content", "reload"},
		{"audit"},
		{"config", "show"},
		{"version"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			code, _, errOut := runCLI(t, srv, args...)
			if code != 1 {
				t.Errorf("exit = %d, want 1", code)
			}
			if !strings.Contains(errOut, "covE boom") {
				t.Errorf("stderr %q does not carry the API message", errOut)
			}
		})
	}
}

func TestCovE_AdminRequestBodies(t *testing.T) {
	srv, calls := covEServer(t, http.StatusOK, `{"id": 9, "removed": 4}`)

	tests := []struct {
		args     []string
		method   string
		path     string
		wantBody map[string]interface{}
		wantOut  string
	}{
		{[]string{"ban", "5", "--expires", "2027-01-01T00:00:00Z"}, http.MethodPost, "/v2/admin/users/5/ban",
			map[string]interface{}{"expires": "2027-01-01T00:00:00Z"}, "User 5 banned."},
		{[]string{"op", "5", "false"}, http.MethodPatch, "/v2/admin/users/5",
			map[string]interface{}{"op": false}, "revoked"},
		{[]string{"op", "5", "true"}, http.MethodPatch, "/v2/admin/users/5",
			map[string]interface{}{"op": true}, "granted"},
		{[]string{"notice", "add", "--expires", "2027-01-01T00:00:00Z", "maintenance", "tonight"}, http.MethodPost, "/v2/admin/notices",
			map[string]interface{}{"body": "maintenance tonight", "expires": "2027-01-01T00:00:00Z"}, "Notice 9 created."},
		{[]string{"distribution", "add", "--items", "10:2, ,11", "--description", "gift", "--deadline", "2027-02-01T00:00:00Z", "--character", "77", "--times", "3"},
			http.MethodPost, "/v2/admin/distributions",
			map[string]interface{}{"description": "gift", "deadline": "2027-02-01T00:00:00Z", "characterId": float64(77), "timesAcceptable": float64(3)},
			"Distribution 9 created with 2 item(s)."},
		{[]string{"event", "start", "mezfes", "--at", "2027-03-01T00:00:00Z"}, http.MethodPut, "/v2/admin/events/mezfes",
			map[string]interface{}{"startTime": "2027-03-01T00:00:00Z"}, "Event mezfes started."},
		{[]string{"event", "stop", "diva"}, http.MethodDelete, "/v2/admin/events/diva", nil, "4 row(s) removed"},
		{[]string{"distribution", "get", "12"}, http.MethodGet, "/v2/admin/distributions/12", nil, `"id": 9`},
		{[]string{"notice", "list", "--all", "--json"}, http.MethodGet, "/v2/admin/notices?all=1", nil, `"removed": 4`},
		{[]string{"audit", "--actor", "3", "--limit", "5"}, http.MethodGet, "/v2/admin/audit?limit=5&actor=3", nil, "No audit entries."},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, "_"), func(t *testing.T) {
			before := len(calls())
			code, out, errOut := runCLI(t, srv, tt.args...)
			if code != 0 {
				t.Fatalf("exit %d: %s", code, errOut)
			}
			all := calls()
			if len(all) != before+1 {
				t.Fatalf("expected one request, got %d", len(all)-before)
			}
			c := all[len(all)-1]
			if c.Method != tt.method || c.Path != tt.path {
				t.Errorf("request = %s %s; want %s %s", c.Method, c.Path, tt.method, tt.path)
			}
			for k, v := range tt.wantBody {
				if c.Body[k] != v {
					t.Errorf("body[%s] = %v; want %v", k, c.Body[k], v)
				}
			}
			if !strings.Contains(out, tt.wantOut) {
				t.Errorf("stdout %q does not contain %q", out, tt.wantOut)
			}
		})
	}
	// distribution add: the items were parsed into two rows (blank entry skipped).
	for _, c := range calls() {
		if c.Path == "/v2/admin/distributions" && c.Method == http.MethodPost {
			items, _ := c.Body["items"].([]interface{})
			if len(items) != 2 {
				t.Errorf("items = %v; want 2 rows", c.Body["items"])
			}
		}
	}
}

func TestCovE_AdminTablesAndJSON(t *testing.T) {
	noticeBody := `{"notices":[{"id":1,"body":"` + strings.Repeat("n", 80) + `","createdAt":"2026-12-01T10:00:00Z","expiresAt":""}]}`
	srv, _ := covEServer(t, http.StatusOK, noticeBody)
	code, out, _ := runCLI(t, srv, "notice", "list")
	if code != 0 || !strings.Contains(out, "…") || !strings.Contains(out, "ID") {
		t.Errorf("notice list = %d %q; want table with truncated body", code, out)
	}

	empty, _ := covEServer(t, http.StatusOK, `{"notices":[]}`)
	if code, out, _ := runCLI(t, empty, "notice", "list"); code != 0 || !strings.Contains(out, "No notices.") {
		t.Errorf("empty notice list = %d %q", code, out)
	}

	auditBody := `{"entries":[{"id":1,"createdAt":"2026-12-01T10:00:00Z","actorId":3,"keyId":8,"action":"ban","target":"user:5","detail":"x"},
		{"id":2,"createdAt":"2026-12-01T11:00:00Z","action":"reload","target":"","detail":"y"}]}`
	asrv, _ := covEServer(t, http.StatusOK, auditBody)
	code, out, _ = runCLI(t, asrv, "audit")
	if code != 0 || !strings.Contains(out, "ban") || !strings.Contains(out, "user:5") || !strings.Contains(out, "8") {
		t.Errorf("audit table = %d %q", code, out)
	}
	if code, out, _ := runCLI(t, asrv, "audit", "--json"); code != 0 || !strings.Contains(out, `"entries"`) {
		t.Errorf("audit --json = %d %q", code, out)
	}

	csrv, _ := covEServer(t, http.StatusOK, `{"dir":"d","files":[]}`)
	if code, out, _ := runCLI(t, csrv, "content", "reload", "--json"); code != 0 || !strings.Contains(out, `"dir":"d"`) {
		t.Errorf("content reload --json = %d %q", code, out)
	}
}

func TestCovE_ParseItemsAndEventType(t *testing.T) {
	if _, err := parseItems("abc:1"); err == nil || !strings.Contains(err.Error(), "not a number") {
		t.Errorf("parseItems non-numeric id err = %v", err)
	}
	if _, err := parseItems(" , ,"); err == nil || !strings.Contains(err.Error(), "no item") {
		t.Errorf("parseItems only separators err = %v", err)
	}
	items, err := parseItems("5")
	if err != nil || len(items) != 1 || items[0]["quantity"] != 1 || items[0]["itemId"] != 5 {
		t.Errorf("parseItems default quantity = %v,%v", items, err)
	}
	if got := truncate("a\nb", 10); got != "a b" {
		t.Errorf("truncate newline = %q", got)
	}
}
