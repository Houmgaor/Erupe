package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// apiKeyTestServer returns an admin test server with an API key repo and an
// audit repo attached.
func apiKeyTestServer(t *testing.T) (*APIServer, *mockAPIKeyRepo, *mockAuditRepo) {
	t.Helper()
	s, _ := adminTestServer(t)
	keys := newMockAPIKeyRepo()
	audit := &mockAuditRepo{}
	s.apiKeyRepo = keys
	s.auditRepo = audit
	return s, keys, audit
}

// createTestKey mints a key through the API and returns its plaintext token
// and row.
func createTestKey(t *testing.T, s *APIServer, name string, scopes ...string) (string, APIKeyRow) {
	t.Helper()
	rr := adminRequest(t, s, "POST", "/v2/admin/api-keys",
		map[string]any{"name": name, "scopes": scopes})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create key: status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var resp createAPIKeyResponse
	decodeInto(t, rr, &resp)
	return resp.Token, resp.APIKeyRow
}

// doWithToken performs a request with an arbitrary bearer token.
func doWithToken(t *testing.T, s *APIServer, token, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *strings.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = strings.NewReader(string(raw))
	} else {
		rdr = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, rdr)
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	newTestRouter(s).ServeHTTP(rr, req)
	return rr
}

func TestAPIKeyTokenFormatAndHash(t *testing.T) {
	tok, hash, err := newAPIKeyToken()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tok, "erupe_") {
		t.Errorf("token %q should start with erupe_", tok)
	}
	// 32 random bytes, hex: 64 characters after the prefix.
	if len(tok) != len("erupe_")+64 {
		t.Errorf("token length = %d, want %d", len(tok), len("erupe_")+64)
	}
	if hash != hashAPIKeyToken(tok) {
		t.Error("hash mismatch")
	}
	if strings.Contains(hash, tok) {
		t.Error("hash must not contain the token")
	}
	prefix := apiKeyPrefix(tok)
	if !strings.HasPrefix(tok, strings.TrimSuffix(prefix, "…")) {
		t.Errorf("prefix %q is not a prefix of the token", prefix)
	}
	if len(prefix) >= len(tok) {
		t.Error("prefix must not reveal the whole token")
	}

	other, otherHash, _ := newAPIKeyToken()
	if tok == other || hash == otherHash {
		t.Error("two generated tokens must differ")
	}
}

func TestAPIKeyCreateReturnsTokenOnce(t *testing.T) {
	s, keys, audit := apiKeyTestServer(t)

	tok, row := createTestKey(t, s, "ci", ScopeReadPlayers)
	if row.ID == 0 || row.Name != "ci" || row.Scopes != ScopeReadPlayers {
		t.Errorf("unexpected row: %+v", row)
	}
	// The list must never contain the plaintext token or its hash.
	rr := adminRequest(t, s, "GET", "/v2/admin/api-keys", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("list: status = %d", rr.Code)
	}
	if strings.Contains(rr.Body.String(), tok) {
		t.Error("list leaked the plaintext token")
	}
	if strings.Contains(rr.Body.String(), hashAPIKeyToken(tok)) {
		t.Error("list leaked the token hash")
	}
	if !strings.Contains(rr.Body.String(), row.Prefix) {
		t.Error("list should show the display prefix")
	}
	// The audit trail records the creation but never the token.
	for _, e := range audit.entries {
		if strings.Contains(e.Detail, tok) || strings.Contains(e.Target, tok) {
			t.Error("audit trail leaked the token")
		}
	}
	if len(keys.hashes) != 1 {
		t.Errorf("repo should hold one hash, got %d", len(keys.hashes))
	}
}

