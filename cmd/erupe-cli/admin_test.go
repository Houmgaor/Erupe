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

// recordedCall is one request the CLI made.
type recordedCall struct {
	Method string
	Path   string
	Body   map[string]interface{}
}

// adminAPIServer stands in for the Erupe admin API, recording calls. It
// answers with canned bodies; every request must carry the test token.
func adminAPIServer(t *testing.T) (*httptest.Server, *[]recordedCall) {
	t.Helper()
	var mu sync.Mutex
	var calls []recordedCall
	const token = "op-token"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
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

		switch {
		case r.URL.Path == "/v2/admin/api-keys" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"id": 7, "name": "ci", "prefix": "erupe_abc…", "scopes": "read:players",
				"token": "erupe_secrettokenvalue",
			})
		case r.URL.Path == "/v2/admin/api-keys" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"apiKeys": []map[string]interface{}{
					{"id": 7, "name": "ci", "prefix": "erupe_abc…", "scopes": "read:players", "createdAt": "2026-12-12T10:00:00Z"},
				},
			})
		case strings.HasPrefix(r.URL.Path, "/v2/admin/api-keys/") && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/v2/admin/distributions" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": 3})
		case r.URL.Path == "/v2/admin/distributions" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"distributions": []interface{}{}})
		case r.URL.Path == "/v2/admin/mail":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"sent": 3, "languages": map[string]int{"en": 2, "jp": 1},
			})
		case r.URL.Path == "/v2/admin/characters/10/snapshots" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"charId": 10,
				"snapshots": []map[string]interface{}{
					{"id": 7, "charId": 10, "takenAt": "2026-12-01T12:00:00Z", "size": 4096, "hr": 300, "gr": 120, "hasHash": true, "hasHouse": true},
					{"id": 6, "charId": 10, "takenAt": "2026-11-30T12:00:00Z", "size": 2048, "hr": 290, "gr": 118, "hasHash": true, "hasHouse": false},
				},
			})
		case r.URL.Path == "/v2/admin/characters/10/snapshots/7" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte("COMPRESSED-SAVE-BYTES"))
		case r.URL.Path == "/v2/admin/characters/10/snapshots/7/restore" && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"charId": 10, "restoredFrom": 7, "takenAt": "2026-12-01T12:00:00Z",
				"undo": "the replaced state was captured as a new snapshot",
			})
		case strings.HasPrefix(r.URL.Path, "/v2/admin/users/") && r.Method == http.MethodPatch:
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": 2, "language": "fr"})
		case r.URL.Path == "/v2/admin/shops/8/1" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"shopType": 8, "shopID": 1, "maxItemRows": 256, "truncated": false,
				"items": []map[string]interface{}{
					{"id": 100, "itemId": 5, "cost": 10, "quantity": 1, "minHr": 3, "storeLevel": nil},
				},
			})
		case strings.HasPrefix(r.URL.Path, "/v2/admin/shops/") && (r.Method == http.MethodPost || r.Method == http.MethodPatch):
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": 200, "itemId": 42, "cost": 300, "quantity": 2})
		case strings.HasPrefix(r.URL.Path, "/v2/admin/shops/") && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/v2/admin/event-quests" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode([]map[string]interface{}{
				{"id": 1, "questType": 1, "questId": 500, "startTime": "2026-01-05T00:00:00Z", "activeDays": 7, "inactiveDays": 0},
			})
		case r.URL.Path == "/v2/admin/event-quests/reset":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"startTime": "2026-03-02T10:00:00Z", "rows": 3})
		case strings.HasPrefix(r.URL.Path, "/v2/admin/event-quests/"):
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": 1})
		case r.URL.Path == "/v2/admin/events/festa" && r.Method == http.MethodDelete:
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"removed": 2})
		case r.URL.Path == "/v2/admin/content/reload":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"dir": "game-data/content",
				"files": []map[string]interface{}{
					{"path": "shops/a.json", "table": "shop_items", "inserted": 1, "updated": 2, "deleted": 0},
				},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]interface{}{})
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// runCLI runs the CLI against srv with the operator token, isolating the
// config file from the developer's real one.
func runCLI(t *testing.T, srv *httptest.Server, args ...string) (int, string, string) {
	t.Helper()
	t.Setenv("ERUPE_CLI_CONFIG", t.TempDir()+"/cli.json")
	t.Setenv("ERUPE_API_TOKEN", "op-token")
	// Global flags are per-subcommand, so --server is appended to the deepest
	// flag set: the whole args slice already ends inside that subcommand.
	var out, errOut strings.Builder
	code := run(append(append([]string{}, args...), "--server", srv.URL), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestCLIKeyCreateShowsTokenOnce(t *testing.T) {
	srv, calls := adminAPIServer(t)
	code, out, errOut := runCLI(t, srv, "key", "create", "--name", "ci", "--scope", "read:players", "--scope", "admin:events")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if !strings.Contains(out, "erupe_secrettokenvalue") {
		t.Errorf("token not printed: %q", out)
	}
	if len(*calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(*calls))
	}
	body := (*calls)[0].Body
	if body["name"] != "ci" {
		t.Errorf("name = %v", body["name"])
	}
	scopes, _ := body["scopes"].([]interface{})
	if len(scopes) != 2 || scopes[0] != "read:players" || scopes[1] != "admin:events" {
		t.Errorf("scopes = %v", body["scopes"])
	}
}

func TestCLIKeyCreateRequiresNameAndScope(t *testing.T) {
	srv, calls := adminAPIServer(t)
	code, _, _ := runCLI(t, srv, "key", "create", "--name", "ci")
	if code != 2 {
		t.Errorf("exit = %d, want 2 (usage error before any request)", code)
	}
	if len(*calls) != 0 {
		t.Errorf("a request was made for invalid input: %+v", *calls)
	}
}

func TestCLIKeyListHidesToken(t *testing.T) {
	srv, _ := adminAPIServer(t)
	code, out, errOut := runCLI(t, srv, "key", "list")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if strings.Contains(out, "secrettokenvalue") {
		t.Error("list printed a token")
	}
	if !strings.Contains(out, "erupe_abc…") || !strings.Contains(out, "ci") {
		t.Errorf("list missing key metadata: %q", out)
	}
}

func TestCLIKeyRevoke(t *testing.T) {
	srv, calls := adminAPIServer(t)
	code, _, errOut := runCLI(t, srv, "key", "revoke", "7")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if len(*calls) != 1 || (*calls)[0].Method != http.MethodDelete || (*calls)[0].Path != "/v2/admin/api-keys/7" {
		t.Errorf("unexpected calls: %+v", *calls)
	}
	// A non-numeric id is refused locally.
	if code, _, _ := runCLI(t, srv, "key", "revoke", "abc"); code != 2 {
		t.Errorf("bad id exit = %d, want 2", code)
	}
}

func TestCLIOpAndRights(t *testing.T) {
	srv, calls := adminAPIServer(t)
	if code, _, e := runCLI(t, srv, "op", "4", "on"); code != 0 {
		t.Fatalf("op: %d %s", code, e)
	}
	if code, _, e := runCLI(t, srv, "rights", "4", "254"); code != 0 {
		t.Fatalf("rights: %d %s", code, e)
	}
	if len(*calls) != 2 {
		t.Fatalf("calls = %+v", *calls)
	}
	if (*calls)[0].Method != http.MethodPatch || (*calls)[0].Body["op"] != true {
		t.Errorf("op patch = %+v", (*calls)[0])
	}
	if (*calls)[1].Body["rights"] != float64(254) {
		t.Errorf("rights patch = %+v", (*calls)[1])
	}
	if code, _, _ := runCLI(t, srv, "op", "4", "maybe"); code != 2 {
		t.Errorf("bad op value exit = %d", code)
	}
}

func TestCLIBanUnban(t *testing.T) {
	srv, calls := adminAPIServer(t)
	if code, _, e := runCLI(t, srv, "ban", "9", "--expires", "2027-01-01T00:00:00Z"); code != 0 {
		t.Fatalf("ban: %d %s", code, e)
	}
	if code, _, e := runCLI(t, srv, "unban", "9"); code != 0 {
		t.Fatalf("unban: %d %s", code, e)
	}
	if (*calls)[0].Path != "/v2/admin/users/9/ban" || (*calls)[0].Body["expires"] != "2027-01-01T00:00:00Z" {
		t.Errorf("ban call = %+v", (*calls)[0])
	}
	if (*calls)[1].Method != http.MethodDelete || (*calls)[1].Path != "/v2/admin/users/9/ban" {
		t.Errorf("unban call = %+v", (*calls)[1])
	}
}

func TestCLINoticeAddFromWords(t *testing.T) {
	srv, calls := adminAPIServer(t)
	code, _, e := runCLI(t, srv, "notice", "add", "Maintenance", "at", "18:00")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, e)
	}
	if (*calls)[0].Body["body"] != "Maintenance at 18:00" {
		t.Errorf("body = %v", (*calls)[0].Body["body"])
	}
}

