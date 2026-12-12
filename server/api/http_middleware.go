package api

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"
)

// The API used to mount github.com/gorilla/handlers (CORS, LoggingHandler,
// RecoveryHandler) and github.com/gorilla/mux, both archived since 2023. The
// replacements below keep the observable behaviour on the paths the launcher,
// the dashboard and mhf-outpost use.

// corsDefaultMethods and corsDefaultHeaders are Open CORS's defaults, which
// gorilla/handlers' CORS used without an explicit method or header option:
// a simple CORS request (no Origin-independent preflight) is allowed, and
// Authorization and Content-Type were added by the caller.
var (
	corsDefaultMethods = []string{http.MethodGet, http.MethodHead, http.MethodPost}
	corsDefaultHeaders = []string{"Accept", "Accept-Language", "Content-Language", "Origin",
		"Content-Type", "Authorization"}
)

// corsMiddleware answers CORS exactly as handlers.CORS with an empty
// allowed-origins list did: the response carries no CORS header unless the
// request has an Origin, which is a cross-origin request in the first place.
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Header["Origin"]; !ok {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodOptions {
			if _, ok := r.Header["Access-Control-Request-Method"]; !ok {
				// Not a preflight (no requested method); gorilla answered 400
				// only for a real preflight missing it, not for a bare OPTIONS.
				next.ServeHTTP(w, r)
				return
			}
			if !containsString(corsDefaultMethods, r.Header.Get("Access-Control-Request-Method")) {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			for _, v := range strings.Split(r.Header.Get("Access-Control-Request-Headers"), ",") {
				h := http.CanonicalHeaderKey(strings.TrimSpace(v))
				if h != "" && !containsString(corsDefaultHeaders, h) {
					w.WriteHeader(http.StatusForbidden)
					return
				}
			}
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		next.ServeHTTP(w, r)
	})
}

// loggingMiddleware writes one line per request to out in Apache Common Log
// Format, the shape handlers.LoggingHandler produced: the launcher's access
// logs, and any log parser built on them, keep reading it.
func loggingMiddleware(out *os.File) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w}
			next.ServeHTTP(rec, r)
			if rec.status == 0 {
				rec.status = http.StatusOK
			}
			_, _ = out.Write(writeCommonLogLine(r, start, rec.status, rec.size))
		})
	}
}

// writeCommonLogLine formats one CLF line:
// host - user [02/Jan/2006:15:04:05 -0700] "GET /path HTTP/1.1" 200 1234.
func writeCommonLogLine(r *http.Request, ts time.Time, status, size int) []byte {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	uri := r.RequestURI
	if r.ProtoMajor == 2 && r.Method == http.MethodConnect {
		uri = r.Host
	}
	if uri == "" {
		u := url.URL{Path: r.URL.Path, RawQuery: r.URL.RawQuery}
		uri = u.RequestURI()
	}

	var b strings.Builder
	b.WriteString(host)
	b.WriteString(" - - [")
	b.WriteString(ts.Format("02/Jan/2006:15:04:05 -0700"))
	b.WriteString(`] "`)
	b.WriteString(r.Method)
	b.WriteString(" ")
	b.WriteString(quoteLogField(uri))
	b.WriteString(" ")
	b.WriteString(r.Proto)
	b.WriteString(`" `)
	b.WriteString(strconv.Itoa(status))
	b.WriteString(" ")
	b.WriteString(strconv.Itoa(size))
	b.WriteString("\n")
	return []byte(b.String())
}

// quoteLogField escapes the characters CLF cannot carry verbatim.
func quoteLogField(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// recoveryMiddleware turns a panicking handler into a 500 instead of closing
// the connection, and logs the stack on the server's logger. It replaces
// handlers.RecoveryHandler, which the API server never actually mounted.
func (s *APIServer) recoveryMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if s.logger != nil {
					s.logger.Error("API handler panicked",
						zap.String("method", r.Method),
						zap.String("path", r.URL.Path),
						zap.String("panic", fmt.Sprint(rec)),
						zap.String("stack", string(debug.Stack())))
				}
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
