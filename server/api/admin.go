package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"erupe-ce/common/i18n"
	"erupe-ce/server/channelserver"
	"erupe-ce/server/migrations"

	"github.com/gorilla/mux"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"golang.org/x/crypto/bcrypt"
)

// Operator endpoints under /v2/admin. They reuse the player session token
// from /v2/login; AdminMiddleware additionally requires users.op = true, the
// same flag the in-game !ban / !rights commands check. Every mutation is
// logged with the acting operator's user ID so the server log doubles as an
// audit trail.

const (
	adminMaxSearchResults = 200
	adminMaxNoticeLength  = 4096
)

// AdminMiddleware runs after AuthMiddleware and rejects non-operators.
func (s *APIServer) AdminMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, ok := UserIDFromContext(r.Context())
		if !ok || s.adminRepo == nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
			return
		}
		op, err := s.adminRepo.IsOp(r.Context(), userID)
		if err != nil || !op {
			writeError(w, http.StatusForbidden, "forbidden", "Operator rights required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// registerAdminRoutes mounts the operator endpoints on the /v2 subrouter.
// Shared with the routing tests so both see the same table.
func (s *APIServer) registerAdminRoutes(v2 *mux.Router) {
	admin := v2.PathPrefix("/admin").Subrouter()
	// Metrics wrap auth too, so a scrape shows 401 storms as well as handler
	// time.
	admin.Use(s.metricsMiddleware, s.AuthMiddleware, s.AdminMiddleware)

	// Routes are scoped so that a key only reaches what it was issued for
	// (see scopes.go). Session tokens are unaffected: RequireScope lets them
	// through and AdminMiddleware's operator check is the only gate.
	users := admin.PathPrefix("").Subrouter()
	users.Use(s.RequireScope(ScopeAdminUsers))
	users.HandleFunc("/users", s.AdminSearchUsers).Methods("GET")
	users.HandleFunc("/users/{id:[0-9]+}", s.AdminGetUser).Methods("GET")
	users.HandleFunc("/users/{id:[0-9]+}", s.AdminUpdateUser).Methods("PATCH")
	users.HandleFunc("/users/{id:[0-9]+}/password", s.AdminSetPassword).Methods("POST")
	users.HandleFunc("/users/{id:[0-9]+}/ban", s.AdminBan).Methods("POST")
	users.HandleFunc("/users/{id:[0-9]+}/ban", s.AdminUnban).Methods("DELETE")

	// System mail, sent to one player, one account's characters, or all, in
	// each recipient's own language.
	users.HandleFunc("/mail", s.AdminSendMail).Methods("POST")

	users.HandleFunc("/notices", s.AdminListNotices).Methods("GET")
	users.HandleFunc("/notices", s.AdminCreateNotice).Methods("POST")
	users.HandleFunc("/notices/{id:[0-9]+}", s.AdminDeleteNotice).Methods("DELETE")

	users.HandleFunc("/distributions", s.AdminListDistributions).Methods("GET")
	users.HandleFunc("/distributions", s.AdminCreateDistribution).Methods("POST")
	users.HandleFunc("/distributions/{id:[0-9]+}", s.AdminGetDistribution).Methods("GET")
	users.HandleFunc("/distributions/{id:[0-9]+}", s.AdminDeleteDistribution).Methods("DELETE")

	users.HandleFunc("/api-keys", s.AdminListAPIKeys).Methods("GET")
	users.HandleFunc("/api-keys", s.AdminCreateAPIKey).Methods("POST")
	users.HandleFunc("/api-keys/{id:[0-9]+}", s.AdminDeleteAPIKey).Methods("DELETE")

	users.HandleFunc("/audit", s.AdminListAudit).Methods("GET")

	users.HandleFunc("/config", s.AdminGetConfig).Methods("GET")
	users.HandleFunc("/config", s.AdminPatchConfig).Methods("PATCH")

	events := admin.PathPrefix("").Subrouter()
	events.Use(s.RequireScope(ScopeAdminEvents))
	events.HandleFunc("/events", s.AdminListEvents).Methods("GET")
	events.HandleFunc("/events/{type}", s.AdminStartEvent).Methods("PUT")
	events.HandleFunc("/events/{type}", s.AdminStopEvent).Methods("DELETE")

	// read:players is enough for the live views, so a monitoring key can be
	// issued without any admin scope.
	live := admin.PathPrefix("").Subrouter()
	live.Use(s.RequireScope(ScopeReadPlayers))
	live.HandleFunc("/players", s.AdminListPlayers).Methods("GET")
	live.HandleFunc("/raviente", s.AdminRaviente).Methods("GET")
	// Server-sent events (#53 phase 4). fetch-based streaming: see stream.go
	// for why there is no query-parameter ticket.
	live.HandleFunc("/stream", s.AdminStream).Methods("GET")

	// Session actions (#53 phase 3). Mounted under read:players because they
	// all start from a live player, but every one of them is listed in
	// sessionActionRoutes, which the audit trail and the scope tests share.
	//
	// The two destructive ones (key quest, teleport) additionally require
	// admin:users: a monitoring key must never reach them, even when the
	// operator enabled them for the server.
	actions := admin.PathPrefix("").Subrouter()
	actions.Use(
		s.RequireScope(ScopeReadPlayers),
		s.sessionActionsEnabled,
	)
	actions.HandleFunc("/players/{charID:[0-9]+}/kick", s.AdminKickPlayer).Methods("POST")
	actions.HandleFunc("/channels/{port:[0-9]+}/reload", s.AdminReloadStage).Methods("POST")
	actions.HandleFunc("/users/{id:[0-9]+}/courses", s.AdminSetCourse).Methods("POST")

	risky := admin.PathPrefix("").Subrouter()
	risky.Use(
		s.RequireScope(ScopeAdminUsers),
		s.sessionActionsEnabled,
	)
	risky.HandleFunc("/characters/{id:[0-9]+}/keyquest", s.AdminSetKeyQuest).Methods("PUT")
	risky.HandleFunc("/players/{charID:[0-9]+}/teleport", s.AdminTeleportPlayer).Methods("POST")

	// Durable savedata snapshots (#77). Restoring rewrites a character's save,
	// so these sit with the other destructive actions under admin:users rather
	// than with the read:players views. They are not behind the session-actions
	// switch: they work on a logged-out character by design.
	riskless := admin.PathPrefix("").Subrouter()
	riskless.Use(s.RequireScope(ScopeAdminUsers))
	riskless.HandleFunc("/characters/{charID:[0-9]+}/snapshots", s.AdminListSnapshots).Methods("GET")
	riskless.HandleFunc("/characters/{charID:[0-9]+}/snapshots/{snapshotID:[0-9]+}", s.AdminGetSnapshot).Methods("GET")
	riskless.HandleFunc("/characters/{charID:[0-9]+}/snapshots/{snapshotID:[0-9]+}/restore", s.AdminRestoreSnapshot).Methods("POST")

	ravi := admin.PathPrefix("").Subrouter()
	ravi.Use(s.RequireScope(ScopeAdminRaviente))
	ravi.HandleFunc("/raviente/start", s.AdminStartRaviente).Methods("PUT", "POST")
	ravi.HandleFunc("/raviente/stop", s.AdminStopRaviente).Methods("DELETE", "POST")

	content := admin.PathPrefix("").Subrouter()
	content.Use(s.RequireScope(ScopeAdminContent))
	content.HandleFunc("/content/reload", s.AdminReloadContent).Methods("POST")

	// Shop and event-quest editing (#16). Same scope as a content reload
	// because it is the same job one row at a time: an operator who may
	// rewrite a content file may change what it would have said.
	content.HandleFunc("/shops/{shopType:[0-9]+}/{shopID:[0-9]+}", s.AdminListShop).Methods("GET")
	content.HandleFunc("/shops/{shopType:[0-9]+}/{shopID:[0-9]+}", s.AdminCreateShopItem).Methods("POST")
	content.HandleFunc("/shops/{shopType:[0-9]+}/{shopID:[0-9]+}/{id:[0-9]+}", s.AdminUpdateShopItem).Methods("PATCH")
	content.HandleFunc("/shops/{shopType:[0-9]+}/{shopID:[0-9]+}/{id:[0-9]+}", s.AdminDeleteShopItem).Methods("DELETE")

	content.HandleFunc("/event-quests", s.AdminListEventQuests).Methods("GET")
	content.HandleFunc("/event-quests/reset", s.AdminResetEventQuests).Methods("POST")
	content.HandleFunc("/event-quests/{id:[0-9]+}", s.AdminUpdateEventQuest).Methods("PATCH")
}

// sessionActionsEnabled answers 403 when the operator switched session actions
// off entirely (SessionActions.Enabled). Session tokens are not exempt: this
// is a server capability, not a scope.
func (s *APIServer) sessionActionsEnabled(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.erupeConfig != nil && !s.erupeConfig.SessionActions.Enabled {
			writeError(w, http.StatusForbidden, "forbidden",
				"Session actions are disabled by server configuration (SessionActions.Enabled)")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// audit records a mutation with the operator who made it: in the server log,
// and in the persistent admin_audit table read by GET /v2/admin/audit. Logging
// alone was not enough to answer "who kicked this player yesterday" once the
// logs rotated.
//
// The zap fields are kept for the log line, and the first scalar fields also
// go into the table's target/detail columns. Never pass a secret (password,
// token) as a field.
func (s *APIServer) audit(r *http.Request, action string, fields ...zap.Field) {
	opID, hasOp := UserIDFromContext(r.Context())
	keyID, hasKey := APIKeyIDFromContext(r.Context())

	logFields := make([]zap.Field, 0, len(fields)+2)
	logFields = append(logFields, zap.Uint32("operator", opID))
	logFields = append(logFields, fields...)
	if hasKey {
		logFields = append(logFields, zap.Int("apiKey", keyID))
	}
	s.logger.Info("Admin: "+action, logFields...)

	if s.auditRepo == nil {
		return
	}
	entry := AuditEntry{
		Action: action,
		Target: auditTarget(fields),
		Detail: auditDetail(fields),
		Remote: requestRemote(r),
	}
	if hasOp {
		entry.ActorID = &opID
	}
	if hasKey {
		entry.KeyID = &keyID
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
	defer cancel()
	if err := s.auditRepo.Record(ctx, entry); err != nil {
		s.logger.Warn("Admin: audit record failed", zap.String("action", action), zap.Error(err))
	}
}

// auditTarget renders the first zap field as the audited target, e.g. the
// user id or the notice id.
func auditTarget(fields []zapcore.Field) string {
	for _, f := range fields {
		if v, ok := zapFieldScalar(f); ok {
			return f.Key + "=" + v
		}
	}
	return ""
}

// auditDetail renders the remaining scalar fields as a compact summary.
func auditDetail(fields []zapcore.Field) string {
	parts := make([]string, 0, len(fields))
	for i, f := range fields {
		if i == 0 {
			continue
		}
		if v, ok := zapFieldScalar(f); ok {
			parts = append(parts, f.Key+"="+v)
		}
	}
	return strings.Join(parts, " ")
}

// zapFieldScalar renders the scalar zap field kinds the audit uses. Anything
// else (objects, errors) is left to the log line.
func zapFieldScalar(f zapcore.Field) (string, bool) {
	switch f.Type {
	case zapcore.Int64Type:
		return strconv.FormatInt(f.Integer, 10), true
	case zapcore.Uint64Type:
		return strconv.FormatUint(uint64(f.Integer), 10), true
	case zapcore.Float64Type:
		return fmt.Sprint(f.Interface), true
	case zapcore.BoolType:
		return strconv.FormatBool(f.Integer != 0), true
	case zapcore.StringType:
		if f.String == "" {
			return "", false
		}
		return f.String, true
	}
	return "", false
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decodeBody(w http.ResponseWriter, r *http.Request, v interface{}) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Malformed request body")
		return false
	}
	return true
}

func pathID(r *http.Request) int {
	id, _ := strconv.Atoi(mux.Vars(r)["id"])
	return id
}

// ── Users ────────────────────────────────────────────────────────────────────

// AdminSearchUsers handles GET /v2/admin/users?q=<substring>&limit=<n>.
func (s *APIServer) AdminSearchUsers(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > adminMaxSearchResults {
		limit = 50
	}
	rows, err := s.adminRepo.SearchUsers(r.Context(), strings.TrimSpace(r.URL.Query().Get("q")), limit)
	if err != nil {
		s.logger.Error("Admin: user search failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"users": rows})
}

// AdminUserDetail is the GET /v2/admin/users/{id} payload.
type AdminUserDetail struct {
	AdminUserRow
	Characters []Character `json:"characters"`
}

// AdminGetUser handles GET /v2/admin/users/{id}.
func (s *APIServer) AdminGetUser(w http.ResponseWriter, r *http.Request) {
	id := uint32(pathID(r))
	row, err := s.adminRepo.GetUser(r.Context(), id)
	if isNotFound(err) {
		writeError(w, http.StatusNotFound, "not_found", "No such user")
		return
	}
	if err != nil {
		s.logger.Error("Admin: get user failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	chars, err := s.charRepo.GetForUser(r.Context(), id)
	if err != nil {
		s.logger.Error("Admin: list characters failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	if chars == nil {
		chars = []Character{}
	}
	writeJSON(w, http.StatusOK, AdminUserDetail{AdminUserRow: row, Characters: chars})
}

// AdminUpdateUser handles PATCH /v2/admin/users/{id} with {"op": bool} and/or {"rights": n}.
func (s *APIServer) AdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	id := uint32(pathID(r))
	var body struct {
		Op       *bool   `json:"op"`
		Rights   *uint32 `json:"rights"`
		Language *string `json:"language"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Op == nil && body.Rights == nil && body.Language == nil {
		writeError(w, http.StatusBadRequest, "missing_fields", "Provide op, rights and/or language")
		return
	}
	if body.Language != nil && *body.Language != "" && !i18n.Valid(*body.Language) {
		writeError(w, http.StatusBadRequest, "invalid_language",
			fmt.Sprintf("%q is not a language; use one of %s, or an empty string to clear it", *body.Language, strings.Join(i18n.Codes, ", ")))
		return
	}
	self, _ := UserIDFromContext(r.Context())
	if body.Op != nil && !*body.Op && id == self {
		// The last operator locking themselves out is the one mistake that
		// cannot be undone through this API.
		writeError(w, http.StatusBadRequest, "self_demotion", "You cannot remove your own operator rights")
		return
	}
	if body.Op != nil {
		if err := s.adminRepo.SetOp(r.Context(), id, *body.Op); err != nil {
			s.adminWriteUpdateError(w, err, "set op")
			return
		}
		s.audit(r, "set op", zap.Uint32("user", id), zap.Bool("op", *body.Op))
	}
	if body.Rights != nil {
		if err := s.adminRepo.SetRights(r.Context(), id, *body.Rights); err != nil {
			s.adminWriteUpdateError(w, err, "set rights")
			return
		}
		s.audit(r, "set rights", zap.Uint32("user", id), zap.Uint32("rights", *body.Rights))
	}
	if body.Language != nil {
		// The same preference the in-game language command writes, so an
		// operator can fix a player's language without them logging in.
		if err := s.adminRepo.SetLanguage(r.Context(), id, *body.Language); err != nil {
			s.adminWriteUpdateError(w, err, "set language")
			return
		}
		s.audit(r, "set language", zap.Uint32("user", id), zap.String("language", *body.Language))
	}
	row, err := s.adminRepo.GetUser(r.Context(), id)
	if err != nil {
		s.adminWriteUpdateError(w, err, "reload user")
		return
	}
	writeJSON(w, http.StatusOK, row)
}

func (s *APIServer) adminWriteUpdateError(w http.ResponseWriter, err error, what string) {
	if isNotFound(err) {
		writeError(w, http.StatusNotFound, "not_found", "No such user")
		return
	}
	s.logger.Error("Admin: "+what+" failed", zap.Error(err))
	writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
}

// AdminSetPassword handles POST /v2/admin/users/{id}/password with {"password": "…"}.
func (s *APIServer) AdminSetPassword(w http.ResponseWriter, r *http.Request) {
	id := uint32(pathID(r))
	var body struct {
		Password string `json:"password"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Password == "" {
		writeError(w, http.StatusBadRequest, "missing_fields", "Password required")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(body.Password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	if err := s.adminRepo.SetPasswordHash(r.Context(), id, string(hash)); err != nil {
		s.adminWriteUpdateError(w, err, "set password")
		return
	}
	s.audit(r, "reset password", zap.Uint32("user", id))
	w.WriteHeader(http.StatusNoContent)
}

// AdminBan handles POST /v2/admin/users/{id}/ban with an optional
// {"expires": "<RFC 3339>"}; no expiry means a permanent ban.
func (s *APIServer) AdminBan(w http.ResponseWriter, r *http.Request) {
	id := uint32(pathID(r))
	var body struct {
		Expires *time.Time `json:"expires"`
	}
	if r.ContentLength != 0 && !decodeBody(w, r, &body) {
		return
	}
	if body.Expires != nil && body.Expires.Before(time.Now()) {
		writeError(w, http.StatusBadRequest, "invalid_expiry", "Ban expiry is in the past")
		return
	}
	self, _ := UserIDFromContext(r.Context())
	if id == self {
		writeError(w, http.StatusBadRequest, "self_ban", "You cannot ban yourself")
		return
	}
	if _, err := s.adminRepo.GetUser(r.Context(), id); err != nil {
		s.adminWriteUpdateError(w, err, "ban lookup")
		return
	}
	if err := s.adminRepo.Ban(r.Context(), id, body.Expires); err != nil {
		s.adminWriteUpdateError(w, err, "ban")
		return
	}
	fields := []zap.Field{zap.Uint32("user", id)}
	if body.Expires != nil {
		fields = append(fields, zap.Time("expires", *body.Expires))
	}
	s.audit(r, "ban", fields...)
	w.WriteHeader(http.StatusNoContent)
}

// AdminUnban handles DELETE /v2/admin/users/{id}/ban.
func (s *APIServer) AdminUnban(w http.ResponseWriter, r *http.Request) {
	id := uint32(pathID(r))
	if err := s.adminRepo.Unban(r.Context(), id); err != nil {
		s.adminWriteUpdateError(w, err, "unban")
		return
	}
	s.audit(r, "unban", zap.Uint32("user", id))
	w.WriteHeader(http.StatusNoContent)
}

// ── Notices ──────────────────────────────────────────────────────────────────

// AdminListNotices handles GET /v2/admin/notices[?all=1].
func (s *APIServer) AdminListNotices(w http.ResponseWriter, r *http.Request) {
	rows, err := s.adminRepo.ListNotices(r.Context(), r.URL.Query().Get("all") == "")
	if err != nil {
		s.logger.Error("Admin: list notices failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"notices": rows})
}

// AdminCreateNotice handles POST /v2/admin/notices with {"body": "…", "expires": "<RFC 3339>"?}.
func (s *APIServer) AdminCreateNotice(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Body    string     `json:"body"`
		Expires *time.Time `json:"expires"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	body.Body = strings.TrimSpace(body.Body)
	if body.Body == "" {
		writeError(w, http.StatusBadRequest, "missing_fields", "Notice body required")
		return
	}
	if len(body.Body) > adminMaxNoticeLength {
		writeError(w, http.StatusBadRequest, "too_long", "Notice body too long")
		return
	}
	row, err := s.adminRepo.CreateNotice(r.Context(), body.Body, body.Expires)
	if err != nil {
		s.logger.Error("Admin: create notice failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	s.audit(r, "create notice", zap.Int("notice", row.ID))
	writeJSON(w, http.StatusCreated, row)
}

// AdminDeleteNotice handles DELETE /v2/admin/notices/{id}.
func (s *APIServer) AdminDeleteNotice(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	err := s.adminRepo.DeleteNotice(r.Context(), id)
	if isNotFound(err) {
		writeError(w, http.StatusNotFound, "not_found", "No such notice")
		return
	}
	if err != nil {
		s.logger.Error("Admin: delete notice failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	s.audit(r, "delete notice", zap.Int("notice", id))
	w.WriteHeader(http.StatusNoContent)
}

// ── Distributions ────────────────────────────────────────────────────────────

// AdminDistribution is a distribution with its items, used for both the
// create request and the detail response. EventName and Description accept a
// plain string or a {"jp": "…", "fr": "…"} language map; responses are
// resolved to the server language.
type AdminDistribution struct {
	DistributionRow
	Items []DistributionItemRow `json:"items"`
}

// UnmarshalJSON decodes a distribution request into DistributionRow. The
// embedded struct is flattened into the same JSON object as Items.
func (d *AdminDistribution) UnmarshalJSON(data []byte) error {
	var p struct {
		DistributionRow
		Items []DistributionItemRow `json:"items"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	d.DistributionRow = p.DistributionRow
	d.Items = p.Items
	return nil
}

// adminLanguage is the language the API resolves stored text maps against:
// the configured server language, so a response carries what players see by
// default.
func (s *APIServer) adminLanguage() string {
	if s.erupeConfig == nil {
		return ""
	}
	return s.erupeConfig.Language
}

// writeDistribution writes a distribution with its text resolved, so a
// language map stored in the row does not leak into the API as raw JSON.
func (s *APIServer) writeDistribution(w http.ResponseWriter, status int, d AdminDistribution) {
	d.EventName = channelserver.NewLocalizedPlain(d.EventName.Resolve(s.adminLanguage()))
	d.Description = channelserver.NewLocalizedPlain(d.Description.Resolve(s.adminLanguage()))
	writeJSON(w, status, d)
}

// AdminListDistributions handles GET /v2/admin/distributions.
func (s *APIServer) AdminListDistributions(w http.ResponseWriter, r *http.Request) {
	rows, err := s.adminRepo.ListDistributions(r.Context())
	if err != nil {
		s.logger.Error("Admin: list distributions failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	for i := range rows {
		rows[i].EventName = channelserver.NewLocalizedPlain(rows[i].EventName.Resolve(s.adminLanguage()))
		rows[i].Description = channelserver.NewLocalizedPlain(rows[i].Description.Resolve(s.adminLanguage()))
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"distributions": rows})
}

// AdminGetDistribution handles GET /v2/admin/distributions/{id}.
func (s *APIServer) AdminGetDistribution(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	rows, err := s.adminRepo.ListDistributions(r.Context())
	if err != nil {
		s.logger.Error("Admin: list distributions failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	var found *DistributionRow
	for i := range rows {
		if rows[i].ID == id {
			found = &rows[i]
			break
		}
	}
	if found == nil {
		writeError(w, http.StatusNotFound, "not_found", "No such distribution")
		return
	}
	items, err := s.adminRepo.GetDistributionItems(r.Context(), id)
	if err != nil {
		s.logger.Error("Admin: list distribution items failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	s.writeDistribution(w, http.StatusOK, AdminDistribution{DistributionRow: *found, Items: items})
}

// AdminCreateDistribution handles POST /v2/admin/distributions.
func (s *APIServer) AdminCreateDistribution(w http.ResponseWriter, r *http.Request) {
	var body AdminDistribution
	if !decodeBody(w, r, &body) {
		return
	}
	if len(body.Items) == 0 {
		writeError(w, http.StatusBadRequest, "missing_fields", "At least one item required")
		return
	}
	for _, it := range body.Items {
		if it.Quantity != nil && *it.Quantity <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_item", "Item quantity must be positive")
			return
		}
	}
	if body.EventName.Resolve("") == "" {
		body.EventName = channelserver.NewLocalizedPlain("GM Gift!")
	}
	if body.Description.Resolve("") == "" {
		body.Description = channelserver.NewLocalizedPlain("~C05You received a gift!")
	}
	// The channel server writes both as uint16-length strings; a longer
	// value would spill into the next field and corrupt the packet.
	if _, maxLen := body.EventName.Lengths(s.adminLanguage()); maxLen+1 > 0xFFFF {
		writeError(w, http.StatusBadRequest, "too_long", "Event name too long")
		return
	}
	if _, maxLen := body.Description.Lengths(s.adminLanguage()); maxLen+1 > 0xFFFF {
		writeError(w, http.StatusBadRequest, "too_long", "Description too long")
		return
	}
	if body.TimesAcceptable <= 0 {
		body.TimesAcceptable = 1
	}
	id, err := s.adminRepo.CreateDistribution(r.Context(), body.DistributionRow, body.Items)
	if err != nil {
		s.logger.Error("Admin: create distribution failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	s.audit(r, "create distribution", zap.Int("distribution", id),
		zap.String("name", body.EventName.Resolve(s.adminLanguage())), zap.Int("items", len(body.Items)))
	body.ID = id
	s.writeDistribution(w, http.StatusCreated, body)
}

// AdminDeleteDistribution handles DELETE /v2/admin/distributions/{id}.
func (s *APIServer) AdminDeleteDistribution(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	err := s.adminRepo.DeleteDistribution(r.Context(), id)
	if isNotFound(err) {
		writeError(w, http.StatusNotFound, "not_found", "No such distribution")
		return
	}
	if err != nil {
		s.logger.Error("Admin: delete distribution failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	s.audit(r, "delete distribution", zap.Int("distribution", id))
	w.WriteHeader(http.StatusNoContent)
}

// ── Events ───────────────────────────────────────────────────────────────────

// AdminListEvents handles GET /v2/admin/events.
func (s *APIServer) AdminListEvents(w http.ResponseWriter, r *http.Request) {
	rows, err := s.adminRepo.ListEvents(r.Context())
	if err != nil {
		s.logger.Error("Admin: list events failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"events": rows})
}

// AdminStartEvent handles PUT /v2/admin/events/{type} with an optional
// {"startTime": "<RFC 3339>"} (default: now). Any previous run of that
// event type is replaced, which is how the game restarts a Diva Defense or
// Festa cycle.
func (s *APIServer) AdminStartEvent(w http.ResponseWriter, r *http.Request) {
	eventType := mux.Vars(r)["type"]
	if err := validEventType(eventType); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_event_type", err.Error())
		return
	}
	var body struct {
		StartTime *time.Time `json:"startTime"`
	}
	if r.ContentLength != 0 && !decodeBody(w, r, &body) {
		return
	}
	start := time.Now()
	if body.StartTime != nil {
		start = *body.StartTime
	}
	row, err := s.adminRepo.ReplaceEvent(r.Context(), eventType, start)
	if err != nil {
		s.logger.Error("Admin: start event failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	s.audit(r, "start event", zap.String("type", eventType), zap.Time("start", start))
	writeJSON(w, http.StatusOK, row)
}

// AdminStopEvent handles DELETE /v2/admin/events/{type}.
func (s *APIServer) AdminStopEvent(w http.ResponseWriter, r *http.Request) {
	eventType := mux.Vars(r)["type"]
	if err := validEventType(eventType); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_event_type", err.Error())
		return
	}
	n, err := s.adminRepo.DeleteEvents(r.Context(), eventType)
	if err != nil {
		s.logger.Error("Admin: stop event failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	s.audit(r, "stop event", zap.String("type", eventType), zap.Int64("removed", n))
	writeJSON(w, http.StatusOK, map[string]int64{"removed": n})
}

// ── Content files ────────────────────────────────────────────────────────────

// AdminReloadContent handles POST /v2/admin/content/reload: synchronises the
// content directory (see server/migrations/content.go) into the database
// without a restart. Shop rows are read per request, so a reloaded shop is
// live immediately. Each file is its own transaction: on an error, the
// files applied before it stay applied and are listed in the reply.
func (s *APIServer) AdminReloadContent(w http.ResponseWriter, r *http.Request) {
	dir := s.erupeConfig.ResolvedContentPath()
	results, err := migrations.ApplyContentDir(s.db, s.logger.Named("content"), dir)
	if results == nil {
		results = []migrations.ContentResult{}
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		writeError(w, http.StatusNotFound, "content_dir_missing", fmt.Sprintf("No content directory at %s", dir))
		return
	case err != nil:
		s.audit(r, "reload content failed", zap.String("dir", dir), zap.Error(err))
		writeJSON(w, http.StatusUnprocessableEntity, map[string]interface{}{
			"error":   "content_error",
			"message": err.Error(),
			"dir":     dir,
			"files":   results,
		})
		return
	}
	s.audit(r, "reload content", zap.String("dir", dir), zap.Int("files", len(results)))
	writeJSON(w, http.StatusOK, map[string]interface{}{"dir": dir, "files": results})
}