func TestAPIKeyCreateValidation(t *testing.T) {
	s, _, _ := apiKeyTestServer(t)
	cases := []struct {
		name string
		body map[string]any
		code int
	}{
		{"no name", map[string]any{"scopes": []string{ScopeReadPlayers}}, http.StatusBadRequest},
		{"no scopes", map[string]any{"name": "x"}, http.StatusBadRequest},
		{"empty scopes", map[string]any{"name": "x", "scopes": []string{}}, http.StatusBadRequest},
		{"unknown scope", map[string]any{"name": "x", "scopes": []string{"admin:everything"}}, http.StatusBadRequest},
		{"bad expiry", map[string]any{"name": "x", "scopes": []string{ScopeReadPlayers}, "expiresAt": "tomorrow"}, http.StatusBadRequest},
		{"past expiry", map[string]any{"name": "x", "scopes": []string{ScopeReadPlayers}, "expiresAt": "2001-01-01T00:00:00Z"}, http.StatusBadRequest},
		{"far expiry", map[string]any{"name": "x", "scopes": []string{ScopeReadPlayers}, "expiresAt": "2500-01-01T00:00:00Z"}, http.StatusBadRequest},
		{"name too long", map[string]any{"name": strings.Repeat("a", 65), "scopes": []string{ScopeReadPlayers}}, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := adminRequest(t, s, "POST", "/v2/admin/api-keys", tc.body)
			if rr.Code != tc.code {
				t.Errorf("status = %d, want %d (body %s)", rr.Code, tc.code, rr.Body.String())
			}
		})
	}
}

func TestAPIKeyAuthAcceptsValidKeyAndRecordsScope(t *testing.T) {
	s, keys, _ := apiKeyTestServer(t)
	tok, row := createTestKey(t, s, "monitor", ScopeReadPlayers)

	rr := doWithToken(t, s, tok, "GET", "/v2/admin/api-keys", nil)
	// read:players does not include admin:users, so api-keys is refused.
	if rr.Code != http.StatusForbidden {
		t.Fatalf("api-keys with read:players key: status = %d, want 403", rr.Code)
	}
	if len(keys.touches) == 0 || keys.touches[0] != row.ID {
		t.Errorf("key should be touched, touches = %v", keys.touches)
	}
}

func TestAPIKeyAuthRejectsUnknownAndExpired(t *testing.T) {
	s, _, _ := apiKeyTestServer(t)

	rr := doWithToken(t, s, "erupe_deadbeef", "GET", "/v2/admin/audit", nil)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("unknown key: status = %d, want 401", rr.Code)
	}

	// A key created with an expiry in the past must be refused even though it
	// exists in the database.
	tok, hash, _ := newAPIKeyToken()
	past := time.Now().Add(-time.Minute)
	if _, err := s.apiKeyRepo.CreateAPIKey(t.Context(), 1, "old", hash, apiKeyPrefix(tok),
		ScopeAdminUsers, &past); err != nil {
		t.Fatal(err)
	}
	rr = doWithToken(t, s, tok, "GET", "/v2/admin/audit", nil)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("expired key: status = %d, want 401", rr.Code)
	}
}

func TestAPIKeyAuthFailsClosedWithoutRepo(t *testing.T) {
	s, _ := adminTestServer(t)
	// No apiKeyRepo wired: an erupe_ token must not fall back to the session
	// table, which would let a key-shaped string become a session token.
	s.sessionRepo = &mockAPISessionRepo{userID: 1}
	rr := doWithToken(t, s, "erupe_something", "GET", "/v2/admin/users", nil)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rr.Code)
	}
}

func TestSessionTokenStillUnscoped(t *testing.T) {
	s, _, _ := apiKeyTestServer(t)
	// op-token is a session token: its holder is an operator, so every route
	// is reachable regardless of scopes, exactly as before API keys existed.
	for _, target := range []string{"/v2/admin/users", "/v2/admin/api-keys", "/v2/admin/audit", "/v2/admin/events"} {
		rr := adminRequest(t, s, "GET", target, nil)
		if rr.Code == http.StatusForbidden {
			t.Errorf("session token refused %s with 403", target)
		}
	}
}

