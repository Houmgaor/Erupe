package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// covDFailRepo wraps the in-memory admin repo and fails only the methods
// named in fail, so a handler's own error branch can be reached while the
// operator check (IsOp) still succeeds.
type covDFailRepo struct {
	*mockAPIAdminRepo
	fail map[string]error
	// queryShopCalls counts QueryShopItems calls; failShopQueryFrom makes
	// the n-th and later calls fail (0 = never).
	queryShopCalls    int
	failShopQueryFrom int
}

func (f *covDFailRepo) err(name string) error { return f.fail[name] }

func (f *covDFailRepo) SearchUsers(ctx context.Context, q string, l int) ([]AdminUserRow, error) {
	if e := f.err("SearchUsers"); e != nil {
		return nil, e
	}
	return f.mockAPIAdminRepo.SearchUsers(ctx, q, l)
}

func (f *covDFailRepo) GetUser(ctx context.Context, id uint32) (AdminUserRow, error) {
	if e := f.err("GetUser"); e != nil {
		return AdminUserRow{}, e
	}
	return f.mockAPIAdminRepo.GetUser(ctx, id)
}

func (f *covDFailRepo) SetOp(ctx context.Context, id uint32, op bool) error {
	if e := f.err("SetOp"); e != nil {
		return e
	}
	return f.mockAPIAdminRepo.SetOp(ctx, id, op)
}

func (f *covDFailRepo) SetRights(ctx context.Context, id uint32, r uint32) error {
	if e := f.err("SetRights"); e != nil {
		return e
	}
	return f.mockAPIAdminRepo.SetRights(ctx, id, r)
}

func (f *covDFailRepo) SetLanguage(ctx context.Context, id uint32, l string) error {
	if e := f.err("SetLanguage"); e != nil {
		return e
	}
	return f.mockAPIAdminRepo.SetLanguage(ctx, id, l)
}

func (f *covDFailRepo) SetPasswordHash(ctx context.Context, id uint32, h string) error {
	if e := f.err("SetPasswordHash"); e != nil {
		return e
	}
	return f.mockAPIAdminRepo.SetPasswordHash(ctx, id, h)
}

func (f *covDFailRepo) Ban(ctx context.Context, id uint32, exp *time.Time) error {
	if e := f.err("Ban"); e != nil {
		return e
	}
	return f.mockAPIAdminRepo.Ban(ctx, id, exp)
}

func (f *covDFailRepo) Unban(ctx context.Context, id uint32) error {
	if e := f.err("Unban"); e != nil {
		return e
	}
	return f.mockAPIAdminRepo.Unban(ctx, id)
}

func (f *covDFailRepo) ListNotices(ctx context.Context, a bool) ([]NoticeRow, error) {
	if e := f.err("ListNotices"); e != nil {
		return nil, e
	}
	return f.mockAPIAdminRepo.ListNotices(ctx, a)
}

func (f *covDFailRepo) CreateNotice(ctx context.Context, b string, exp *time.Time) (NoticeRow, error) {
	if e := f.err("CreateNotice"); e != nil {
		return NoticeRow{}, e
	}
	return f.mockAPIAdminRepo.CreateNotice(ctx, b, exp)
}

func (f *covDFailRepo) DeleteNotice(ctx context.Context, id int) error {
	if e := f.err("DeleteNotice"); e != nil {
		return e
	}
	return f.mockAPIAdminRepo.DeleteNotice(ctx, id)
}

func (f *covDFailRepo) ListDistributions(ctx context.Context) ([]DistributionRow, error) {
	if e := f.err("ListDistributions"); e != nil {
		return nil, e
	}
	return f.mockAPIAdminRepo.ListDistributions(ctx)
}

func (f *covDFailRepo) GetDistributionItems(ctx context.Context, id int) ([]DistributionItemRow, error) {
	if e := f.err("GetDistributionItems"); e != nil {
		return nil, e
	}
	return f.mockAPIAdminRepo.GetDistributionItems(ctx, id)
}

func (f *covDFailRepo) CreateDistribution(ctx context.Context, d DistributionRow, items []DistributionItemRow) (int, error) {
	if e := f.err("CreateDistribution"); e != nil {
		return 0, e
	}
	return f.mockAPIAdminRepo.CreateDistribution(ctx, d, items)
}

