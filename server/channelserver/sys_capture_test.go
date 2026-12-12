package channelserver

import (
	"bytes"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	cfg "erupe-ce/config"
	"erupe-ce/network"
	"erupe-ce/network/pcap"

	"go.uber.org/zap"
)

func TestSanitizeAddr(t *testing.T) {
	tests := []struct {
		name, addr, want string
	}{
		{"ip_port", "127.0.0.1:54001", "127.0.0.1_54001"},
		{"no_colon", "127.0.0.1", "127.0.0.1"},
		{"empty", "", ""},
		{"ipv6", "[::1]:54001", "[__1]_54001"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sanitizeAddr(tt.addr); got != tt.want {
				t.Errorf("sanitizeAddr(%q) = %q, want %q", tt.addr, got, tt.want)
			}
		})
	}
}

// captureConn is a net.Conn good enough for a capture wrapper: it records
// writes and reports a remote address without opening a socket.
type captureConn struct {
	mu       sync.Mutex
	written  bytes.Buffer
	remote   net.Addr
	closed   bool
	closeCnt int
}

func newCaptureConn() *captureConn {
	return &captureConn{remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 40000}}
}

func (c *captureConn) Read([]byte) (int, error) { return 0, io.EOF }

func (c *captureConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.written.Write(b)
}

func (c *captureConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.closeCnt++
	return nil
}

func (c *captureConn) LocalAddr() net.Addr              { return c.remote }
func (c *captureConn) RemoteAddr() net.Addr             { return c.remote }
func (c *captureConn) SetDeadline(time.Time) error      { return nil }
func (c *captureConn) SetReadDeadline(time.Time) error  { return nil }
func (c *captureConn) SetWriteDeadline(time.Time) error { return nil }

func captureServer(c cfg.CaptureOptions) *Server {
	return &Server{
		logger:      zap.NewNop(),
		erupeConfig: &cfg.Config{Host: "127.0.0.1", Capture: c},
		sessions:    map[net.Conn]*Session{},
	}
}

func TestStartCaptureDisabledReturnsOriginalConn(t *testing.T) {
	srv := captureServer(cfg.CaptureOptions{Enabled: false, CaptureChannel: true})
	raw := newCaptureConn()
	orig := network.NewCryptConn(raw, cfg.ZZ, nil)

	got, rec, cleanup := startCapture(srv, orig, raw.RemoteAddr(), pcap.ServerTypeChannel)
	defer cleanup()

	if got != orig || rec != nil {
		t.Errorf("disabled capture should pass the conn through untouched")
	}
	cleanup()
}

func TestStartCapturePerServerTypeGate(t *testing.T) {
	tests := []struct {
		name       string
		capture    cfg.CaptureOptions
		serverType pcap.ServerType
		wantRecord bool
	}{
		{"channel disabled", cfg.CaptureOptions{Enabled: true, CaptureChannel: false}, pcap.ServerTypeChannel, false},
		{"sign disabled", cfg.CaptureOptions{Enabled: true, CaptureSign: false}, pcap.ServerTypeSign, false},
		{"entrance disabled", cfg.CaptureOptions{Enabled: true, CaptureEntrance: false}, pcap.ServerTypeEntrance, false},
		{"sign enabled", cfg.CaptureOptions{Enabled: true, CaptureSign: true}, pcap.ServerTypeSign, true},
		{"entrance enabled", cfg.CaptureOptions{Enabled: true, CaptureEntrance: true}, pcap.ServerTypeEntrance, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.capture.OutputDir = t.TempDir()
			srv := captureServer(tt.capture)
			raw := newCaptureConn()
			orig := network.NewCryptConn(raw, cfg.ZZ, nil)

			got, rec, cleanup := startCapture(srv, orig, raw.RemoteAddr(), tt.serverType)
			defer cleanup()

			if tt.wantRecord && (got == orig || rec == nil) {
				t.Error("capture enabled: expected a recording conn")
			}
			if !tt.wantRecord && got != orig {
				t.Error("capture disabled for this server type: conn should pass through")
			}
		})
	}
}

