package api

import (
	"erupe-ce/common/buildinfo"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Prometheus metrics (#53 phase 4).
//
// The exposition format is written by hand rather than pulling in
// client_golang: Erupe exposes five gauges and one histogram, and the text
// format is a stable, documented contract (Prometheus text format 0.0.4). That
// keeps the module dependency list at two vendored packages and avoids the
// collector registry every client_golang user has to think about.
//
// Metrics are always mounted, but the route answers 404 unless
// `Prometheus.Enabled` is set. They are scraped without a token by design —
// Prometheus cannot follow a refresh flow — so an operator who exposes the API
// port to the internet should either leave it off or use a reverse-proxy
// allow-list for /metrics.

// apiLatencyBuckets are the histogram boundaries, in seconds. They cover a
// control-plane request (tens of ms) up to a content reload (tens of seconds).
var apiLatencyBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

// latencyHistogram is a fixed-bucket histogram. Only one route set is timed
// (the admin API), so there is no label dimension and no need for a sync.Map.
type latencyHistogram struct {
	mu     sync.Mutex
	counts []uint64
	sum    float64
	total  uint64
}

func newLatencyHistogram(buckets []float64) *latencyHistogram {
	return &latencyHistogram{counts: make([]uint64, len(buckets))}
}

func (h *latencyHistogram) observe(seconds float64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sum += seconds
	h.total++
	for i, b := range apiLatencyBuckets {
		if seconds <= b {
			h.counts[i]++
		}
	}
}

// statusRecorder captures the status code so the metrics middleware can
// label by it, and the byte count for the access log.
//
// It deliberately does not implement http.Flusher, even when the connection
// does. The handler chain only asks the question by type assertion, and
// httptest.ResponseRecorder answers yes to that question; the SSE stream must
// therefore only see a wrapper that mirrors Flush when there is something real
// to flush to. A live *http.response does accept Flush, so streaming is not
// affected.
type statusRecorder struct {
	http.ResponseWriter
	status int
	size   int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.size += n
	return n, err
}

// flushReader implements http.Flusher over a connection that can flush, and is
// only handed to the handler chain in that case (see unwrapResponseWriter).
type flushReader struct{ http.ResponseWriter }

func (f flushReader) Flush() {
	if fl, ok := f.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

// unwrapResponseWriter peels decorators that implement Unwrap, so the recorder
// always measures the real connection, and lets a fluent writer through when
// the connection can really flush. gorilla/handlers used httpsnoop, which
// mirrored every interface of the connection.
func unwrapResponseWriter(w http.ResponseWriter) http.ResponseWriter {
	for {
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return w
		}
		w = u.Unwrap()
	}
}

// metricsMiddleware times every /v2/admin request and counts it by status.
func (s *APIServer) metricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		target := w
		rec, ok := w.(*statusRecorder)
		if !ok {
			base := unwrapResponseWriter(w)
			rec = &statusRecorder{ResponseWriter: base}
			if _, flushes := base.(http.Flusher); flushes {
				if _, isRecorder := w.(interface{ Code() int }); !isRecorder {
					target = flushReader{rec}
				}
			}
		}
		next.ServeHTTP(target, r)
		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		s.ensureMetrics()
		s.metrics.latency.observe(time.Since(start).Seconds())
		s.metrics.mu.Lock()
		s.metrics.requests[rec.status]++
		s.metrics.mu.Unlock()
	})
}

// ensureMetrics lazily builds the metrics sink, so a test that constructs an
// APIServer literal still works.
func (s *APIServer) ensureMetrics() {
	s.metricsOnce.Do(func() {
		s.metrics = &apiMetrics{
			latency:  newLatencyHistogram(apiLatencyBuckets),
			requests: map[int]uint64{},
		}
	})
}

type apiMetrics struct {
	mu       sync.Mutex
	requests map[int]uint64
	latency  *latencyHistogram
}