func (f *covDFailRepo) DeleteDistribution(ctx context.Context, id int) error {
	if e := f.err("DeleteDistribution"); e != nil {
		return e
	}
	return f.mockAPIAdminRepo.DeleteDistribution(ctx, id)
}

func (f *covDFailRepo) ListEvents(ctx context.Context) ([]AdminEventRow, error) {
	if e := f.err("ListEvents"); e != nil {
		return nil, e
	}
	return f.mockAPIAdminRepo.ListEvents(ctx)
}

func (f *covDFailRepo) ReplaceEvent(ctx context.Context, t string, s time.Time) (AdminEventRow, error) {
	if e := f.err("ReplaceEvent"); e != nil {
		return AdminEventRow{}, e
	}
	return f.mockAPIAdminRepo.ReplaceEvent(ctx, t, s)
}

func (f *covDFailRepo) DeleteEvents(ctx context.Context, t string) (int64, error) {
	if e := f.err("DeleteEvents"); e != nil {
		return 0, e
	}
	return f.mockAPIAdminRepo.DeleteEvents(ctx, t)
}

func (f *covDFailRepo) QueryShopItems(ctx context.Context, st uint8, sid uint32) ([]ShopItemRow, error) {
	f.queryShopCalls++
	if e := f.err("QueryShopItems"); e != nil {
		return nil, e
	}
	if f.failShopQueryFrom > 0 && f.queryShopCalls >= f.failShopQueryFrom {
		return nil, errMockAdminDB
	}
	return f.mockAPIAdminRepo.QueryShopItems(ctx, st, sid)
}

func (f *covDFailRepo) ShopItemExists(ctx context.Context, id uint32) (bool, error) {
	if e := f.err("ShopItemExists"); e != nil {
		return false, e
	}
	return f.mockAPIAdminRepo.ShopItemExists(ctx, id)
}

func (f *covDFailRepo) InsertShopItem(ctx context.Context, st uint8, sid uint32, it ShopItemRow) error {
	if e := f.err("InsertShopItem"); e != nil {
		return e
	}
	return f.mockAPIAdminRepo.InsertShopItem(ctx, st, sid, it)
}

func (f *covDFailRepo) UpdateShopItem(ctx context.Context, it ShopItemRow) error {
	if e := f.err("UpdateShopItem"); e != nil {
		return e
	}
	return f.mockAPIAdminRepo.UpdateShopItem(ctx, it)
}

func (f *covDFailRepo) DeleteShopItem(ctx context.Context, id uint32) error {
	if e := f.err("DeleteShopItem"); e != nil {
		return e
	}
	return f.mockAPIAdminRepo.DeleteShopItem(ctx, id)
}

func (f *covDFailRepo) QueryEventQuests(ctx context.Context) ([]EventQuestRow, error) {
	if e := f.err("QueryEventQuests"); e != nil {
		return nil, e
	}
	return f.mockAPIAdminRepo.QueryEventQuests(ctx)
}

func (f *covDFailRepo) UpdateEventQuest(ctx context.Context, row EventQuestRow) error {
	if e := f.err("UpdateEventQuest"); e != nil {
		return e
	}
	return f.mockAPIAdminRepo.UpdateEventQuest(ctx, row)
}

func (f *covDFailRepo) ResetEventQuestStartTimes(ctx context.Context, s time.Time) (int64, error) {
	if e := f.err("ResetEventQuestStartTimes"); e != nil {
		return 0, e
	}
	return f.mockAPIAdminRepo.ResetEventQuestStartTimes(ctx, s)
}

// covDUniqueErr mimics a PostgreSQL unique violation.
type covDUniqueErr struct{}

func (covDUniqueErr) Error() string    { return "duplicate key" }
func (covDUniqueErr) SQLState() string { return "23505" }

// covDFailServer returns the standard admin test server with its repo
// wrapped so the named methods fail with err.
func covDFailServer(t *testing.T, err error, methods ...string) (*APIServer, *covDFailRepo) {
	t.Helper()
	s, repo := adminTestServer(t)
	f := &covDFailRepo{mockAPIAdminRepo: repo, fail: map[string]error{}}
	for _, m := range methods {
		f.fail[m] = err
	}
	s.adminRepo = f
	return s, f
}

// covDRaw sends an admin request with a raw (possibly malformed) body.
func covDRaw(t *testing.T, s *APIServer, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer op-token")
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	newTestRouter(s).ServeHTTP(rr, req)
	return rr
}