func TestAPIKeyScopeEnforcement(t *testing.T) {
	s, _, _ := apiKeyTestServer(t)

	cases := []struct {
		name   string
		scopes []string
		method string
		target string
		body   any
		want   int
	}{
		{"read:players allows players", []string{ScopeReadPlayers}, "GET", "/v2/admin/players", nil, http.StatusServiceUnavailable},
		{"read:players denies users", []string{ScopeReadPlayers}, "GET", "/v2/admin/users", nil, http.StatusForbidden},
		{"read:players denies events", []string{ScopeReadPlayers}, "GET", "/v2/admin/events", nil, http.StatusForbidden},
		{"read:players denies content", []string{ScopeReadPlayers}, "POST", "/v2/admin/content/reload", nil, http.StatusForbidden},
		{"read:players denies ravi start", []string{ScopeReadPlayers}, "POST", "/v2/admin/raviente/start", map[string]any{}, http.StatusForbidden},
		{"admin:events allows events", []string{ScopeAdminEvents}, "GET", "/v2/admin/events", nil, http.StatusOK},
		{"admin:events denies users", []string{ScopeAdminEvents}, "GET", "/v2/admin/users", nil, http.StatusForbidden},
		{"admin:users allows users", []string{ScopeAdminUsers}, "GET", "/v2/admin/users", nil, http.StatusOK},
		{"admin:users allows api key list", []string{ScopeAdminUsers}, "GET", "/v2/admin/api-keys", nil, http.StatusOK},
		{"admin:users denies events", []string{ScopeAdminUsers}, "GET", "/v2/admin/events", nil, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tok, _ := createTestKey(t, s, tc.name, tc.scopes...)
			rr := doWithToken(t, s, tok, tc.method, tc.target, tc.body)
			if rr.Code != tc.want {
				t.Errorf("%s %s = %d, want %d (body %s)", tc.method, tc.target, rr.Code, tc.want, rr.Body.String())
			}
		})
	}
}

func TestAPIKeyAdminScopeStillRequiresOp(t *testing.T) {
	s, _, _ := apiKeyTestServer(t)
	s.sessionRepo = &mockAPISessionRepo{userID: 2} // hunter, not an operator
	keys := s.apiKeyRepo.(*mockAPIKeyRepo)

	tok, hash, _ := newAPIKeyToken()
	if _, err := keys.CreateAPIKey(t.Context(), 2, "hunter-key", hash, apiKeyPrefix(tok),
		ScopeAdminUsers, nil); err != nil {
		t.Fatal(err)
	}
	rr := doWithToken(t, s, tok, "GET", "/v2/admin/users", nil)
	if rr.Code != http.StatusForbidden {
		t.Errorf("admin-scoped key of a non-operator: status = %d, want 403", rr.Code)
	}
}

func TestAPIKeyDeleteRevokesImmediately(t *testing.T) {
	s, _, _ := apiKeyTestServer(t)
	tok, row := createTestKey(t, s, "temp", ScopeAdminUsers)

	if rr := doWithToken(t, s, tok, "GET", "/v2/admin/users", nil); rr.Code != http.StatusOK {
		t.Fatalf("key should work before revoke: %d", rr.Code)
	}
	rr := doWithToken(t, s, tok, "DELETE", "/v2/admin/api-keys/"+itoa(row.ID), nil)
	if rr.Code != http.StatusBadRequest && rr.Code != http.StatusNoContent {
		// A key can revoke itself only if it also carries the scope; here it
		// does, so expect 204.
		t.Fatalf("revoke: status = %d", rr.Code)
	}
	rr = doWithToken(t, s, tok, "GET", "/v2/admin/users", nil)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("revoked key: status = %d, want 401", rr.Code)
	}
}

func TestAPIKeyCannotDeleteAnotherOperatorsKey(t *testing.T) {
	s, _, _ := apiKeyTestServer(t)
	_, otherRow := createTestKey(t, s, "theirs", ScopeAdminUsers)

	// User 2 is not an operator, so give the key to user 1 and try deleting
	// user 1's key while authenticated as user 1 but asking for a foreign id.
	rr := adminRequest(t, s, "DELETE", "/v2/admin/api-keys/"+itoa(otherRow.ID+99), nil)
	if rr.Code != http.StatusNotFound {
		t.Errorf("deleting an unknown key: status = %d, want 404", rr.Code)
	}

	// A key owned by someone else must not be deletable by user 1.
	tok, hash, _ := newAPIKeyToken()
	if _, err := s.apiKeyRepo.CreateAPIKey(t.Context(), 2, "user2", hash, apiKeyPrefix(tok), ScopeAdminUsers, nil); err != nil {
		t.Fatal(err)
	}
	var foreign APIKeyRow
	for _, k := range s.apiKeyRepo.(*mockAPIKeyRepo).keys {
		if k.UserID == 2 {
			foreign = k
		}
	}
	rr = adminRequest(t, s, "DELETE", "/v2/admin/api-keys/"+itoa(foreign.ID), nil)
	if rr.Code != http.StatusNotFound {
		t.Errorf("deleting another user's key: status = %d, want 404", rr.Code)
	}
}

