package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
)

// Scopes restrict what an API key may do. They only ever narrow access: an
// admin scope still requires users.op at request time (see AdminMiddleware),
// so demoting an account disables its keys without deleting them.
// apiKeyTokenPrefix marks an API key's plaintext so it is recognisable in a
// log or a secret scanner, and so AuthMiddleware can skip the key lookup for
// ordinary session tokens.
const apiKeyTokenPrefix = "erupe_"

const (
	// ScopeAdminUsers covers account management: users, bans, op/rights,
	// passwords, API keys, notices, distributions, config.
	ScopeAdminUsers = "admin:users"
	// ScopeAdminEvents covers starting and stopping events.
	ScopeAdminEvents = "admin:events"
	// ScopeAdminRaviente covers the Great Slaying state and start/stop.
	ScopeAdminRaviente = "admin:raviente"
	// ScopeAdminContent covers content reload, shop editing and event-quest
	// rotation.
	ScopeAdminContent = "admin:content"
	// ScopeReadPlayers covers reading live player and Raviente state. It is
	// the only scope that does not imply operator rights.
	ScopeReadPlayers = "read:players"
)

// apiKeyScopes is the fixed scope vocabulary. An unknown scope is rejected at
// creation rather than ignored, so a typo cannot silently grant less (or be
// assumed to grant more) than the operator meant.
var apiKeyScopes = map[string][]string{
	ScopeAdminUsers: {
		"GET /v2/admin/users", "GET /v2/admin/users/{id}",
		"PATCH /v2/admin/users/{id}", "POST /v2/admin/users/{id}/password",
		"POST|DELETE /v2/admin/users/{id}/ban",
		"GET|POST /v2/admin/notices", "DELETE /v2/admin/notices/{id}",
		"POST /v2/admin/mail",
		"GET|POST /v2/admin/distributions", "GET|DELETE /v2/admin/distributions/{id}",
		"POST /v2/admin/api-keys", "GET|DELETE /v2/admin/api-keys",
		"GET /v2/admin/audit",
		"GET /v2/admin/characters/{charID}/snapshots",
		"GET /v2/admin/characters/{charID}/snapshots/{snapshotID}",
		"POST /v2/admin/characters/{charID}/snapshots/{snapshotID}/restore",
		"GET|PATCH /v2/admin/config",
	},
	ScopeAdminEvents:   {"GET /v2/admin/events", "PUT|DELETE /v2/admin/events/{type}"},
	ScopeAdminRaviente: {"GET /v2/admin/raviente", "POST /v2/admin/raviente/{start,stop}"},
	ScopeAdminContent: {
		"POST /v2/admin/content/reload",
		"GET|POST /v2/admin/shops/{type}/{id}", "PATCH|DELETE /v2/admin/shops/{type}/{id}/{item}",
		"GET /v2/admin/event-quests", "POST /v2/admin/event-quests/reset",
		"PATCH /v2/admin/event-quests/{id}",
	},
	ScopeReadPlayers: {"GET /v2/admin/players", "GET /v2/admin/raviente"},
}

// KnownScopes returns the scope names in a stable order, for help text.
func KnownScopes() []string {
	return []string{ScopeAdminUsers, ScopeAdminEvents, ScopeAdminRaviente, ScopeAdminContent, ScopeReadPlayers}
}

// IsAdminScope reports whether a scope grants operator rights.
func IsAdminScope(scope string) bool {
	return strings.HasPrefix(scope, "admin:")
}

// parseScopes splits the comma-separated column into a scope list. Empty
// entries are dropped; an empty result means the key can do nothing.
func parseScopes(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// normalizeScopes validates a caller-supplied scope list: unknown names are
// rejected, duplicates are collapsed and the result is sorted.
func normalizeScopes(in []string) ([]string, string) {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := apiKeyScopes[s]; !ok {
			return nil, s
		}
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	slices.Sort(out)
	return out, ""
}

// hasScope reports whether the request context carries the given scope.
func hasScope(ctx context.Context, scope string) bool {
	scopes, ok := ctx.Value(scopesKey).([]string)
	if !ok {
		return false
	}
	return slices.Contains(scopes, scope)
}

// newAPIKeyToken returns a fresh random token and the SHA-256 hash stored in
// the database. The token is 32 bytes of crypto/rand, base64url-encoded, and
// prefixed with "erupe_" so it is recognisable in a log or a secret scanner.
func newAPIKeyToken() (token, hash string, err error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", "", err
	}
	token = apiKeyTokenPrefix + hex.EncodeToString(raw[:])
	return token, hashAPIKeyToken(token), nil
}

// hashAPIKeyToken is the SHA-256 of a token, hex-encoded. A 256-bit random
// token has enough entropy that a slow hash buys nothing: there is no
// dictionary to attack, unlike a user password.
func hashAPIKeyToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// apiKeyPrefix is the display prefix of a token: enough to tell two keys apart
// in a list, never enough to reconstruct the token.
func apiKeyPrefix(token string) string {
	const keep = 12 // "erupe_" + 6 hex chars
	if len(token) <= keep {
		return token
	}
	return token[:keep] + "…"
}
