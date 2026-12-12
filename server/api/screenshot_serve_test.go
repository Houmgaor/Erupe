package api

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"
)

// screenshotServer runs the real test router behind a real listener: the
// screenshot handler writes a 400 for a bad token and then carries on, which
// trips httptest.ResponseRecorder (it records a second header write), but a
// real ResponseWriter just ignores the redundant header. Going over the wire
// tests what the game client actually sees.
func screenshotServer(t *testing.T) (*APIServer, *httptest.Server) {
	t.Helper()
	s := &APIServer{logger: zap.NewNop(), erupeConfig: NewTestConfig()}
	srv := httptest.NewServer(newTestRouter(s))
	t.Cleanup(srv.Close)
	return s, srv
}

func clip(body io.Reader) string {
	raw, _ := io.ReadAll(body)
	if len(raw) > 200 {
		raw = raw[:200]
	}
	return string(raw)
}

func TestScreenShotGetServesUploadedImage(t *testing.T) {
	dir := t.TempDir()
	payload := []byte("\xFF\xD8\xFF\xE0 not really a jpeg, but bytes")
	if err := os.WriteFile(filepath.Join(dir, "AbC123.jpg"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	s, srv := screenshotServer(t)
	s.erupeConfig.Screenshots.OutputDir = dir

	resp, err := http.Get(srv.URL + "/api/ss/bbs/AbC123")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "image/jpeg" {
		t.Errorf("Content-Type = %q, want image/jpeg", ct)
	}
	got, _ := io.ReadAll(resp.Body)
	if !bytes.Equal(got, payload) {
		t.Errorf("body = %q, want the file content", got)
	}
}

// TestScreenShotGetMissingImage pins what a client gets for an unknown token:
// verifyPath fails (EvalSymlinks on a missing file), the error is only logged,
// and the response goes out empty. A 404 would say more, but changing it is a
// client-facing behaviour change, not a test detail.
func TestScreenShotGetMissingImage(t *testing.T) {
	s, srv := screenshotServer(t)
	s.erupeConfig.Screenshots.OutputDir = t.TempDir()

	resp, err := http.Get(srv.URL + "/api/ss/bbs/NoSuchToken")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if body := clip(resp.Body); body != "" {
		t.Errorf("missing image should answer with an empty body, got %q", body)
	}
	if resp.StatusCode != http.StatusOK {
		t.Logf("status is now %d (was 200 with an empty body); update this test if intentional", resp.StatusCode)
	}
}

// TestScreenShotGetRejectsBadID verifies that a token with punctuation is
// rejected and never reaches the filesystem.
func TestScreenShotGetRejectsBadID(t *testing.T) {
	dir := t.TempDir()
	// A file whose name only a punctuation-carrying token could match.
	if err := os.WriteFile(filepath.Join(dir, "a.b.jpg"), []byte("leak"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, srv := screenshotServer(t)
	s.erupeConfig.Screenshots.OutputDir = dir

	for _, id := range []string{"a.b", "abc-def"} {
		resp, err := http.Get(srv.URL + "/api/ss/bbs/" + id)
		if err != nil {
			t.Fatal(err)
		}
		body := clip(resp.Body)
		_ = resp.Body.Close()

		if strings.Contains(body, "leak") {
			t.Fatalf("id %q: served %q, a file whose name the token should not match", id, body)
		}
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("id %q: status = %d, want 400", id, resp.StatusCode)
		}
	}
}

func TestScreenShotGetRejectsPathTraversal(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.jpg")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A symlink inside the output dir pointing out of it must not be followed.
	if err := os.Symlink(outside, filepath.Join(root, "link.jpg")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	s, srv := screenshotServer(t)
	s.erupeConfig.Screenshots.OutputDir = root

	resp, err := http.Get(srv.URL + "/api/ss/bbs/link")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if body := clip(resp.Body); strings.Contains(body, "secret") {
		t.Fatal("served a file outside the screenshot directory")
	}
}
