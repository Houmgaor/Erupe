package api

import (
	cfgPkg "erupe-ce/config"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"erupe-ce/server/gamecontrol"
)

func metricsTestServer(t *testing.T) (*APIServer, *fakeGameControl) {
	t.Helper()
	s, _ := adminTestServer(t)
	s.erupeConfig.Prometheus = cfgPkg.PrometheusOptions{Enabled: true}
	fake := &fakeGameControl{
		players: []gamecontrol.Player{
			{CharID: 1, Name: "A", ChannelPort: 54001},
			{CharID: 2, Name: "B", ChannelPort: 54002},
		},
		states: []gamecontrol.RavienteState{
			{ChannelPort: 54001, Players: 3, Started: true, Multiplier: 1.33},
			{ChannelPort: 54002, Players: 0, Multiplier: 1},
		},
	}
	s.SetGameControl(fake)
	return s, fake
}

func TestMetricsDisabledByDefault(t *testing.T) {
	s, _ := adminTestServer(t)
	rr := adminRequest(t, s, http.MethodGet, "/metrics", nil)
	if rr.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 when Prometheus.Enabled is false", rr.Code)
	}
}

func TestMetricsExposition(t *testing.T) {
	s, _ := metricsTestServer(t)
	// Generate one mutation so the counter and histogram have a sample.
	adminRequest(t, s, http.MethodGet, "/v2/admin/players", nil)

	rr := adminRequest(t, s, http.MethodGet, "/metrics", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rr.Code, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Errorf("content type = %q", ct)
	}
	body := rr.Body.String()

	// Every series type the issue asks for.
	for _, want := range []string{
		"erupe_build_info{version=",
		"erupe_uptime_seconds ",
		"erupe_database_up 0", // no database in the test server
		"erupe_players_connected 2",
		"erupe_channels 2",
		`erupe_channel_players{channel="54001",port="54001"} 3`,
		`erupe_raviente_started{channel="54001",port="54001"} 1`,
		`erupe_raviente_started{channel="54002",port="54002"} 0`,
		`erupe_raviente_signed_up{channel="54001",port="54001"} 3`,
		`erupe_raviente_multiplier{channel="54001",port="54001"} 1.33`,
		"erupe_admin_request_duration_seconds_bucket{le=\"0.005\"}",
		"erupe_admin_request_duration_seconds_bucket{le=\"+Inf\"}",
		"erupe_admin_request_duration_seconds_count 1",
		"erupe_admin_requests_total{code=\"200\"} 1",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("exposition missing %q\n%s", want, body)
		}
	}

	// Prometheus text format requires every HELP/TYPE before its samples and
	// no blank metric names; a light structural check catches typos.
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.Count(line, " ") < 1 {
			t.Errorf("malformed sample line: %q", line)
		}
		if strings.Contains(line, "NaN") && !strings.Contains(line, "erupe_raviente_multiplier") {
			t.Errorf("unexpected NaN: %q", line)
		}
	}
}

func TestMetricsWithoutGameControlOmitsLiveSeries(t *testing.T) {
	s, _ := adminTestServer(t)
	s.erupeConfig.Prometheus = cfgPkg.PrometheusOptions{Enabled: true}
	rr := adminRequest(t, s, http.MethodGet, "/metrics", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d", rr.Code)
	}
	body := rr.Body.String()
	// A server without channels must not claim zero players: the series is
	// simply absent, so a multi-instance deployment is not misread.
	if strings.Contains(body, "erupe_players_connected") {
		t.Errorf("players series emitted without game control:\n%s", body)
	}
	if !strings.Contains(body, "erupe_uptime_seconds") {
		t.Error("core series missing")
	}
}

func TestMetricsCountsAuthFailures(t *testing.T) {
	s, _ := metricsTestServer(t)
	// No Authorization header: the auth middleware answers 401, and the
	// metrics middleware, which runs outside auth, still counts it.
	req := httptest.NewRequest(http.MethodGet, "/v2/admin/players", nil)
	rec := httptest.NewRecorder()
	newTestRouter(s).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	body := adminRequest(t, s, http.MethodGet, "/metrics", nil).Body.String()
	if !strings.Contains(body, "erupe_admin_requests_total{code=\"401\"}") {
		t.Errorf("401 not counted:\n%s", body)
	}
}

func TestMetricsHistogramBuckets(t *testing.T) {
	h := newLatencyHistogram(apiLatencyBuckets)
	h.observe(0.003)
	h.observe(0.2)
	h.observe(90)
	// Buckets are cumulative: 0.005 sees one sample, 0.25 sees two, +Inf all.
	if h.counts[0] != 1 {
		t.Errorf("0.005 bucket = %d, want 1", h.counts[0])
	}
	idx := -1
	for i, b := range apiLatencyBuckets {
		if b == 0.25 {
			idx = i
		}
	}
	if h.counts[idx] != 2 {
		t.Errorf("0.25 bucket = %d, want 2", h.counts[idx])
	}
	if h.total != 3 {
		t.Errorf("total = %d, want 3", h.total)
	}
}
