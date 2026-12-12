package api

import (
	"encoding/hex"
	"net/http"
	"strings"
	"testing"

	cfg "erupe-ce/config"
	"erupe-ce/server/gamecontrol"
)

// sessionTestServer returns an admin server with a fake game control that
// records session calls. Session actions are enabled in configuration unless
// the test overrides it.
func sessionTestServer(t *testing.T) (*APIServer, *fakeGameControl) {
	t.Helper()
	s, _, _ := apiKeyTestServer(t)
	// NewTestConfig builds a Config literal, so the Viper defaults (which turn
	// session actions on) do not apply: set it explicitly.
	s.erupeConfig.SessionActions = cfg.SessionActionsOptions{Enabled: true}
	fake := &fakeGameControl{}
	s.SetGameControl(fake)
	return s, fake
}

func TestKickPlayer(t *testing.T) {
	s, fake := sessionTestServer(t)
	rr := adminRequest(t, s, http.MethodPost, "/v2/admin/players/42/kick", map[string]string{"reason": "afk"})
	if rr.Code != http.StatusNoContent {
		t.Fatalf("status = %d (%s), want 204", rr.Code, rr.Body.String())
	}
	if len(fake.calls) != 1 || fake.calls[0].Kind != "kick" || fake.calls[0].CharID != 42 || fake.calls[0].Text != "afk" {
		t.Errorf("calls = %+v", fake.calls)
	}
}

func TestKickPlayerEmptyBodyAndErrors(t *testing.T) {
	s, fake := sessionTestServer(t)
	// No body at all is fine: the reason is optional.
	if rr := adminRequest(t, s, http.MethodPost, "/v2/admin/players/42/kick", nil); rr.Code != http.StatusNoContent {
		t.Errorf("empty body: status = %d, want 204", rr.Code)
	}
	fake.kickErr = gamecontrol.ErrPlayerNotFound
	if rr := adminRequest(t, s, http.MethodPost, "/v2/admin/players/42/kick", nil); rr.Code != http.StatusNotFound {
		t.Errorf("absent player: status = %d, want 404", rr.Code)
	}
	// The handlers parse the id themselves and answer 400, which also covers a
	// non-numeric wildcard: the stdlib router matches "abc" for {id} where
	// gorilla's [0-9]+ constraint did not.
	if rr := adminRequest(t, s, http.MethodPost, "/v2/admin/players/abc/kick", nil); rr.Code != http.StatusBadRequest {
		t.Errorf("non-numeric id: status = %d, want 400", rr.Code)
	}
}

func TestReloadStage(t *testing.T) {
	s, fake := sessionTestServer(t)
	fake.reloaded = 3
	rr := adminRequest(t, s, http.MethodPost, "/v2/admin/channels/54001/reload", map[string]string{"stageId": "hs_l0u1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rr.Code, rr.Body.String())
	}
	if fake.calls[0].Text != "hs_l0u1" || fake.calls[0].Port != 54001 {
		t.Errorf("call = %+v", fake.calls[0])
	}
	var resp struct {
		Sessions int `json:"sessions"`
	}
	decodeInto(t, rr, &resp)
	if resp.Sessions != 3 {
		t.Errorf("sessions = %d, want 3", resp.Sessions)
	}

	if rr := adminRequest(t, s, http.MethodPost, "/v2/admin/channels/54001/reload", map[string]string{}); rr.Code != http.StatusBadRequest {
		t.Errorf("missing stageId: status = %d, want 400", rr.Code)
	}
	fake.reloadErr = gamecontrol.ErrStageNotFound
	if rr := adminRequest(t, s, http.MethodPost, "/v2/admin/channels/54001/reload", map[string]string{"stageId": "nope"}); rr.Code != http.StatusNotFound {
		t.Errorf("unknown stage: status = %d, want 404", rr.Code)
	}
}

func TestSetCourseDefaultsToEnabled(t *testing.T) {
	s, fake := sessionTestServer(t)
	rr := adminRequest(t, s, http.MethodPost, "/v2/admin/users/7/courses", map[string]string{"course": "NBoost"})
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rr.Code, rr.Body.String())
	}
	if !fake.calls[0].Enabled {
		t.Error("omitted enabled should default to true")
	}
	var change gamecontrol.CourseChange
	decodeInto(t, rr, &change)
	if change.Course != "NBoost" || change.RightsAfter != change.RightsBefore|(1<<12) {
		t.Errorf("change = %+v", change)
	}

	rr = adminRequest(t, s, http.MethodPost, "/v2/admin/users/7/courses", map[string]any{"course": "NBoost", "enabled": false})
	if rr.Code != http.StatusOK {
		t.Fatalf("disable: status = %d", rr.Code)
	}
	if fake.calls[1].Enabled {
		t.Error("enabled=false was ignored")
	}

	fake.courseErr = gamecontrol.ErrUnknownCourse
	if rr := adminRequest(t, s, http.MethodPost, "/v2/admin/users/7/courses", map[string]string{"course": "nope"}); rr.Code != http.StatusNotFound {
		t.Errorf("unknown course: status = %d, want 404", rr.Code)
	}
	fake.courseErr = gamecontrol.ErrCourseDisabled
	if rr := adminRequest(t, s, http.MethodPost, "/v2/admin/users/7/courses", map[string]string{"course": "HL"}); rr.Code != http.StatusForbidden {
		t.Errorf("disabled course: status = %d, want 403", rr.Code)
	}
}

