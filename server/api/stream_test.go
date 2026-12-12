package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"erupe-ce/server/gamecontrol"
)

// sseTestServer runs the real router behind a real TCP listener: SSE needs a
// flushing ResponseWriter, which httptest.ResponseRecorder provides, but a
// stream that must be cancelled mid-flight is easier to drive over the wire.
func sseTestServer(t *testing.T) (*APIServer, *fakeGameControl, *httptest.Server) {
	t.Helper()
	s, _, _ := apiKeyTestServer(t)
	fake := &fakeGameControl{
		players: []gamecontrol.Player{{CharID: 7, Name: "Hunter", StageID: "hs_l0u1", ChannelPort: 54001, Playtime: 60}},
		states:  []gamecontrol.RavienteState{{ChannelPort: 54001, Players: 4, Started: true, Multiplier: 1.5}},
	}
	s.SetGameControl(fake)
	srv := httptest.NewServer(newTestRouter(s))
	t.Cleanup(srv.Close)
	return s, fake, srv
}

// readEvents reads SSE frames until it has seen n events of the given names.
func readEvents(t *testing.T, resp *http.Response, want int) map[string][]string {
	t.Helper()
	events := map[string][]string{}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	var current string
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			current = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			events[current] = append(events[current], strings.TrimPrefix(line, "data: "))
			// A data line ends a frame; the blank separator follows.
			if current == "snapshot" && len(events["snapshot"]) >= want {
				return events
			}
			current = ""
		}
	}
	return events
}

func TestStreamFirstFrame(t *testing.T) {
	s, _, srv := sseTestServer(t)
	tok, _ := createTestKey(t, s, "monitor", ScopeReadPlayers)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/v2/admin/stream", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type = %q", ct)
	}
	if resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Error("proxy buffering was not disabled")
	}

	events := readEvents(t, resp, 1)
	if len(events["ready"]) != 1 {
		t.Fatalf("expected one ready event, got %v", events["ready"])
	}
	var ready struct {
		IntervalSeconds int `json:"intervalSeconds"`
	}
	if err := json.Unmarshal([]byte(events["ready"][0]), &ready); err != nil || ready.IntervalSeconds != 5 {
		t.Errorf("ready = %s (%v)", events["ready"][0], err)
	}

	var snap streamSnapshot
	if err := json.Unmarshal([]byte(events["snapshot"][0]), &snap); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap.Players) != 1 || snap.Players[0].Name != "Hunter" || snap.Players[0].StageID != "hs_l0u1" {
		t.Errorf("players = %+v", snap.Players)
	}
	if len(snap.Raviente) != 1 || !snap.Raviente[0].Started || snap.Raviente[0].Multiplier != 1.5 {
		t.Errorf("raviente = %+v", snap.Raviente)
	}
	if snap.Channels != 1 || snap.At.IsZero() {
		t.Errorf("snapshot header = %+v", snap)
	}
}

// TestStreamLoopKeepsSending drives the streaming loop directly with a
// recording writer. Over httptest the body buffer only grows on Flush, which
// the recorder does not emulate, so the repeat behaviour is tested here and
// the wire format above.
func TestStreamLoopKeepsSending(t *testing.T) {
	s, _, _ := sseTestServer(t)
	rec := &flushRecorder{header: http.Header{}}
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/v2/admin/stream?interval=1", nil).WithContext(ctx)

	done := make(chan struct{})
	go func() {
		s.AdminStream(rec, req)
		close(done)
	}()

	deadline := time.After(5 * time.Second)
	for strings.Count(rec.String(), "event: snapshot") < 2 {
		select {
		case <-deadline:
			t.Fatalf("only %d snapshots after 5 s:\n%s", strings.Count(rec.String(), "event: snapshot"), rec.String())
		case <-time.After(20 * time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stream did not stop when the request context was cancelled")
	}
}

// flushRecorder is a minimal streaming ResponseWriter: writes append to a
// buffer, Flush marks the buffer as flushed so the test can wait on it.
type flushRecorder struct {
	mu      sync.Mutex
	buf     strings.Builder
	header  http.Header
	status  int
	flushes int
}

func (r *flushRecorder) Header() http.Header { return r.header }
func (r *flushRecorder) WriteHeader(code int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status = code
}
func (r *flushRecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.Write(p)
}
func (r *flushRecorder) Flush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flushes++
}
func (r *flushRecorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.String()
}

func TestStreamRequiresReadPlayersScope(t *testing.T) {
	s, _, srv := sseTestServer(t)
	tok, _ := createTestKey(t, s, "events-only", ScopeAdminEvents)

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/v2/admin/stream", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", resp.StatusCode)
	}
}

func TestStreamRejectsEventSourceStyleToken(t *testing.T) {
	_, _, srv := sseTestServer(t)
	// The design decision: no ?token= in the URL. An EventSource client that
	// cannot set headers gets a 401, not a stream.
	resp, err := http.Get(srv.URL + "/v2/admin/stream?token=op-token")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 (query tokens are not accepted)", resp.StatusCode)
	}
}

func TestStreamIntervalClamped(t *testing.T) {
	cases := map[string]int{"": 5, "0": 5, "-3": 5, "abc": 5, "1": 1, "30": 30, "9999": sseMaxInterval}
	for raw, want := range cases {
		req := httptest.NewRequest(http.MethodGet, "/v2/admin/stream?interval="+raw, nil)
		if got := sseInterval(req); got != want {
			t.Errorf("interval=%q -> %d, want %d", raw, got, want)
		}
	}
}

func TestStreamWithoutGameControl(t *testing.T) {
	s, _, _ := apiKeyTestServer(t)
	rr := adminRequest(t, s, http.MethodGet, "/v2/admin/stream", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	body := rr.Body.String()
	if !strings.Contains(body, `"players":[]`) || !strings.Contains(body, `"channels":0`) {
		t.Errorf("empty snapshot should still be a valid frame: %s", body)
	}
}