func TestCLIDistributionAdd(t *testing.T) {
	srv, calls := adminAPIServer(t)
	code, out, e := runCLI(t, srv, "distribution", "add", "--items", "123:2,456")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, e)
	}
	items, _ := (*calls)[0].Body["items"].([]interface{})
	if len(items) != 2 {
		t.Fatalf("items = %v", (*calls)[0].Body["items"])
	}
	first := items[0].(map[string]interface{})
	if first["itemId"] != float64(123) || first["quantity"] != float64(2) {
		t.Errorf("first item = %v", first)
	}
	second := items[1].(map[string]interface{})
	if second["quantity"] != float64(1) {
		t.Errorf("quantity should default to 1: %v", second)
	}
}

func TestCLIDistributionAddRejectsBadItems(t *testing.T) {
	srv, calls := adminAPIServer(t)
	for _, items := range []string{"", "abc", "12:0", "12:x"} {
		if code, _, _ := runCLI(t, srv, "distribution", "add", "--items", items); code != 2 {
			t.Errorf("items %q: exit = %d, want 2", items, code)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("requests made for invalid items: %+v", *calls)
	}
}

func TestCLIEventStartStop(t *testing.T) {
	srv, calls := adminAPIServer(t)
	if code, _, e := runCLI(t, srv, "event", "start", "festa"); code != 0 {
		t.Fatalf("start: %d %s", code, e)
	}
	code, out, e := runCLI(t, srv, "event", "stop", "festa")
	if code != 0 {
		t.Fatalf("stop: %d %s", code, e)
	}
	if !strings.Contains(out, "2 row(s) removed") {
		t.Errorf("out = %q", out)
	}
	if code, _, _ := runCLI(t, srv, "event", "start", "halloween"); code != 2 {
		t.Errorf("unknown event exit = %d, want 2", code)
	}
	if (*calls)[0].Method != http.MethodPut || (*calls)[0].Path != "/v2/admin/events/festa" {
		t.Errorf("start call = %+v", (*calls)[0])
	}
}

func TestCLIContentReload(t *testing.T) {
	srv, _ := adminAPIServer(t)
	code, out, e := runCLI(t, srv, "content", "reload")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, e)
	}
	if !strings.Contains(out, "shop_items") || !strings.Contains(out, "Reloaded 1 file") {
		t.Errorf("out = %q", out)
	}
}