func TestSetKeyQuestRequiresConfigSwitch(t *testing.T) {
	s, fake := sessionTestServer(t)
	body := map[string]string{"kqf": "00112233445566778899aabbccddeeff"}

	// Off by default: the endpoint refuses before reaching the game layer.
	fake.keyQuestErr = gamecontrol.ErrKeyQuestDisabled
	if rr := adminRequest(t, s, http.MethodPut, "/v2/admin/characters/42/keyquest", body); rr.Code != http.StatusForbidden {
		t.Errorf("disabled: status = %d, want 403", rr.Code)
	}

	fake.keyQuestErr = nil
	rr := adminRequest(t, s, http.MethodPut, "/v2/admin/characters/42/keyquest", body)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("status = %d (%s)", rr.Code, rr.Body.String())
	}
	want, _ := hex.DecodeString(body["kqf"])
	if got := fake.calls[len(fake.calls)-1]; got.Kind != "keyquest" || string(got.KQF) != string(want) {
		t.Errorf("call = %+v", got)
	}

	// Validation happens before the game layer.
	before := len(fake.calls)
	for _, bad := range []string{"", "zz", "0011"} {
		if rr := adminRequest(t, s, http.MethodPut, "/v2/admin/characters/42/keyquest", map[string]string{"kqf": bad}); rr.Code != http.StatusBadRequest {
			t.Errorf("kqf %q: status = %d, want 400", bad, rr.Code)
		}
	}
	if len(fake.calls) != before {
		t.Error("invalid kqf reached the game layer")
	}
	fake.keyQuestErr = gamecontrol.ErrKeyQuestUnsupported
	if rr := adminRequest(t, s, http.MethodPut, "/v2/admin/characters/42/keyquest", body); rr.Code != http.StatusForbidden {
		t.Errorf("old client: status = %d, want 403", rr.Code)
	}
}

func TestTeleportRequiresConfigSwitch(t *testing.T) {
	s, fake := sessionTestServer(t)
	body := map[string]string{"stageId": "hs_l0u1"}

	fake.teleportErr = gamecontrol.ErrTeleportDisabled
	if rr := adminRequest(t, s, http.MethodPost, "/v2/admin/players/42/teleport", body); rr.Code != http.StatusForbidden {
		t.Errorf("disabled: status = %d, want 403", rr.Code)
	}

	fake.teleportErr = nil
	if rr := adminRequest(t, s, http.MethodPost, "/v2/admin/players/42/teleport", body); rr.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", rr.Code)
	}
	if got := fake.calls[len(fake.calls)-1]; got.Kind != "teleport" || got.Text != "hs_l0u1" {
		t.Errorf("call = %+v", got)
	}
	if rr := adminRequest(t, s, http.MethodPost, "/v2/admin/players/42/teleport", map[string]string{}); rr.Code != http.StatusBadRequest {
		t.Errorf("missing stageId: status = %d, want 400", rr.Code)
	}
}

func TestSessionActionsKillSwitch(t *testing.T) {
	s, fake := sessionTestServer(t)
	s.erupeConfig.SessionActions.Enabled = false

	cases := []struct{ method, target string }{
		{http.MethodPost, "/v2/admin/players/42/kick"},
		{http.MethodPost, "/v2/admin/channels/54001/reload"},
		{http.MethodPost, "/v2/admin/users/7/courses"},
		{http.MethodPut, "/v2/admin/characters/42/keyquest"},
		{http.MethodPost, "/v2/admin/players/42/teleport"},
	}
	for _, tc := range cases {
		body := map[string]string{"stageId": "x", "kqf": "00112233445566778899aabbccddeeff", "course": "HL"}
		rr := adminRequest(t, s, tc.method, tc.target, body)
		if rr.Code != http.StatusForbidden {
			t.Errorf("%s %s: status = %d, want 403", tc.method, tc.target, rr.Code)
		}
		if !strings.Contains(rr.Body.String(), "SessionActions.Enabled") {
			t.Errorf("%s: message does not name the config switch: %s", tc.target, rr.Body.String())
		}
	}
	if len(fake.calls) != 0 {
		t.Errorf("disabled server still reached the game layer: %+v", fake.calls)
	}

	// Reading the player list is not a session action and stays available.
	if rr := adminRequest(t, s, http.MethodGet, "/v2/admin/players", nil); rr.Code == http.StatusForbidden {
		t.Error("the kill switch must not disable the player list")
	}
}