func TestStartCaptureWritesFileOnCleanup(t *testing.T) {
	dir := t.TempDir()
	srv := captureServer(cfg.CaptureOptions{Enabled: true, CaptureChannel: true, OutputDir: dir})
	raw := newCaptureConn()
	orig := network.NewCryptConn(raw, cfg.ZZ, nil)
	remote := &net.TCPAddr{IP: net.ParseIP("192.0.2.7"), Port: 51234}

	got, rec, cleanup := startCapture(srv, orig, remote, pcap.ServerTypeChannel)
	if got == orig || rec == nil {
		t.Fatal("expected a recording conn")
	}

	// Writes must keep flowing: the recording wrapper sits between session
	// and socket and must not break the send path.
	payload := make([]byte, 16)
	if err := got.SendPacket(payload); err != nil {
		t.Fatalf("send through recording conn: %v", err)
	}

	cleanup()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected exactly one capture file, got %d", len(entries))
	}
	name := entries[0].Name()
	if !strings.HasSuffix(name, ".mhfr") {
		t.Errorf("capture file %q should end in .mhfr", name)
	}
	if !strings.Contains(name, "192.0.2.7_51234") {
		t.Errorf("capture file name %q should carry the sanitized remote addr", name)
	}
	info, err := entries[0].Info()
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() == 0 {
		t.Error("capture file is empty after cleanup")
	}
}

func TestStartCaptureDefaultOutputDir(t *testing.T) {
	// Chdir is process-wide, so this test must not run in parallel with any
	// test that reads relative paths.
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })

	srv := captureServer(cfg.CaptureOptions{Enabled: true, CaptureChannel: true})
	raw := newCaptureConn()
	orig := network.NewCryptConn(raw, cfg.ZZ, nil)

	_, rec, cleanup := startCapture(srv, orig, raw.RemoteAddr(), pcap.ServerTypeChannel)
	if rec == nil {
		t.Fatal("expected a recording conn")
	}
	cleanup()

	if _, err := os.Stat(filepath.Join(work, "captures")); err != nil {
		t.Errorf("captures/ should be created in the working directory: %v", err)
	}
}

func TestStartCaptureUnusableOutputDirDegradesGracefully(t *testing.T) {
	// A regular file where the directory should be: MkdirAll fails, capture
	// must be skipped without failing the session.
	blocked := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocked, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := captureServer(cfg.CaptureOptions{Enabled: true, CaptureChannel: true, OutputDir: filepath.Join(blocked, "captures")})
	raw := newCaptureConn()
	orig := network.NewCryptConn(raw, cfg.ZZ, nil)

	got, rec, cleanup := startCapture(srv, orig, raw.RemoteAddr(), pcap.ServerTypeChannel)
	defer cleanup()

	if got != orig || rec != nil {
		t.Error("unusable output dir: expected the conn to pass through uncaptured")
	}
	if raw.written.Len() != 0 {
		t.Error("no capture file should have been opened")
	}
}

func TestNewSessionStartsAndCleansUpCapture(t *testing.T) {
	dir := t.TempDir()
	srv := createMockServer()
	srv.erupeConfig = &cfg.Config{
		Host:    "127.0.0.1",
		Capture: cfg.CaptureOptions{Enabled: true, CaptureChannel: true, OutputDir: dir},
	}
	raw := newCaptureConn()

	s := NewSession(srv, raw)
	if s.captureConn == nil || s.captureCleanup == nil {
		t.Fatal("NewSession should keep the recording conn when capture is on")
	}
	if s.cryptConn == nil {
		t.Fatal("session should still have a working crypt conn")
	}

	s.captureCleanup()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected one capture file, got %d", len(entries))
	}
}

func TestNewSessionWithoutCaptureHasNoCleanupWork(t *testing.T) {
	srv := createMockServer()
	raw := newCaptureConn()

	s := NewSession(srv, raw)
	if s.captureConn != nil {
		t.Error("capture disabled: captureConn should be nil")
	}
	if s.captureCleanup == nil {
		t.Fatal("captureCleanup should always be non-nil so logout can call it blindly")
	}
	s.captureCleanup() // must be a no-op
}
