package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// readOnlyAPIServer answers the read-only operator endpoints (users, audit,
// config, version, notices, distributions) that adminAPIServer leaves on its
// empty default. It records calls the same way so assertions stay uniform.
func readOnlyAPIServer(t *testing.T) (*httptest.Server, *[]recordedCall) {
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
		mu.Lock()
		calls = append(calls, recordedCall{Method: r.Method, Path: r.URL.RequestURI()})
		mu.Unlock()

		switch {
		case r.URL.Path == "/v2/admin/users":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"users": []map[string]interface{}{
					{"id": 4, "username": "Moga", "rights": 0xFFFF, "op": true, "banned": false, "lastLogin": "2026-12-12T09:15:00Z"},
					// A banned account with no login yet exercises the "-" fallbacks.
					{"id": 5, "username": "Alt", "rights": 0, "op": false, "banned": true, "lastLogin": ""},
				},
			})
		case r.URL.Path == "/v2/admin/audit":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"entries": []map[string]interface{}{
					{"id": 9, "createdAt": "2026-12-12T10:00:00Z", "actorId": 4, "keyId": 7,
						"action": "ban", "target": "user:5",
						"detail": "spam\nspam spam spam spam spam spam spam spam spam spam"},
					// Key-authenticated entry: no actor, no target.
					{"id": 8, "createdAt": "2026-12-11T10:00:00Z", "actorId": nil, "keyId": 2,
						"action": "content:reload", "target": "", "detail": ""},
				},
			})
		case r.URL.Path == "/v2/admin/config":
			_, _ = w.Write([]byte(`{"sections":["gameplay"]}`))
		case r.URL.Path == "/v2/version":
			_, _ = w.Write([]byte(`{"version":"9.8.0","commit":"abc"}`))
		case r.URL.Path == "/v2/admin/notices":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"notices": []map[string]interface{}{
					{"id": 3, "body": "Server maintenance", "createdAt": "2026-12-12T08:00:00Z", "expiresAt": ""},
				},
			})
		case r.URL.Path == "/v2/admin/distributions":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"distributions": []map[string]interface{}{{"id": 3, "eventName": "Gift"}},
			})
		case r.URL.Path == "/v2/admin/distributions/3":
			_, _ = w.Write([]byte(`{"id":3,"eventName":"Gift"}`))
		case strings.HasPrefix(r.URL.Path, "/v2/admin/notices/") && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case strings.HasPrefix(r.URL.Path, "/v2/admin/distributions/") && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestCLIUsersTableAndJSON(t *testing.T) {
	srv, calls := readOnlyAPIServer(t)

	code, out, errOut := runCLI(t, srv, "users", "--q", "Mo ga", "--limit", "10")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if want := "/v2/admin/users?q=Mo+ga&limit=10"; (*calls)[0].Path != want {
		t.Errorf("path = %q, want %q", (*calls)[0].Path, want)
	}
	for _, want := range []string{"Moga", "2026-12-12", "true", "Alt"} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q missing %q", out, want)
		}
	}

	code, out, errOut = runCLI(t, srv, "users", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !strings.Contains(out, `"username"`) {
		t.Errorf("--json should print the raw body, got %q", out)
	}
}

func TestCLIUsersEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"users": []interface{}{}})
	}))
	defer srv.Close()

	code, out, errOut := runCLI(t, srv, "users")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !strings.Contains(out, "No users matched.") {
		t.Errorf("output = %q", out)
	}
}

func TestCLIUsersReportsServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	if code, _, errOut := runCLI(t, srv, "users"); code != 1 || !strings.Contains(errOut, "users:") {
		t.Errorf("exit %d, stderr %q; want 1 and a users: error", code, errOut)
	}
}

func TestCLIAuditTableAndFilters(t *testing.T) {
	srv, calls := readOnlyAPIServer(t)

	code, out, errOut := runCLI(t, srv, "audit", "--limit", "5", "--actor", "4")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if want := "/v2/admin/audit?limit=5&actor=4"; (*calls)[0].Path != want {
		t.Errorf("path = %q, want %q", (*calls)[0].Path, want)
	}
	// The long detail is truncated and flattened to one line; the actor-less
	// entry shows "-" for both actor and target.
	if !strings.Contains(out, "user:5") || !strings.Contains(out, "content:reload") {
		t.Errorf("output = %q", out)
	}
	if strings.Contains(out, "\nspam ") {
		t.Error("detail newline should be flattened")
	}

	code, _, errOut = runCLI(t, srv, "audit")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if want := "/v2/admin/audit?limit=50"; (*calls)[1].Path != want {
		t.Errorf("default path = %q, want %q", (*calls)[1].Path, want)
	}

	if code, out, _ = runCLI(t, srv, "audit", "--json"); code != 0 || !strings.Contains(out, `"entries"`) {
		t.Errorf("--json exit %d, output %q", code, out)
	}
}

func TestCLIAuditEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"entries": []interface{}{}})
	}))
	defer srv.Close()

	code, out, _ := runCLI(t, srv, "audit")
	if code != 0 || !strings.Contains(out, "No audit entries.") {
		t.Errorf("exit %d, output %q", code, out)
	}
}

func TestCLIConfigAndVersion(t *testing.T) {
	srv, calls := readOnlyAPIServer(t)

	code, out, errOut := runCLI(t, srv, "config", "show")
	if code != 0 {
		t.Fatalf("config show exit %d: %s", code, errOut)
	}
	if !strings.Contains(out, "gameplay") {
		t.Errorf("config output = %q", out)
	}

	code, out, errOut = runCLI(t, srv, "version")
	if code != 0 {
		t.Fatalf("version exit %d: %s", code, errOut)
	}
	if !strings.Contains(out, "9.8.0") {
		t.Errorf("version output = %q", out)
	}

	if (*calls)[0].Path != "/v2/admin/config" || (*calls)[1].Path != "/v2/version" {
		t.Errorf("calls = %v", *calls)
	}
}

func TestCLIConfigRequiresShow(t *testing.T) {
	srv, calls := readOnlyAPIServer(t)

	code, _, errOut := runCLI(t, srv, "config")
	if code != 2 || !strings.Contains(errOut, "expected show") {
		t.Errorf("exit %d, stderr %q; want 2", code, errOut)
	}
	if len(*calls) != 0 {
		t.Errorf("no request expected, got %v", *calls)
	}
}

func TestCLINoticeListAndDelete(t *testing.T) {
	srv, calls := readOnlyAPIServer(t)

	code, out, errOut := runCLI(t, srv, "notice", "list", "--all")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if want := "/v2/admin/notices?all=1"; (*calls)[0].Path != want {
		t.Errorf("path = %q, want %q", (*calls)[0].Path, want)
	}
	if !strings.Contains(out, "Server maintenance") || !strings.Contains(out, "2026-12-12") {
		t.Errorf("output = %q", out)
	}

	code, out, errOut = runCLI(t, srv, "notice", "delete", "3")
	if code != 0 {
		t.Fatalf("delete exit %d: %s", code, errOut)
	}
	if want := "notice 3 deleted."; !strings.Contains(out, want) {
		t.Errorf("output = %q, want %q", out, want)
	}
	if last := (*calls)[len(*calls)-1]; last.Method != http.MethodDelete || last.Path != "/v2/admin/notices/3" {
		t.Errorf("last call = %+v", last)
	}
}

func TestCLINoticeDeleteRejectsBadID(t *testing.T) {
	srv, calls := readOnlyAPIServer(t)

	for _, id := range []string{"zero", "-1"} {
		code, _, errOut := runCLI(t, srv, "notice", "delete", id)
		if code != 2 || !strings.Contains(errOut, "notice delete:") {
			t.Errorf("id %q: exit %d, stderr %q; want 2", id, code, errOut)
		}
	}
	// "expected exactly one id": no id, then two.
	if code, _, _ := runCLI(t, srv, "notice", "delete"); code != 2 {
		t.Errorf("no id: exit %d, want 2", code)
	}
	if code, _, _ := runCLI(t, srv, "notice", "delete", "1", "2"); code != 2 {
		t.Errorf("two ids: exit %d, want 2", code)
	}
	if len(*calls) != 0 {
		t.Errorf("no request expected, got %v", *calls)
	}
}

func TestCLINoticeUnknownSubcommand(t *testing.T) {
	srv, _ := readOnlyAPIServer(t)

	code, _, errOut := runCLI(t, srv, "notice", "bogus")
	if code != 2 || !strings.Contains(errOut, `unknown subcommand "bogus"`) {
		t.Errorf("exit %d, stderr %q; want 2", code, errOut)
	}
}