func TestCovD_AdminRepoFailuresAre500(t *testing.T) {
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	cases := []struct {
		name   string
		fail   []string
		method string
		path   string
		body   interface{}
		setup  func(*covDFailRepo)
		want   int
	}{
		{"search", []string{"SearchUsers"}, "GET", "/v2/admin/users?q=x&limit=9999", nil, nil, 500},
		{"get user", []string{"GetUser"}, "GET", "/v2/admin/users/2", nil, nil, 500},
		{"set op", []string{"SetOp"}, "PATCH", "/v2/admin/users/2", map[string]any{"op": true}, nil, 500},
		{"set rights", []string{"SetRights"}, "PATCH", "/v2/admin/users/2", map[string]any{"rights": 5}, nil, 500},
		{"set language", []string{"SetLanguage"}, "PATCH", "/v2/admin/users/2", map[string]any{"language": "fr"}, nil, 500},
		{"reload user", []string{"GetUser"}, "PATCH", "/v2/admin/users/2", map[string]any{"rights": 5}, nil, 500},
		{"set password", []string{"SetPasswordHash"}, "POST", "/v2/admin/users/2/password", map[string]any{"password": "pw"}, nil, 500},
		{"ban lookup", []string{"GetUser"}, "POST", "/v2/admin/users/2/ban", map[string]any{"expires": future}, nil, 500},
		{"ban", []string{"Ban"}, "POST", "/v2/admin/users/2/ban", nil, nil, 500},
		{"unban", []string{"Unban"}, "DELETE", "/v2/admin/users/2/ban", nil, nil, 500},
		{"list notices", []string{"ListNotices"}, "GET", "/v2/admin/notices?all=1", nil, nil, 500},
		{"create notice", []string{"CreateNotice"}, "POST", "/v2/admin/notices", map[string]any{"body": "hi"}, nil, 500},
		{"delete notice", []string{"DeleteNotice"}, "DELETE", "/v2/admin/notices/1", nil, nil, 500},
		{"list dists", []string{"ListDistributions"}, "GET", "/v2/admin/distributions", nil, nil, 500},
		{"get dist list", []string{"ListDistributions"}, "GET", "/v2/admin/distributions/1", nil, nil, 500},
		{"get dist items", []string{"GetDistributionItems"}, "GET", "/v2/admin/distributions/1", nil,
			func(f *covDFailRepo) { f.dists = []DistributionRow{{ID: 1}} }, 500},
		{"create dist", []string{"CreateDistribution"}, "POST", "/v2/admin/distributions",
			map[string]any{"items": []map[string]any{{"itemType": 7, "itemId": 1, "quantity": 1}}}, nil, 500},
		{"delete dist", []string{"DeleteDistribution"}, "DELETE", "/v2/admin/distributions/1", nil, nil, 500},
		{"list events", []string{"ListEvents"}, "GET", "/v2/admin/events", nil, nil, 500},
		{"start event", []string{"ReplaceEvent"}, "PUT", "/v2/admin/events/diva", nil, nil, 500},
		{"stop event", []string{"DeleteEvents"}, "DELETE", "/v2/admin/events/diva", nil, nil, 500},
		{"list shop", []string{"QueryShopItems"}, "GET", "/v2/admin/shops/8/1", nil, nil, 500},
		{"shop exists", []string{"ShopItemExists"}, "POST", "/v2/admin/shops/8/1",
			map[string]any{"id": 9, "itemId": 1}, nil, 500},
		{"insert shop", []string{"InsertShopItem"}, "POST", "/v2/admin/shops/8/1",
			map[string]any{"id": 9, "itemId": 1}, nil, 500},
		{"patch shop tab", []string{"QueryShopItems"}, "PATCH", "/v2/admin/shops/8/1/9",
			map[string]any{"itemId": 1}, nil, 500},
		{"patch shop", []string{"UpdateShopItem"}, "PATCH", "/v2/admin/shops/8/1/9", map[string]any{"itemId": 1},
			func(f *covDFailRepo) {
				f.shops = []mockShopRow{{ShopType: 8, ShopID: 1, Item: ShopItemRow{ID: 9, ItemID: 1, Quantity: 1}}}
			}, 500},
		{"delete shop tab", []string{"QueryShopItems"}, "DELETE", "/v2/admin/shops/8/1/9", nil, nil, 500},
		{"delete shop", []string{"DeleteShopItem"}, "DELETE", "/v2/admin/shops/8/1/9", nil,
			func(f *covDFailRepo) {
				f.shops = []mockShopRow{{ShopType: 8, ShopID: 1, Item: ShopItemRow{ID: 9, ItemID: 1, Quantity: 1}}}
			}, 500},
		{"list event quests", []string{"QueryEventQuests"}, "GET", "/v2/admin/event-quests", nil, nil, 500},
		{"patch event quest", []string{"UpdateEventQuest"}, "PATCH", "/v2/admin/event-quests/1", map[string]any{"activeDays": 3}, nil, 500},
		{"reset event quests", []string{"ResetEventQuestStartTimes"}, "POST", "/v2/admin/event-quests/reset", nil, nil, 500},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := covDFailServer(t, errMockAdminDB, tc.fail...)
			if tc.setup != nil {
				tc.setup(f)
			}
			rr := adminRequest(t, s, tc.method, tc.path, tc.body)
			if rr.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tc.want, rr.Body)
			}
			if !strings.Contains(rr.Body.String(), "internal_error") {
				t.Errorf("body = %s", rr.Body)
			}
		})
	}
}