// PrometheusMetrics handles GET /metrics.
func (s *APIServer) PrometheusMetrics(w http.ResponseWriter, r *http.Request) {
	if s.erupeConfig == nil || !s.erupeConfig.Prometheus.Enabled {
		writeError(w, http.StatusNotFound, "not_found", "Metrics are disabled (Prometheus.Enabled)")
		return
	}
	s.ensureMetrics()

	var b strings.Builder

	// Server information. Emitted as a labelled gauge fixed at 1 so a
	// dashboard can join on the version without parsing the log.
	b.WriteString("# HELP erupe_build_info Server information, always 1.\n")
	b.WriteString("# TYPE erupe_build_info gauge\n")
	fmt.Fprintf(&b, "erupe_build_info{version=%q,commit=%q,client_mode=%q} 1\n",
		buildinfo.Version, buildinfo.Commit(), s.erupeConfig.ClientMode)

	// Uptime.
	uptime := 0.0
	if !s.startTime.IsZero() {
		uptime = time.Since(s.startTime).Seconds()
	}
	b.WriteString("# HELP erupe_uptime_seconds Seconds since the API server started.\n")
	b.WriteString("# TYPE erupe_uptime_seconds gauge\n")
	fmt.Fprintf(&b, "erupe_uptime_seconds %.0f\n", uptime)

	// Database reachability. A ping on every scrape is one query every 15 s
	// by default, which is cheap and catches a dead database before a player
	// does.
	dbOK := 0
	if s.db != nil && s.db.Ping() == nil {
		dbOK = 1
	}
	b.WriteString("# HELP erupe_database_up 1 when the database answers a ping.\n")
	b.WriteString("# TYPE erupe_database_up gauge\n")
	fmt.Fprintf(&b, "erupe_database_up %d\n", dbOK)

	// Live game state, from the in-process registry. Absent (no series) when
	// the API runs without channel servers, so a multi-instance deployment
	// does not report a misleading zero.
	if control := s.getGameControl(); control != nil {
		players := control.Players()
		raviente := control.Raviente()

		b.WriteString("# HELP erupe_players_connected Players currently in a channel.\n")
		b.WriteString("# TYPE erupe_players_connected gauge\n")
		fmt.Fprintf(&b, "erupe_players_connected %d\n", len(players))

		b.WriteString("# HELP erupe_channels Number of channel servers reporting state.\n")
		b.WriteString("# TYPE erupe_channels gauge\n")
		fmt.Fprintf(&b, "erupe_channels %d\n", len(raviente))

		b.WriteString("# HELP erupe_channel_players Players per channel.\n")
		b.WriteString("# TYPE erupe_channel_players gauge\n")
		for _, c := range raviente {
			fmt.Fprintf(&b, "erupe_channel_players{channel=%q,port=\"%d\"} %d\n",
				s.channelNameForPort(c.ChannelPort), c.ChannelPort, c.Players)
		}

		b.WriteString("# HELP erupe_raviente_started 1 when the Great Slaying is running on that channel.\n")
		b.WriteString("# TYPE erupe_raviente_started gauge\n")
		b.WriteString("# HELP erupe_raviente_signed_up Players signed up for the Great Slaying per channel.\n")
		b.WriteString("# TYPE erupe_raviente_signed_up gauge\n")
		b.WriteString("# HELP erupe_raviente_multiplier Great Slaying reward multiplier per channel.\n")
		b.WriteString("# TYPE erupe_raviente_multiplier gauge\n")
		for _, c := range raviente {
			started := 0
			if c.Started {
				started = 1
			}
			labels := fmt.Sprintf("channel=%q,port=\"%d\"", s.channelNameForPort(c.ChannelPort), c.ChannelPort)
			fmt.Fprintf(&b, "erupe_raviente_started{%s} %d\n", labels, started)
			fmt.Fprintf(&b, "erupe_raviente_signed_up{%s} %d\n", labels, c.Players)
			fmt.Fprintf(&b, "erupe_raviente_multiplier{%s} %s\n", labels, strconv.FormatFloat(c.Multiplier, 'g', -1, 64))
		}
	}

	// API latency and request counts for the operator surface only. Public
	// routes are dominated by launcher traffic and would drown the signal.
	lat := s.metrics.latency
	lat.mu.Lock()
	sum, total, counts := lat.sum, lat.total, append([]uint64(nil), lat.counts...)
	lat.mu.Unlock()

	b.WriteString("# HELP erupe_admin_request_duration_seconds Operator API request latency.\n")
	b.WriteString("# TYPE erupe_admin_request_duration_seconds histogram\n")
	for i, bound := range apiLatencyBuckets {
		fmt.Fprintf(&b, "erupe_admin_request_duration_seconds_bucket{le=%q} %d\n",
			strconv.FormatFloat(bound, 'g', -1, 64), counts[i])
	}
	fmt.Fprintf(&b, "erupe_admin_request_duration_seconds_bucket{le=\"+Inf\"} %d\n", total)
	fmt.Fprintf(&b, "erupe_admin_request_duration_seconds_sum %s\n", strconv.FormatFloat(sum, 'g', -1, 64))
	fmt.Fprintf(&b, "erupe_admin_request_duration_seconds_count %d\n", total)

	b.WriteString("# HELP erupe_admin_requests_total Operator API requests by HTTP status.\n")
	b.WriteString("# TYPE erupe_admin_requests_total counter\n")
	s.metrics.mu.Lock()
	codes := make([]int, 0, len(s.metrics.requests))
	for code := range s.metrics.requests {
		codes = append(codes, code)
	}
	sort.Ints(codes)
	for _, code := range codes {
		fmt.Fprintf(&b, "erupe_admin_requests_total{code=\"%d\"} %d\n", code, s.metrics.requests[code])
	}
	s.metrics.mu.Unlock()

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

// channelNameForPort resolves the human channel name for a port from the
// entrance configuration, so metrics line up with the in-game server list.
func (s *APIServer) channelNameForPort(port uint16) string {
	if s.erupeConfig == nil {
		return strconv.Itoa(int(port))
	}
	for _, entry := range s.erupeConfig.Entrance.Entries {
		for _, ch := range entry.Channels {
			if ch.Port == port {
				return entry.Name
			}
		}
	}
	return strconv.Itoa(int(port))
}
