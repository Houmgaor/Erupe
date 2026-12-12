package api

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"go.uber.org/zap"
)

type contextKey string

const (
	userIDKey contextKey = "userID"
	scopesKey contextKey = "scopes"
	keyIDKey  contextKey = "keyID"
	// keyTouchInterval is how often a key's last_used_at is written. A
	// dashboard polling every 5 s would otherwise do 17k UPDATEs an hour.
	keyTouchInterval = time.Minute
)

// UserIDFromContext extracts the authenticated user ID from the request context.
// Returns the user ID and true if present, or 0 and false otherwise.
func UserIDFromContext(ctx context.Context) (uint32, bool) {
	uid, ok := ctx.Value(userIDKey).(uint32)
	return uid, ok
}

// APIKeyIDFromContext returns the API key that authenticated the request, if
// any. A request authenticated by a session token returns false, which is what
// the audit trail records.
func APIKeyIDFromContext(ctx context.Context) (int, bool) {
	id, ok := ctx.Value(keyIDKey).(int)
	return id, ok
}

// AuthMiddleware authenticates the bearer credential on the Authorization
// header and injects the user ID into the request context.
//
// Two credentials are accepted:
//
//   - an operator API key, whose plaintext starts with "erupe_". It is
//     resolved by SHA-256 lookup and carries its scopes;
//   - a player session token from /v2/login, which carries no scopes.
//
// An API key is tried only when the prefix matches, so an ordinary session
// token costs no extra query. Both paths answer the same 401 on failure, so
// the endpoint cannot be used to tell an unknown key from a wrong one.
func (s *APIServer) AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth == "" || !strings.HasPrefix(auth, "Bearer ") {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
			return
		}
		token := strings.TrimPrefix(auth, "Bearer ")

		var (
			userID uint32
			ctx    = r.Context()
			err    error
		)
		if strings.HasPrefix(token, apiKeyTokenPrefix) {
			// A key-shaped credential is never resolved against the session
			// table: without a key repository it is simply refused, so a
			// missing wiring cannot turn a key string into a session token.
			if s.apiKeyRepo == nil {
				writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
				return
			}
			owner, keyErr := s.apiKeyRepo.GetAPIKeyByHash(ctx, hashAPIKeyToken(token))
			switch {
			case errors.Is(keyErr, sql.ErrNoRows):
				writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
				return
			case keyErr != nil:
				s.logger.Error("API key lookup failed", zap.Error(keyErr))
				writeError(w, http.StatusInternalServerError, "internal_error", "Key lookup failed")
				return
			case owner.Expires != nil && !owner.Expires.After(time.Now()):
				writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
				return
			}
			s.touchAPIKey(ctx, owner.KeyID)
			ctx = context.WithValue(ctx, scopesKey, owner.Scopes)
			ctx = context.WithValue(ctx, keyIDKey, owner.KeyID)
			userID = owner.UserID
		} else {
			userID, err = s.userIDFromToken(ctx, token)
			if err != nil {
				writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
				return
			}
		}

		ctx = context.WithValue(ctx, userIDKey, userID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// touchAPIKey records a key's last use, at most once per keyTouchInterval per
// key, without holding the request. Failures are ignored: last_used_at is
// informational.
func (s *APIServer) touchAPIKey(ctx context.Context, keyID int) {
	if s.apiKeyRepo == nil {
		return
	}
	now := time.Now()
	s.touchMu.Lock()
	if s.touched == nil {
		s.touched = map[int]time.Time{}
	}
	if last, seen := s.touched[keyID]; seen && now.Sub(last) < keyTouchInterval {
		s.touchMu.Unlock()
		return
	}
	s.touched[keyID] = now
	s.touchMu.Unlock()

	// Synchronous on purpose: the write is throttled to once a minute per key,
	// so it is cheap, and a goroutine per request would only add races with
	// test shuffles for no gain.
	tctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := s.apiKeyRepo.TouchAPIKey(tctx, keyID); err != nil {
		s.logger.Debug("API key touch failed", zap.Int("key", keyID), zap.Error(err))
	}
}

// RequireScope rejects an API key that does not carry the given scope. It is a
// no-op for a request authenticated by a session token: those pass
// AdminMiddleware's operator check instead, and behaved this way before API
// keys existed.
func (s *APIServer) RequireScope(scope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, viaKey := APIKeyIDFromContext(r.Context()); viaKey && !hasScope(r.Context(), scope) {
				writeError(w, http.StatusForbidden, "forbidden", "API key lacks the "+scope+" scope")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// requestRemote returns the client address for the audit trail, without the
// ephemeral port when there is one.
func requestRemote(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// scopesString joins scopes for storage, matching parseScopes' format.
func scopesString(scopes []string) string {
	return strings.Join(scopes, ",")
}