func TestCLIAdminCommandsPropagateAuthErrors(t *testing.T) {
	srv, _ := adminAPIServer(t)
	t.Setenv("ERUPE_CLI_CONFIG", t.TempDir()+"/cli.json")
	t.Setenv("ERUPE_API_TOKEN", "wrong")
	var out, errOut strings.Builder
	code := run([]string{"key", "list", "--server", srv.URL}, &out, &errOut)
	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "unauthorized") {
		t.Errorf("stderr = %q", errOut.String())
	}
}

func TestCLIKeyCreateJSON(t *testing.T) {
	srv, _ := adminAPIServer(t)
	t.Setenv("ERUPE_CLI_CONFIG", t.TempDir()+"/cli.json")
	t.Setenv("ERUPE_API_TOKEN", "op-token")
	var out, errOut strings.Builder
	if code := run([]string{"key", "create", "--name", "ci", "--scope", "read:players", "--json", "--server", srv.URL}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(out.String()), &parsed); err != nil {
		t.Fatalf("output is not JSON: %v (%q)", err, out.String())
	}
	if parsed["token"] != "erupe_secrettokenvalue" {
		t.Errorf("json token = %v", parsed["token"])
	}
}

func TestCLIShopListAndWarn(t *testing.T) {
	srv, calls := adminAPIServer(t)
	code, out, e := runCLI(t, srv, "shop", "list", "8/1")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, e)
	}
	if !strings.Contains(out, "100") || !strings.Contains(out, "5") {
		t.Errorf("out = %q", out)
	}
	if len(*calls) != 1 || (*calls)[0].Path != "/v2/admin/shops/8/1" {
		t.Fatalf("calls = %+v", *calls)
	}
}

