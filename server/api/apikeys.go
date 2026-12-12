package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"
)

// API key management (#53 phase 2.1). An operator creates a key for their own
// account only: there is no way to mint a key for someone else, so a
// compromised operator cannot plant a long-lived credential elsewhere. Every
// key event is audited.

const (
	apiKeyMaxNameLength   = 64
	apiKeyMaxLifetimeDays = 3650
)

type createAPIKeyRequest struct {
	Name      string   `json:"name"`
	Scopes    []string `json:"scopes"`
	ExpiresAt *string  `json:"expiresAt"`
}

type createAPIKeyResponse struct {
	APIKeyRow
	// Token is the plaintext key. It is returned once, here, and never again:
	// the server stores only its SHA-256 hash.
	Token string `json:"token"`
}

// AdminListAPIKeys handles GET /v2/admin/api-keys: the caller's own keys.
func (s *APIServer) AdminListAPIKeys(w http.ResponseWriter, r *http.Request) {
	userID, ok := UserIDFromContext(r.Context())
	if !ok || s.apiKeyRepo == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
		return
	}
	keys, err := s.apiKeyRepo.ListAPIKeys(r.Context(), userID)
	if err != nil {
		s.logger.Error("Admin: list API keys failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Could not list API keys")
		return
	}
	if keys == nil {
		keys = []APIKeyRow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"apiKeys": keys})
}

// AdminCreateAPIKey handles POST /v2/admin/api-keys. The plaintext token is
// returned once in the response.
func (s *APIServer) AdminCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	userID, ok := UserIDFromContext(r.Context())
	if !ok || s.apiKeyRepo == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
		return
	}
	var body createAPIKeyRequest
	if !decodeBody(w, r, &body) {
		return
	}

	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "missing_fields", "Name is required")
		return
	}
	if len(name) > apiKeyMaxNameLength {
		writeError(w, http.StatusBadRequest, "invalid_value", "Name is too long")
		return
	}
	if len(body.Scopes) == 0 {
		writeError(w, http.StatusBadRequest, "missing_fields", "At least one scope is required")
		return
	}
	scopes, bad := normalizeScopes(body.Scopes)
	if bad != "" {
		writeError(w, http.StatusBadRequest, "unknown_scope", "Unknown scope: "+bad)
		return
	}

	expires, ok := s.parseKeyExpiry(w, body.ExpiresAt)
	if !ok {
		return
	}

	token, hash, err := newAPIKeyToken()
	if err != nil {
		s.logger.Error("Admin: generate API key failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Could not generate a key")
		return
	}

	row, err := s.apiKeyRepo.CreateAPIKey(r.Context(), userID, name, hash, apiKeyPrefix(token), scopesString(scopes), expires)
	if err != nil {
		s.logger.Error("Admin: create API key failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Could not create the key")
		return
	}
	// The token itself is deliberately absent from the audit detail.
	s.audit(r, "create api key", zap.Int("key", row.ID), zap.String("name", name), zap.String("scopes", scopesString(scopes)))

	writeJSON(w, http.StatusCreated, createAPIKeyResponse{APIKeyRow: row, Token: token})
}

// parseKeyExpiry accepts an RFC 3339 timestamp for expiresAt. An empty or nil
// value means "no expiry". It is capped so a typo cannot create a key valid
// for centuries.
func (s *APIServer) parseKeyExpiry(w http.ResponseWriter, raw *string) (*time.Time, bool) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, true
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(*raw))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_expiry", "expiresAt must be an RFC 3339 timestamp")
		return nil, false
	}
	now := time.Now()
	if !t.After(now) {
		writeError(w, http.StatusBadRequest, "invalid_expiry", "expiresAt must be in the future")
		return nil, false
	}
	if t.After(now.AddDate(0, 0, apiKeyMaxLifetimeDays)) {
		writeError(w, http.StatusBadRequest, "invalid_expiry", "expiresAt is too far in the future")
		return nil, false
	}
	return &t, true
}

// AdminDeleteAPIKey handles DELETE /v2/admin/api-keys/{id}. The key is revoked
// immediately: the next request using it gets 401.
func (s *APIServer) AdminDeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	userID, ok := UserIDFromContext(r.Context())
	if !ok || s.apiKeyRepo == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
		return
	}
	keyID := pathID(r)
	if keyID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "Invalid API key id")
		return
	}
	deleted, err := s.apiKeyRepo.DeleteAPIKey(r.Context(), userID, keyID)
	if err != nil {
		s.logger.Error("Admin: delete API key failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Could not delete the key")
		return
	}
	if !deleted {
		// Also covers another operator's key: answering 404 rather than 403
		// keeps the key ids of other operators unenumerable.
		writeError(w, http.StatusNotFound, "not_found", "No such API key")
		return
	}
	s.audit(r, "delete api key", zap.Int("key", keyID))
	w.WriteHeader(http.StatusNoContent)
}

// AdminListAudit handles GET /v2/admin/audit?limit=&actor=. It reads the
// persistent audit trail, newest first.
func (s *APIServer) AdminListAudit(w http.ResponseWriter, r *http.Request) {
	if s.auditRepo == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Audit trail unavailable")
		return
	}
	limit := 50
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
		limit = min(v, 500)
	}
	actor := uint32(0)
	if v, err := strconv.Atoi(r.URL.Query().Get("actor")); err == nil && v > 0 {
		actor = uint32(v)
	}
	rows, err := s.auditRepo.ListAudit(r.Context(), limit, actor)
	if err != nil {
		s.logger.Error("Admin: list audit failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Could not read the audit trail")
		return
	}
	if rows == nil {
		rows = []AuditRow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": rows})
}
