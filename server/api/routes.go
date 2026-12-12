package api

import (
	"net/http"
)

// subRouter is the small part of gorilla/mux the API relied on: a group of
// routes sharing a URL prefix and a middleware stack. The stdlib ServeMux has
// no subrouters, so each group builds the full pattern ("/v2/characters/{id}")
// and the middleware is wrapped around the handler at registration time.
type subRouter struct {
	mux    *http.ServeMux
	prefix string
	stack  []func(http.Handler) http.Handler
}

// subRouter mounts a group of routes under prefix, inheriting the parent's
// middleware stack.
func (sr subRouter) subRouter(prefix string) subRouter {
	return subRouter{mux: sr.mux, prefix: sr.prefix + prefix, stack: sr.stack}
}

// use appends middleware to the group, like gorilla/mux's Use: only routes
// registered afterwards are wrapped.
func (sr *subRouter) use(middleware ...func(http.Handler) http.Handler) {
	sr.stack = append(sr.stack, middleware...)
}

// handleFunc registers handler for method and prefix + pattern. An empty
// method matches every method, as an unconstrained gorilla route did.
func (sr *subRouter) handleFunc(method, pattern string, handler http.HandlerFunc) {
	h := http.Handler(handler)
	for i := len(sr.stack) - 1; i >= 0; i-- {
		h = sr.stack[i](h)
	}
	sr.mux.Handle(method+" "+sr.prefix+pattern, h)
}

// handle registers an already-built handler (a file server, for instance).
func (sr *subRouter) handle(method, pattern string, handler http.Handler) {
	sr.handleFunc(method, pattern, handler.ServeHTTP)
}

// methods registers handler once per method, for routes that answer several
// methods on the same path (gorilla/mux's .Methods("PUT", "POST")).
func (sr *subRouter) methods(pattern string, handler http.HandlerFunc, methods ...string) {
	for _, m := range methods {
		sr.handleFunc(m, pattern, handler)
	}
}

// param returns a wildcard captured by a route pattern (net/http ServeMux
// syntax), or "" when the route has none. It replaces mux.Vars(r)[name].
func param(r *http.Request, name string) string {
	return r.PathValue(name)
}

// registerRoutes mounts every API route on mux. Start() and the routing tests
// both call it, so the table the tests exercise is the one the server serves:
// before, the test router was a hand-kept copy that could drift.
//
// Patterns use net/http.ServeMux syntax. The stdlib method wildcard is
// stricter than gorilla/mux by design: "GET /v2/login" answers 405 to a POST,
// where gorilla answered 404.
func (s *APIServer) registerRoutes(mux *http.ServeMux) {
	r := subRouter{mux: mux}

	// Prometheus metrics (#53 phase 4). Always mounted; the handler answers 404
	// unless Prometheus.Enabled is set, so enabling it needs no restart.
	r.handleFunc(http.MethodGet, "/metrics", s.PrometheusMetrics)

	// Dashboard routes (before catch-all). The aggregate statistics page stays
	// public: it carries no player names, character IDs or actions, and
	// operators use it as a liveness check. Anything player-level goes through
	// the operator API instead.
	r.handleFunc("", "/dashboard", s.Dashboard)
	r.handleFunc(http.MethodGet, "/api/dashboard/stats", s.DashboardStatsJSON)
	r.handleFunc(http.MethodGet, "/admin", s.AdminPage)

	// Legacy routes. The auth/mutation endpoints below decode a JSON request
	// body, so they must be POST-only: without method enforcement, bare GET
	// probes from internet scanners reach the handler and fail body decoding,
	// producing needless error-level log noise. The v2 equivalents already
	// enforce methods; these now match.
	r.handleFunc("", "/launcher", s.Launcher)
	r.handleFunc(http.MethodPost, "/login", s.Login)
	r.handleFunc(http.MethodPost, "/register", s.Register)
	r.handleFunc(http.MethodPost, "/character/create", s.CreateCharacter)
	r.handleFunc(http.MethodPost, "/character/delete", s.DeleteCharacter)
	r.handleFunc(http.MethodPost, "/character/export", s.ExportSave)
	r.handleFunc("", "/api/ss/bbs/upload.php", s.ScreenShot)
	// gorilla/mux's {id} captured slashes, so a punctuated token such as
	// "a.b" reached the handler whole; {id...} keeps that behaviour.
	r.handleFunc("", "/api/ss/bbs/{id...}", s.ScreenShotGet)
	r.handleFunc("", "/{$}", s.LandingPage)
	r.handleFunc("", "/health", s.Health)
	r.handleFunc("", "/version", s.Version)

	// V2 routes (with HTTP method enforcement)
	v2 := r.subRouter("/v2")
	v2.handleFunc(http.MethodPost, "/login", s.Login)
	v2.handleFunc(http.MethodPost, "/register", s.Register)
	v2.handleFunc(http.MethodGet, "/launcher", s.Launcher)
	v2.handleFunc(http.MethodGet, "/version", s.Version)
	v2.handleFunc(http.MethodGet, "/health", s.Health)
	v2.handleFunc(http.MethodGet, "/server/status", s.ServerStatus)
	v2.handleFunc(http.MethodGet, "/server/info", s.ServerInfo)

	// V2 authenticated routes
	v2Auth := v2.subRouter("")
	v2Auth.use(s.AuthMiddleware)
	v2Auth.handleFunc(http.MethodPost, "/characters", s.CreateCharacter)
	v2Auth.handleFunc(http.MethodPost, "/characters/{id}/delete", s.DeleteCharacter)
	v2Auth.handleFunc(http.MethodDelete, "/characters/{id}", s.DeleteCharacter)
	v2Auth.handleFunc(http.MethodGet, "/characters/{id}/export", s.ExportSave)
	v2Auth.handleFunc(http.MethodPost, "/characters/{id}/import", s.ImportSave)
	v2Auth.handleFunc(http.MethodPost, "/characters/{id}/import-token", s.IssueImportToken)

	// Operator endpoints (session token + users.op).
	s.registerAdminRoutes(v2)
}