func TestCLIShopAddSetDelete(t *testing.T) {
	srv, calls := adminAPIServer(t)
	if code, _, e := runCLI(t, srv, "shop", "add", "8/1", "--id", "200", "--item", "42", "--cost", "300"); code != 0 {
		t.Fatalf("add: %d %s", code, e)
	}
	if code, _, e := runCLI(t, srv, "shop", "set", "8/1", "--id", "200", "--cost", "250"); code != 0 {
		t.Fatalf("set: %d %s", code, e)
	}
	if code, _, e := runCLI(t, srv, "shop", "delete", "8/1", "--id", "200"); code != 0 {
		t.Fatalf("delete: %d %s", code, e)
	}

	want := []struct{ method, path string }{
		{http.MethodPost, "/v2/admin/shops/8/1"},
		{http.MethodPatch, "/v2/admin/shops/8/1/200"},
		{http.MethodDelete, "/v2/admin/shops/8/1/200"},
	}
	for i, w := range want {
		got := (*calls)[i]
		if got.Method != w.method || got.Path != w.path {
			t.Errorf("call %d = %s %s, want %s %s", i, got.Method, got.Path, w.method, w.path)
		}
	}
	// A PATCH must only carry what was asked for, not zeroed fields.
	patch := (*calls)[1].Body
	if patch["cost"] != float64(250) {
		t.Errorf("patch body = %v", patch)
	}
	if _, sent := patch["itemId"]; sent {
		t.Errorf("patch sent an unchanged field: %v", patch)
	}
}

func TestCLIShopRequiresIDs(t *testing.T) {
	srv, _ := adminAPIServer(t)
	if code, _, _ := runCLI(t, srv, "shop", "add", "8/1", "--item", "42"); code != 2 {
		t.Errorf("add without --id: %d, want 2", code)
	}
	if code, _, _ := runCLI(t, srv, "shop", "list", "abc"); code != 2 {
		t.Errorf("bad tab: %d, want 2", code)
	}
	if code, _, _ := runCLI(t, srv, "shop", "set", "8/1", "--cost", "1"); code != 2 {
		t.Errorf("set without --id: %d, want 2", code)
	}
}

func TestCLIEventQuestListSetReset(t *testing.T) {
	srv, calls := adminAPIServer(t)
	if code, out, e := runCLI(t, srv, "eventquest", "list"); code != 0 || !strings.Contains(out, "500") {
		t.Fatalf("list: %d %s / %s", code, out, e)
	}
	if code, _, e := runCLI(t, srv, "eventquest", "set", "--id", "1", "--active", "3"); code != 0 {
		t.Fatalf("set: %d %s", code, e)
	}
	code, out, e := runCLI(t, srv, "eventquest", "reset")
	if code != 0 || !strings.Contains(out, "3 row(s)") {
		t.Fatalf("reset: %d %s / %s", code, out, e)
	}

	if got := (*calls)[1]; got.Method != http.MethodPatch || got.Path != "/v2/admin/event-quests/1" {
		t.Errorf("set call = %+v", got)
	}
	if got := (*calls)[1].Body["activeDays"]; got != float64(3) {
		t.Errorf("activeDays = %v", got)
	}
	if got := (*calls)[2]; got.Method != http.MethodPost || got.Path != "/v2/admin/event-quests/reset" {
		t.Errorf("reset call = %+v", got)
	}
}