func TestSessionActionScopes(t *testing.T) {
	s, _ := sessionTestServer(t)

	cases := []struct {
		name   string
		scopes []string
		method string
		target string
		body   any
		want   int
	}{
		{"read:players can kick", []string{ScopeReadPlayers}, http.MethodPost, "/v2/admin/players/42/kick", nil, http.StatusNoContent},
		{"read:players can reload a stage", []string{ScopeReadPlayers}, http.MethodPost, "/v2/admin/channels/1/reload", map[string]string{"stageId": "a"}, http.StatusOK},
		{"read:players cannot set a course", []string{ScopeReadPlayers}, http.MethodPost, "/v2/admin/users/7/courses", map[string]string{"course": "HL"}, http.StatusOK},
		// The destructive two need admin:users on top, so a monitoring key
		// cannot teleport or rewrite a key quest even with them enabled.
		{"read:players cannot keyquest", []string{ScopeReadPlayers}, http.MethodPut, "/v2/admin/characters/42/keyquest", map[string]string{"kqf": "00112233445566778899aabbccddeeff"}, http.StatusForbidden},
		{"read:players cannot teleport", []string{ScopeReadPlayers}, http.MethodPost, "/v2/admin/players/42/teleport", map[string]string{"stageId": "x"}, http.StatusForbidden},
		{"admin:users can keyquest", []string{ScopeAdminUsers}, http.MethodPut, "/v2/admin/characters/42/keyquest", map[string]string{"kqf": "00112233445566778899aabbccddeeff"}, http.StatusNoContent},
		{"admin:users can teleport", []string{ScopeAdminUsers}, http.MethodPost, "/v2/admin/players/42/teleport", map[string]string{"stageId": "x"}, http.StatusNoContent},
		{"admin:events cannot kick", []string{ScopeAdminEvents}, http.MethodPost, "/v2/admin/players/42/kick", nil, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tok, _ := createTestKey(t, s, tc.name, tc.scopes...)
			rr := doWithToken(t, s, tok, tc.method, tc.target, tc.body)
			if rr.Code != tc.want {
				t.Errorf("%s %s = %d, want %d (%s)", tc.method, tc.target, rr.Code, tc.want, rr.Body.String())
			}
		})
	}
}

func TestSessionActionsAreAudited(t *testing.T) {
	s, _ := sessionTestServer(t)
	audit, ok := s.auditRepo.(*mockAuditRepo)
	if !ok {
		t.Fatal("audit repo is not the mock")
	}

	adminRequest(t, s, http.MethodPost, "/v2/admin/players/42/kick", map[string]string{"reason": "afk"})
	adminRequest(t, s, http.MethodPost, "/v2/admin/users/7/courses", map[string]any{"course": "NBoost"})
	adminRequest(t, s, http.MethodPost, "/v2/admin/channels/54001/reload", map[string]string{"stageId": "hs_l0u1"})

	want := []string{"kick player", "set course", "reload stage"}
	if len(audit.entries) != len(want) {
		t.Fatalf("audited %d entries, want %d: %+v", len(audit.entries), len(want), audit.entries)
	}
	for i, action := range want {
		if audit.entries[i].Action != action {
			t.Errorf("entry %d = %q, want %q", i, audit.entries[i].Action, action)
		}
		if audit.entries[i].ActorID == nil || *audit.entries[i].ActorID != 1 {
			t.Errorf("entry %d has no actor", i)
		}
	}
	if !strings.Contains(audit.entries[1].Detail, "course=NBoost") {
		t.Errorf("course change detail = %q", audit.entries[1].Detail)
	}
}

func TestSessionActionsUnavailableWithoutGameControl(t *testing.T) {
	s, _, _ := apiKeyTestServer(t)
	s.erupeConfig.SessionActions = cfg.SessionActionsOptions{Enabled: true}
	rr := adminRequest(t, s, http.MethodPost, "/v2/admin/players/42/kick", nil)
	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rr.Code)
	}
}