func TestCovD_AdminNotFoundAndValidation(t *testing.T) {
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	cases := []struct {
		name   string
		method string
		path   string
		body   interface{}
		want   int
		code   string
	}{
		{"get unknown user", "GET", "/v2/admin/users/99", nil, 404, "not_found"},
		{"patch unknown user", "PATCH", "/v2/admin/users/99", map[string]any{"op": true}, 404, "not_found"},
		{"patch no fields", "PATCH", "/v2/admin/users/2", map[string]any{}, 400, "missing_fields"},
		{"patch bad language", "PATCH", "/v2/admin/users/2", map[string]any{"language": "xx-nope"}, 400, "invalid_language"},
		{"self demotion", "PATCH", "/v2/admin/users/1", map[string]any{"op": false}, 400, "self_demotion"},
		{"password missing", "POST", "/v2/admin/users/2/password", map[string]any{"password": ""}, 400, "missing_fields"},
		{"password unknown user", "POST", "/v2/admin/users/99/password", map[string]any{"password": "x"}, 404, "not_found"},
		{"ban in past", "POST", "/v2/admin/users/2/ban", map[string]any{"expires": past}, 400, "invalid_expiry"},
		{"ban self", "POST", "/v2/admin/users/1/ban", nil, 400, "self_ban"},
		{"ban unknown", "POST", "/v2/admin/users/99/ban", nil, 404, "not_found"},
		{"notice empty", "POST", "/v2/admin/notices", map[string]any{"body": "   "}, 400, "missing_fields"},
		{"notice too long", "POST", "/v2/admin/notices", map[string]any{"body": strings.Repeat("a", adminMaxNoticeLength+1)}, 400, "too_long"},
		{"delete unknown notice", "DELETE", "/v2/admin/notices/77", nil, 404, "not_found"},
		{"get unknown dist", "GET", "/v2/admin/distributions/77", nil, 404, "not_found"},
		{"delete unknown dist", "DELETE", "/v2/admin/distributions/77", nil, 404, "not_found"},
		{"dist no items", "POST", "/v2/admin/distributions", map[string]any{"items": []any{}}, 400, "missing_fields"},
		{"dist zero qty", "POST", "/v2/admin/distributions",
			map[string]any{"items": []map[string]any{{"itemType": 7, "quantity": 0}}}, 400, "invalid_item"},
		{"dist long description", "POST", "/v2/admin/distributions",
			map[string]any{"description": strings.Repeat("d", 0x10000), "items": []map[string]any{{"itemType": 7}}}, 400, "too_long"},
		{"start bad type", "PUT", "/v2/admin/events/bogus", nil, 400, "invalid_event_type"},
		{"stop bad type", "DELETE", "/v2/admin/events/bogus", nil, 400, "invalid_event_type"},
		{"shop create bad scope", "POST", "/v2/admin/shops/999/1", map[string]any{"id": 1}, 400, "invalid_request"},
		{"shop create missing item", "POST", "/v2/admin/shops/8/1", map[string]any{"id": 1}, 400, "invalid_request"},
		{"shop create missing id", "POST", "/v2/admin/shops/8/1", map[string]any{"itemId": 1}, 400, "invalid_request"},
		{"shop create big level", "POST", "/v2/admin/shops/8/1", map[string]any{"id": 1, "itemId": 1, "storeLevel": 300}, 400, "invalid_request"},
		{"shop patch bad scope", "PATCH", "/v2/admin/shops/x/1/1", map[string]any{"itemId": 1}, 400, "invalid_request"},
		{"shop patch bad id", "PATCH", "/v2/admin/shops/8/1/0", map[string]any{"itemId": 1}, 400, "invalid_request"},
		{"shop patch not in tab", "PATCH", "/v2/admin/shops/8/1/5", map[string]any{"itemId": 1}, 404, "not_found"},
		{"shop delete bad scope", "DELETE", "/v2/admin/shops/8/x/1", nil, 400, "invalid_request"},
		{"shop delete bad id", "DELETE", "/v2/admin/shops/8/1/abc", nil, 400, "invalid_request"},
		{"shop delete not in tab", "DELETE", "/v2/admin/shops/8/1/5", nil, 404, "not_found"},
		{"event quest bad id", "PATCH", "/v2/admin/event-quests/0", map[string]any{"activeDays": 1}, 400, "invalid_request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := adminTestServer(t)
			rr := adminRequest(t, s, tc.method, tc.path, tc.body)
			if rr.Code != tc.want || !strings.Contains(rr.Body.String(), tc.code) {
				t.Fatalf("got %d %s, want %d %s", rr.Code, rr.Body, tc.want, tc.code)
			}
		})
	}
}