func TestCLIDistributionListGetDelete(t *testing.T) {
	srv, calls := readOnlyAPIServer(t)

	if code, out, errOut := runCLI(t, srv, "distribution", "list"); code != 0 || !strings.Contains(out, "Gift") {
		t.Fatalf("list exit %d: %s %s", code, out, errOut)
	}
	if code, out, errOut := runCLI(t, srv, "distribution", "get", "3"); code != 0 || !strings.Contains(out, "Gift") {
		t.Fatalf("get exit %d: %s %s", code, out, errOut)
	}
	if want := "/v2/admin/distributions/3"; (*calls)[1].Path != want {
		t.Errorf("get path = %q, want %q", (*calls)[1].Path, want)
	}
	code, out, errOut := runCLI(t, srv, "distribution", "delete", "3")
	if code != 0 || !strings.Contains(out, "distribution 3 deleted.") {
		t.Fatalf("delete exit %d: %s %s", code, out, errOut)
	}
}

func TestCLIDistributionGetRequiresID(t *testing.T) {
	srv, _ := readOnlyAPIServer(t)

	if code, _, errOut := runCLI(t, srv, "distribution", "get"); code != 2 || !strings.Contains(errOut, "distribution get:") {
		t.Errorf("exit %d, stderr %q; want 2", code, errOut)
	}
}

func TestCLIDeletePropagatesServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}))
	defer srv.Close()

	code, _, errOut := runCLI(t, srv, "notice", "delete", "3")
	if code != 1 || !strings.Contains(errOut, "notice delete:") {
		t.Errorf("exit %d, stderr %q; want 1", code, errOut)
	}
}

func TestCLIHelpAndUnknownCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"help"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "Usage:") {
		t.Errorf("help: exit %d, stdout %q", code, out.String())
	}

	out.Reset()
	errOut.Reset()
	if code := run(nil, &out, &errOut); code != 2 || errOut.Len() == 0 {
		t.Errorf("no args: exit %d, stderr %q; want 2 and usage", code, errOut.String())
	}

	out.Reset()
	errOut.Reset()
	code := run([]string{"nope"}, &out, &errOut)
	if code != 2 || !strings.Contains(errOut.String(), `unknown command "nope"`) {
		t.Errorf("unknown: exit %d, stderr %q", code, errOut.String())
	}
}

func TestCLIPrintJSONFallsBackOnMarshalError(t *testing.T) {
	var buf bytes.Buffer
	printJSON(&buf, map[string]interface{}{"bad": func() {}})
	if !strings.Contains(buf.String(), "bad") {
		t.Errorf("fallback output = %q", buf.String())
	}

	buf.Reset()
	printJSON(&buf, map[string]string{"ok": "v"})
	if !strings.Contains(buf.String(), `"ok": "v"`) {
		t.Errorf("indented output = %q", buf.String())
	}
}

func TestCLIConfigPathHonoursEnv(t *testing.T) {
	// Missing from the environment rather than empty: os.Getenv cannot tell
	// "" from unset, so an empty ERUPE_CLI_CONFIG already falls back.
	// t.Setenv registers a cleanup restoring the original value; unset it so
	// the test sees the variable as genuinely absent.
	t.Setenv("ERUPE_CLI_CONFIG", "")
	_ = os.Unsetenv("ERUPE_CLI_CONFIG")

	prevXDG, hadXDG := os.LookupEnv("XDG_CONFIG_HOME")
	t.Cleanup(func() {
		if hadXDG {
			_ = os.Setenv("XDG_CONFIG_HOME", prevXDG)
		} else {
			_ = os.Unsetenv("XDG_CONFIG_HOME")
		}
	})

	xdg := t.TempDir()
	if err := os.Setenv("XDG_CONFIG_HOME", xdg); err != nil {
		t.Fatal(err)
	}
	if got, want := configPath(), filepath.Join(xdg, "erupe", "cli.json"); got != want {
		t.Errorf("configPath() = %q, want %q", got, want)
	}

	path := filepath.Join(t.TempDir(), "custom.json")
	t.Setenv("ERUPE_CLI_CONFIG", path)
	if got := configPath(); got != path {
		t.Errorf("configPath() = %q, want %q", got, path)
	}
}