func TestAPIKeyListIsPerOwner(t *testing.T) {
	s, keys, _ := apiKeyTestServer(t)
	_, mine := createTestKey(t, s, "mine", ScopeAdminUsers)

	tok, hash, _ := newAPIKeyToken()
	if _, err := keys.CreateAPIKey(t.Context(), 3, "theirs", hash, apiKeyPrefix(tok), ScopeAdminUsers, nil); err != nil {
		t.Fatal(err)
	}

	rr := adminRequest(t, s, "GET", "/v2/admin/api-keys", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d", rr.Code)
	}
	var resp struct {
		APIKeys []APIKeyRow `json:"apiKeys"`
	}
	decodeInto(t, rr, &resp)
	if len(resp.APIKeys) != 1 || resp.APIKeys[0].ID != mine.ID {
		t.Errorf("list returned %+v, want only key %d", resp.APIKeys, mine.ID)
	}
}

func TestAuditPersistsMutationsWithActorAndKey(t *testing.T) {
	s, _, audit := apiKeyTestServer(t)
	tok, row := createTestKey(t, s, "actor", ScopeAdminEvents)

	rr := doWithToken(t, s, tok, "DELETE", "/v2/admin/events/festa", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("stop event: status = %d (%s)", rr.Code, rr.Body.String())
	}

	var found *AuditRow
	for i := range audit.entries {
		if audit.entries[i].Action == "stop event" {
			found = &audit.entries[i]
		}
	}
	if found == nil {
		t.Fatal("stop event was not audited")
	}
	if found.ActorID == nil || *found.ActorID != 1 {
		t.Errorf("actor = %v, want 1", found.ActorID)
	}
	if found.KeyID == nil || *found.KeyID != row.ID {
		t.Errorf("key id = %v, want %d", found.KeyID, row.ID)
	}

	// The same mutation through a session token records no key id.
	rr = adminRequest(t, s, "DELETE", "/v2/admin/events/festa", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("stop event via session: status = %d", rr.Code)
	}
	last := audit.entries[len(audit.entries)-1]
	if last.KeyID != nil {
		t.Errorf("session-token mutation recorded key %v", last.KeyID)
	}
	if last.ActorID == nil || *last.ActorID != 1 {
		t.Errorf("actor = %v, want 1", last.ActorID)
	}
}

func TestAuditListEndpoint(t *testing.T) {
	s, _, _ := apiKeyTestServer(t)
	createTestKey(t, s, "one", ScopeAdminUsers)
	createTestKey(t, s, "two", ScopeAdminUsers)

	rr := adminRequest(t, s, "GET", "/v2/admin/audit?limit=1", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rr.Code, rr.Body.String())
	}
	var resp struct {
		Entries []AuditRow `json:"entries"`
	}
	decodeInto(t, rr, &resp)
	if len(resp.Entries) != 1 {
		t.Errorf("limit=1 returned %d entries", len(resp.Entries))
	}
	if resp.Entries[0].Action != "create api key" {
		t.Errorf("newest entry = %q, want create api key (newest first)", resp.Entries[0].Action)
	}
}

func TestAuditUnavailableWithoutRepo(t *testing.T) {
	s, _ := adminTestServer(t)
	rr := adminRequest(t, s, "GET", "/v2/admin/audit", nil)
	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rr.Code)
	}
}

func TestNormalizeScopes(t *testing.T) {
	got, bad := normalizeScopes([]string{"read:players", "admin:users", "read:players", " "})
	if bad != "" {
		t.Fatalf("unexpected bad scope %q", bad)
	}
	want := []string{ScopeAdminUsers, ScopeReadPlayers}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("got %v, want %v (sorted, deduped)", got, want)
	}
	if _, bad := normalizeScopes([]string{"admin:nope"}); bad != "admin:nope" {
		t.Errorf("bad = %q, want admin:nope", bad)
	}
	if parseScopes("") != nil {
		t.Error("empty scope column should parse to nil")
	}
	if s := parseScopes(" admin:users , read:players "); len(s) != 2 || s[0] != "admin:users" {
		t.Errorf("parse trims: %v", s)
	}
	if !IsAdminScope("admin:users") || IsAdminScope("read:players") {
		t.Error("IsAdminScope misclassifies")
	}
	if strings.Join(KnownScopes(), ",") != "admin:users,admin:events,admin:raviente,admin:content,read:players" {
		t.Errorf("KnownScopes = %v", KnownScopes())
	}
}