func TestCovD_AdminMalformedBodies(t *testing.T) {
	paths := []struct{ method, path string }{
		{"PATCH", "/v2/admin/users/2"},
		{"POST", "/v2/admin/users/2/password"},
		{"POST", "/v2/admin/users/2/ban"},
		{"POST", "/v2/admin/notices"},
		{"POST", "/v2/admin/distributions"},
		{"PUT", "/v2/admin/events/diva"},
		{"POST", "/v2/admin/shops/8/1"},
		{"PATCH", "/v2/admin/shops/8/1/9"},
		{"PATCH", "/v2/admin/event-quests/1"},
	}
	for _, p := range paths {
		s, _ := adminTestServer(t)
		rr := covDRaw(t, s, p.method, p.path, "{not json")
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "invalid_request") {
			t.Errorf("%s %s: %d %s", p.method, p.path, rr.Code, rr.Body)
		}
	}
}

func TestCovD_AdminUpdateUserAllFieldsAndLists(t *testing.T) {
	s, repo := adminTestServer(t)
	audit := &mockAuditRepo{}
	s.auditRepo = audit

	rr := adminRequest(t, s, "PATCH", "/v2/admin/users/2", map[string]any{"op": true, "rights": 14, "language": "fr"})
	if rr.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", rr.Code, rr.Body)
	}
	var u AdminUserRow
	decodeInto(t, rr, &u)
	if !u.Op || u.Rights != 14 {
		t.Fatalf("patched user = %+v", u)
	}
	if !repo.users[2].Op || repo.users[2].Rights != 14 {
		t.Fatalf("repo user = %+v", repo.users[2])
	}
	if len(audit.entries) != 3 || audit.entries[0].Action != "set op" || audit.entries[2].Action != "set language" {
		t.Fatalf("audit = %+v", audit.entries)
	}
	if a := audit.entries[0]; a.ActorID == nil || *a.ActorID != 1 || a.Target != "user=2" || a.Detail != "op=true" {
		t.Errorf("audit entry = %+v", a)
	}

	// A user with no characters is listed with an empty array, not null.
	s.charRepo = &mockAPICharacterRepo{}
	rr = adminRequest(t, s, "GET", "/v2/admin/users/2", nil)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"characters":[]`) {
		t.Fatalf("get user: %d %s", rr.Code, rr.Body)
	}
	s.charRepo = &mockAPICharacterRepo{charactersErr: errMockAdminDB}
	if rr := adminRequest(t, s, "GET", "/v2/admin/users/2", nil); rr.Code != http.StatusInternalServerError {
		t.Fatalf("get user chars error: %d", rr.Code)
	}

	// Permanent ban with an empty body, then unban.
	if rr := adminRequest(t, s, "POST", "/v2/admin/users/3/ban", nil); rr.Code != http.StatusNoContent {
		t.Fatalf("ban: %d %s", rr.Code, rr.Body)
	}
	if !repo.users[3].Banned {
		t.Fatal("user 3 not banned")
	}
	if rr := adminRequest(t, s, "DELETE", "/v2/admin/users/3/ban", nil); rr.Code != http.StatusNoContent {
		t.Fatalf("unban: %d", rr.Code)
	}
}

func TestCovD_AdminStartEventWithTime(t *testing.T) {
	s, _ := adminTestServer(t)
	start := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	rr := adminRequest(t, s, "PUT", "/v2/admin/events/festa", map[string]any{"startTime": start})
	if rr.Code != http.StatusOK {
		t.Fatalf("start: %d %s", rr.Code, rr.Body)
	}
	var ev AdminEventRow
	decodeInto(t, rr, &ev)
	if ev.EventType != "festa" || !ev.StartTime.Equal(start) {
		t.Fatalf("event = %+v", ev)
	}
	rr = adminRequest(t, s, "DELETE", "/v2/admin/events/festa", nil)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"removed":1`) {
		t.Fatalf("stop: %d %s", rr.Code, rr.Body)
	}
}