func TestCLILoadConfigMissingFileIsEmpty(t *testing.T) {
	t.Setenv("ERUPE_CLI_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	if cfg := loadConfig(); cfg.Server != "" || cfg.Token != "" {
		t.Errorf("loadConfig() = %+v, want zero value", cfg)
	}
}

func TestCLISaveConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ERUPE_CLI_CONFIG", filepath.Join(dir, "nested", "cli.json"))

	want := cliConfig{Server: "http://localhost:8080", Token: "erupe_secret"}
	if err := saveConfig(want); err != nil {
		t.Fatalf("saveConfig: %v", err)
	}
	info, err := os.Stat(configPath())
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("config permissions = %o, want 600 (it holds a token)", perm)
	}
	if got := loadConfig(); got != want {
		t.Errorf("loadConfig() = %+v, want %+v", got, want)
	}
}

func TestCLIWriteHelpersIgnoreBrokenWriter(t *testing.T) {
	// writef/writeln are best-effort: a failing terminal must not panic.
	writef(errWriter{}, "%s\n", "x")
	writeln(errWriter{}, "x")
}

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestParseSubFlags(t *testing.T) {
	newSet := func() (*flag.FlagSet, *bool, *string) {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		all := fs.Bool("all", false, "")
		name := fs.String("name", "", "")
		return fs, all, name
	}

	t.Run("flags before positionals", func(t *testing.T) {
		fs, all, name := newSet()
		if err := parseSubFlags(fs, []string{"--all", "--name", "x", "pos"}); err != nil {
			t.Fatal(err)
		}
		if !*all || *name != "x" || fs.NArg() != 1 || fs.Arg(0) != "pos" {
			t.Errorf("all=%v name=%q args=%v", *all, *name, fs.Args())
		}
	})

	t.Run("interspersed positional then flag", func(t *testing.T) {
		fs, all, _ := newSet()
		if err := parseSubFlags(fs, []string{"pos", "--all"}); err != nil {
			t.Fatal(err)
		}
		if !*all || fs.Arg(0) != "pos" {
			t.Errorf("all=%v args=%v", *all, fs.Args())
		}
	})

	t.Run("equals form keeps its value", func(t *testing.T) {
		fs, _, name := newSet()
		if err := parseSubFlags(fs, []string{"--name=x"}); err != nil {
			t.Fatal(err)
		}
		if *name != "x" {
			t.Errorf("name=%q", *name)
		}
	})

	t.Run("positionals after double dash reach the args verbatim", func(t *testing.T) {
		fs, _, _ := newSet()
		if err := parseSubFlags(fs, []string{"--", "a", "--b"}); err != nil {
			t.Fatal(err)
		}
		if fs.NArg() != 2 || fs.Arg(1) != "--b" {
			t.Errorf("args=%v, want [a --b]", fs.Args())
		}
	})

	t.Run("double dash after flags still parses those flags", func(t *testing.T) {
		// Current behaviour: "--all" before "--" ends up in the re-parsed slice
		// too, so flags keep working after a double dash. Pinned so a future fix
		// is a deliberate change rather than a silent one.
		fs, all, _ := newSet()
		if err := parseSubFlags(fs, []string{"--", "--all"}); err != nil {
			t.Fatal(err)
		}
		if !*all || fs.NArg() != 0 {
			t.Errorf("all=%v args=%v; behaviour changed, update this test", *all, fs.Args())
		}
	})

	t.Run("unknown flag is reported", func(t *testing.T) {
		fs, _, _ := newSet()
		if err := parseSubFlags(fs, []string{"--bogus"}); err == nil {
			t.Error("expected an error for an unknown flag")
		}
	})

	t.Run("bare dash is positional", func(t *testing.T) {
		fs, _, _ := newSet()
		if err := parseSubFlags(fs, []string{"-"}); err != nil {
			t.Fatal(err)
		}
		if fs.NArg() != 1 || fs.Arg(0) != "-" {
			t.Errorf("args=%v", fs.Args())
		}
	})
}

func TestTruncate(t *testing.T) {
	if got := truncate("short", 10); got != "short" {
		t.Errorf("truncate = %q", got)
	}
	if got := truncate("two\nlines", 20); got != "two lines" {
		t.Errorf("newline flattening = %q", got)
	}
	if got := truncate("abcdef", 4); got != "abc…" {
		t.Errorf("truncate long = %q", got)
	}
}
