package api

import (
	"net/http"
	"strings"
	"testing"
)

// systemMailServer is an operator server whose mock repo knows a few
// characters and their languages.
func systemMailServer(t *testing.T) (*APIServer, *mockAPIAdminRepo) {
	t.Helper()
	s, repo := adminTestServer(t)
	repo.charLanguages = map[uint32]string{
		10: "en",
		11: "fr",
		12: "jp",
		13: "", // no preference: the server default
	}
	return s, repo
}

func TestSendMailResolvesPerRecipient(t *testing.T) {
	s, repo := systemMailServer(t)
	rr := adminRequest(t, s, "POST", "/v2/admin/mail", map[string]any{
		"recipients": []uint32{10, 11, 12, 13},
		"subject":    map[string]string{"en": "Maintenance", "jp": "メンテ"},
		"body":       map[string]string{"en": "Back in an hour.", "jp": "1時間後に再開します。"},
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
	if len(repo.systemMails) != 4 {
		t.Fatalf("sent %d mails", len(repo.systemMails))
	}
	// en and the no-preference character get English.
	for _, id := range []uint32{10, 13} {
		if got := mailFor(repo, id).subject; got != "Maintenance" {
			t.Errorf("char %d subject = %q, want English", id, got)
		}
	}
	// jp gets Japanese.
	if got := mailFor(repo, 12).subject; got != "メンテ" {
		t.Errorf("jp subject = %q", got)
	}
	// fr has no French form. English is chosen over Japanese on purpose.
	if got := mailFor(repo, 11).subject; got != "Maintenance" {
		t.Errorf("fr subject = %q, want the English fallback", got)
	}
}

func TestSendMailPlainStringsGoAsIs(t *testing.T) {
	s, repo := systemMailServer(t)
	rr := adminRequest(t, s, "POST", "/v2/admin/mail", map[string]any{
		"recipients": []uint32{10, 12},
		"subject":    "Server restart",
		"body":       "Tonight at 02:00.",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
	for _, id := range []uint32{10, 12} {
		if got := mailFor(repo, id).subject; got != "Server restart" {
			t.Errorf("char %d subject = %q, want the plain string unchanged", id, got)
		}
	}
}

func TestSendMailAll(t *testing.T) {
	s, repo := systemMailServer(t)
	rr := adminRequest(t, s, "POST", "/v2/admin/mail", map[string]any{
		"all": true, "subject": "Hi", "body": "All of you",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
	if len(repo.systemMails) != 4 {
		t.Fatalf("all sent to %d characters", len(repo.systemMails))
	}
}

func TestSendMailToUser(t *testing.T) {
	s, repo := systemMailServer(t)
	// User 1 owns character 10 in the mock character repo.
	rr := adminRequest(t, s, "POST", "/v2/admin/mail", map[string]any{
		"userId": 1, "subject": "Hi", "body": "You",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
	if len(repo.systemMails) != 1 || repo.systemMails[0].charID != 10 {
		t.Fatalf("mails = %+v", repo.systemMails)
	}
}

func TestSendMailValidates(t *testing.T) {
	s, _ := systemMailServer(t)
	cases := map[string]struct {
		body   map[string]any
		status int
	}{
		"no recipient": {map[string]any{"subject": "a", "body": "b"}, http.StatusBadRequest},
		"all and ids":  {map[string]any{"all": true, "recipients": []uint32{1}, "subject": "a", "body": "b"}, http.StatusBadRequest},
		"ids and user": {map[string]any{"recipients": []uint32{1}, "userId": 1, "subject": "a", "body": "b"}, http.StatusBadRequest},
		"no subject":   {map[string]any{"recipients": []uint32{10}, "body": "b"}, http.StatusBadRequest},
		// 16 bytes of CP932 is the client's limit: refused, not truncated.
		"subject too long": {map[string]any{"recipients": []uint32{10}, "subject": "This subject is far too long", "body": "b"}, http.StatusBadRequest},
		// Japanese counts double, so 8 characters already overflow 15 bytes.
		"japanese subject too long": {map[string]any{"recipients": []uint32{10}, "subject": "メンテナンスのお知らせ", "body": "b"}, http.StatusBadRequest},
		"unknown language": {map[string]any{
			"recipients": []uint32{10}, "subject": map[string]string{"de": "Wartung"}, "body": "b",
		}, http.StatusBadRequest},
		"unknown recipient": {map[string]any{"recipients": []uint32{999}, "subject": "a", "body": "b"}, http.StatusInternalServerError},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			rr := adminRequest(t, s, "POST", "/v2/admin/mail", c.body)
			if rr.Code != c.status {
				t.Fatalf("status %d, want %d: %s", rr.Code, c.status, rr.Body)
			}
		})
	}
}

func TestSendMailEmptySelectionIs404(t *testing.T) {
	s, repo := systemMailServer(t)
	repo.charLanguages = map[uint32]string{}
	rr := adminRequest(t, s, "POST", "/v2/admin/mail", map[string]any{
		"all": true, "subject": "a", "body": "b",
	})
	if rr.Code != http.StatusNotFound {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
}

func TestSendMailNeedsAdminScope(t *testing.T) {
	s, _, _ := apiKeyTestServer(t)
	key, _ := createTestKey(t, s, "reader", ScopeReadPlayers)
	rr := doWithToken(t, s, key, "POST", "/v2/admin/mail", map[string]any{
		"recipients": []uint32{1}, "subject": "a", "body": "b",
	})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403", rr.Code)
	}
}

func TestUpdateUserLanguage(t *testing.T) {
	s, repo := adminTestServer(t)
	rr := adminRequest(t, s, "PATCH", "/v2/admin/users/2", map[string]any{"language": "fr"})
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
	if got := repo.users[2].Language; got == nil || *got != "fr" {
		t.Fatalf("language = %v", got)
	}

	// An empty string clears the preference.
	rr = adminRequest(t, s, "PATCH", "/v2/admin/users/2", map[string]any{"language": ""})
	if rr.Code != http.StatusOK {
		t.Fatalf("clear: %d %s", rr.Code, rr.Body)
	}
	if got := repo.users[2].Language; got == nil || *got != "" {
		t.Fatalf("after clear: %v", got)
	}

	rr = adminRequest(t, s, "PATCH", "/v2/admin/users/2", map[string]any{"language": "de"})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("unknown language: %d %s", rr.Code, rr.Body)
	}
	if !strings.Contains(rr.Body.String(), "invalid_language") {
		t.Errorf("body: %s", rr.Body)
	}

	// "language was not sent" is still an error when nothing else is sent.
	rr = adminRequest(t, s, "PATCH", "/v2/admin/users/2", map[string]any{})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("empty patch: %d", rr.Code)
	}
}

func mailFor(repo *mockAPIAdminRepo, charID uint32) systemMailRecord {
	for _, m := range repo.systemMails {
		if m.charID == charID {
			return m
		}
	}
	return systemMailRecord{}
}