func TestCovD_AdminLanguageWithoutConfig(t *testing.T) {
	s := &APIServer{}
	if got := s.adminLanguage(); got != "" {
		t.Fatalf("adminLanguage without config = %q", got)
	}
}

func TestCovD_AdminDistributionDefaults(t *testing.T) {
	s, repo := adminTestServer(t)
	rr := adminRequest(t, s, "POST", "/v2/admin/distributions",
		map[string]any{"items": []map[string]any{{"itemType": 7, "itemId": 3, "quantity": 2}}})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rr.Code, rr.Body)
	}
	if len(repo.dists) != 1 || repo.dists[0].TimesAcceptable != 1 ||
		repo.dists[0].EventName.Resolve("") != "GM Gift!" {
		t.Fatalf("stored = %+v", repo.dists)
	}
	var d AdminDistribution
	if err := d.UnmarshalJSON([]byte(`{"items": 5}`)); err == nil {
		t.Fatal("UnmarshalJSON accepted a non-array items field")
	}
}

func TestCovD_ZapFieldScalarKinds(t *testing.T) {
	cases := []struct {
		f    zapcore.Field
		want string
		ok   bool
	}{
		{zap.Int("n", -3), "-3", true},
		{zap.Uint64("u", 7), "7", true},
		{zap.Uint32("user", 42), "42", true},
		{zap.Uint16("id", 9), "9", true},
		{zap.Uint8("shopType", 3), "3", true},
		{zap.Int32("i32", -5), "-5", true},
		{zap.Float64("f", 1.5), "1.5", true},
		{zap.Bool("b", false), "false", true},
		{zap.String("s", "v"), "v", true},
		{zap.String("s", ""), "", false},
		{zap.Time("until", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)), "2026-01-02T03:04:05Z", true},
		{zap.Duration("d", 90*time.Second), "1m30s", true},
		{zap.Error(errors.New("x")), "", false},
		{zap.Strings("list", []string{"a"}), "", false},
	}
	for _, tc := range cases {
		got, ok := zapFieldScalar(tc.f)
		if ok != tc.ok || got != tc.want {
			t.Errorf("%s: got %q %v, want %q %v", tc.f.Key, got, ok, tc.want, tc.ok)
		}
	}
}

func TestCovD_AuditFieldsTargetAndDetail(t *testing.T) {
	target, detail := auditFields([]zapcore.Field{
		zap.Error(errors.New("ignored")),
		zap.Uint32("user", 2),
		zap.Bool("op", true),
		zap.Uint8("shopType", 4),
	})
	if target != "user=2" || detail != "op=true shopType=4" {
		t.Errorf("auditFields = %q / %q, want user=2 / op=true shopType=4", target, detail)
	}
}

// covDFailingAudit makes every Record fail.
type covDFailingAudit struct{ mockAuditRepo }

func (*covDFailingAudit) Record(context.Context, AuditEntry) error { return errMockAdminDB }

func TestCovD_AuditRecordFailureDoesNotFailRequest(t *testing.T) {
	s, _ := adminTestServer(t)
	s.auditRepo = &covDFailingAudit{}
	rr := adminRequest(t, s, "DELETE", "/v2/admin/users/2/ban", nil)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("unban with failing audit: %d %s", rr.Code, rr.Body)
	}
}