func TestCLIEventQuestSetNeedsChange(t *testing.T) {
	srv, _ := adminAPIServer(t)
	if code, _, _ := runCLI(t, srv, "eventquest", "set", "--id", "1"); code != 2 {
		t.Errorf("no change: %d, want 2", code)
	}
	if code, _, _ := runCLI(t, srv, "eventquest", "set", "--active", "3"); code != 2 {
		t.Errorf("no --id: %d, want 2", code)
	}
}

func TestCLIMail(t *testing.T) {
	srv, calls := adminAPIServer(t)
	code, out, e := runCLI(t, srv, "mail", "--to", "10,11",
		"--subject", `{"en":"Maintenance","jp":"メンテ"}`, "--body", "Back soon")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, e)
	}
	if !strings.Contains(out, "3 character(s)") || !strings.Contains(out, "jp=1") {
		t.Errorf("out = %q", out)
	}
	call := (*calls)[0]
	if call.Method != http.MethodPost || call.Path != "/v2/admin/mail" {
		t.Fatalf("call = %+v", call)
	}
	ids, ok := call.Body["recipients"].([]interface{})
	if !ok || len(ids) != 2 {
		t.Errorf("recipients = %v", call.Body["recipients"])
	}
	if subj, ok := call.Body["subject"].(map[string]interface{}); !ok || subj["jp"] != "メンテ" {
		t.Errorf("subject not sent as a map: %v", call.Body["subject"])
	}
	if call.Body["body"] != "Back soon" {
		t.Errorf("plain body = %v", call.Body["body"])
	}
}

func TestCLIMailShapes(t *testing.T) {
	srv, calls := adminAPIServer(t)
	if code, _, e := runCLI(t, srv, "mail", "--all", "--subject", "Hi"); code != 0 {
		t.Fatalf("all: %d %s", code, e)
	}
	if (*calls)[0].Body["all"] != true {
		t.Errorf("all body = %v", (*calls)[0].Body)
	}
	if code, _, e := runCLI(t, srv, "mail", "--user", "7", "--subject", "Hi"); code != 0 {
		t.Fatalf("user: %d %s", code, e)
	}
	if (*calls)[1].Body["userId"] != float64(7) {
		t.Errorf("user body = %v", (*calls)[1].Body)
	}

	// Refusals happen before any call.
	for _, args := range [][]string{
		{"mail", "--subject", "Hi"},                 // no recipient
		{"mail", "--to", "1", "--subject", ""},      // no subject
		{"mail", "--to", "x", "--subject", "Hi"},    // bad ids
		{"mail", "--to", "1", "--subject", "{bad}"}, // bad map
	} {
		if code, _, _ := runCLI(t, srv, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}

func TestCLILang(t *testing.T) {
	srv, calls := adminAPIServer(t)
	code, out, e := runCLI(t, srv, "lang", "2", "fr")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, e)
	}
	if !strings.Contains(out, "fr") {
		t.Errorf("out = %q", out)
	}
	call := (*calls)[0]
	if call.Method != http.MethodPatch || call.Path != "/v2/admin/users/2" || call.Body["language"] != "fr" {
		t.Errorf("call = %+v", call)
	}

	if code, _, e := runCLI(t, srv, "lang", "2", "--clear"); code != 0 {
		t.Fatalf("clear: %d %s", code, e)
	}
	if (*calls)[1].Body["language"] != "" {
		t.Errorf("clear body = %v", (*calls)[1].Body)
	}

	if code, _, _ := runCLI(t, srv, "lang", "abc", "fr"); code != 2 {
		t.Errorf("bad id: exit %d", code)
	}
	if code, _, _ := runCLI(t, srv, "lang", "2"); code != 2 {
		t.Errorf("missing language: exit %d", code)
	}
}
