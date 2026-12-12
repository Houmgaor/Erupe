package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ── Shops ───────────────────────────────────────────────────────────────────

func u16(v uint16) *uint16 { return &v }
func i8(v uint8) *uint8    { return &v }

func TestShopListAndCreate(t *testing.T) {
	s, repo := adminTestServer(t)
	repo.shops = []mockShopRow{
		{ShopType: 8, ShopID: 1, Item: ShopItemRow{ID: 100, ItemID: 5, Cost: 10, Quantity: 1, MinHR: u16(3)}},
		{ShopType: 9, ShopID: 1, Item: ShopItemRow{ID: 101, ItemID: 6, Cost: 20, Quantity: 1}},
	}

	rr := adminRequest(t, s, "GET", "/v2/admin/shops/8/1", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
	var tab ShopTabResponse
	decodeInto(t, rr, &tab)
	if len(tab.Items) != 1 || tab.Items[0].ID != 100 || tab.Truncated {
		t.Fatalf("got %+v", tab)
	}
	if tab.MaxItemRows != maxItemShopRows {
		t.Errorf("maxItemRows = %d, want %d", tab.MaxItemRows, maxItemShopRows)
	}

	rr = adminRequest(t, s, "POST", "/v2/admin/shops/8/1",
		map[string]any{"id": 200, "itemId": 42, "cost": 300, "quantity": 2, "minHr": 7})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create status %d: %s", rr.Code, rr.Body)
	}
	rr = adminRequest(t, s, "GET", "/v2/admin/shops/8/1", nil)
	decodeInto(t, rr, &tab)
	if len(tab.Items) != 2 {
		t.Fatalf("after create: %d items", len(tab.Items))
	}
}

func TestShopCreateDuplicateIDIs409(t *testing.T) {
	s, repo := adminTestServer(t)
	repo.shops = []mockShopRow{{ShopType: 8, ShopID: 1, Item: ShopItemRow{ID: 100, ItemID: 5, Cost: 1, Quantity: 1}}}
	rr := adminRequest(t, s, "POST", "/v2/admin/shops/8/1",
		map[string]any{"id": 100, "itemId": 9, "cost": 1, "quantity": 1})
	if rr.Code != http.StatusConflict {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
	// Reusing an id would hand the player the old purchase counter.
	if !strings.Contains(rr.Body.String(), "already_exists") {
		t.Errorf("body: %s", rr.Body)
	}
}

func TestShopCreateRejectsInvalid(t *testing.T) {
	cases := map[string]map[string]any{
		"no id":     {"itemId": 1, "cost": 1},
		"no item":   {"id": 5, "cost": 1},
		"bad level": {"id": 5, "itemId": 1, "cost": 1, "storeLevel": 300},
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			s, _ := adminTestServer(t)
			rr := adminRequest(t, s, "POST", "/v2/admin/shops/8/1", body)
			if rr.Code != http.StatusBadRequest {
				t.Fatalf("status %d: %s", rr.Code, rr.Body)
			}
		})
	}
}

func TestShopPatchAndDelete(t *testing.T) {
	s, repo := adminTestServer(t)
	repo.shops = []mockShopRow{
		{ShopType: 8, ShopID: 1, Item: ShopItemRow{ID: 100, ItemID: 5, Cost: 10, Quantity: 1}},
		{ShopType: 9, ShopID: 1, Item: ShopItemRow{ID: 200, ItemID: 6, Cost: 20, Quantity: 1}},
	}

	rr := adminRequest(t, s, "PATCH", "/v2/admin/shops/8/1/100",
		map[string]any{"itemId": 7, "cost": 99, "quantity": 3})
	if rr.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rr.Code, rr.Body)
	}
	if repo.shops[0].Item.Cost != 99 || repo.shops[0].Item.ItemID != 7 {
		t.Fatalf("row not updated: %+v", repo.shops[0].Item)
	}

	// A row in another tab is a 404, not an edit through the wrong shop.
	rr = adminRequest(t, s, "PATCH", "/v2/admin/shops/8/1/200", map[string]any{"cost": 1})
	if rr.Code != http.StatusNotFound {
		t.Fatalf("cross-tab patch: status %d", rr.Code)
	}
	rr = adminRequest(t, s, "DELETE", "/v2/admin/shops/8/1/200", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("cross-tab delete: status %d", rr.Code)
	}

	rr = adminRequest(t, s, "DELETE", "/v2/admin/shops/8/1/100", nil)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete status %d: %s", rr.Code, rr.Body)
	}
	if len(repo.shops) != 1 || repo.shops[0].Item.ID != 200 {
		t.Fatalf("after delete: %+v", repo.shops)
	}
}

func TestShopPatchRejectsIDChange(t *testing.T) {
	s, repo := adminTestServer(t)
	repo.shops = []mockShopRow{{ShopType: 8, ShopID: 1, Item: ShopItemRow{ID: 100, ItemID: 5, Cost: 1, Quantity: 1}}}
	rr := adminRequest(t, s, "PATCH", "/v2/admin/shops/8/1/100", map[string]any{"id": 101, "itemId": 5})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
}

func TestShopTruncationReported(t *testing.T) {
	s, repo := adminTestServer(t)
	for i := 0; i < maxItemShopRows+1; i++ {
		repo.shops = append(repo.shops, mockShopRow{
			ShopType: 8, ShopID: 1,
			Item: ShopItemRow{ID: uint32(i + 1), ItemID: 1, Cost: uint32(i), Quantity: 1},
		})
	}
	rr := adminRequest(t, s, "GET", "/v2/admin/shops/8/1", nil)
	var tab ShopTabResponse
	decodeInto(t, rr, &tab)
	if !tab.Truncated {
		t.Fatal("a tab above the client cap must say it is truncated")
	}
	if len(tab.Items) != maxItemShopRows+1 {
		t.Fatalf("the API shows every row it can, got %d", len(tab.Items))
	}
}

func TestShopCapMatchesChannelServer(t *testing.T) {
	// The cap is restated in this package to avoid a dependency; if the
	// channel server ever changes it, the shop editor would report wrongly.
	src, err := readRepoFile("server/channelserver/handlers_shop.go")
	if err != nil {
		t.Skip("source not available:", err)
	}
	if !strings.Contains(src, "const maxItemShopRows = 256") {
		t.Errorf("channel server cap changed: update api.maxItemShopRows")
	}
}

func TestShopBadScope(t *testing.T) {
	s, _ := adminTestServer(t)
	// 999 matches the digits-only route but not a uint8: answered, not crashed.
	rr := adminRequest(t, s, "GET", "/v2/admin/shops/999/1", nil)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
}

// ── Event quests ────────────────────────────────────────────────────────────

func TestEventQuestListAndPatch(t *testing.T) {
	s, repo := adminTestServer(t)
	start := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	repo.eventQuests = []EventQuestRow{
		{ID: 1, QuestType: i8(1), QuestID: intp(500), StartTime: &start, ActiveDays: intp(7), InactiveDays: intp(0)},
	}

	rr := adminRequest(t, s, "GET", "/v2/admin/event-quests", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
	var rows []EventQuestRow
	decodeInto(t, rr, &rows)
	if len(rows) != 1 || rows[0].ID != 1 {
		t.Fatalf("got %+v", rows)
	}

	newStart := start.Add(48 * time.Hour)
	rr = adminRequest(t, s, "PATCH", "/v2/admin/event-quests/1",
		map[string]any{"startTime": newStart.Format(time.RFC3339), "activeDays": 3})
	if rr.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", rr.Code, rr.Body)
	}
	got := repo.eventQuests[0]
	if !got.StartTime.Equal(newStart) || *got.ActiveDays != 3 {
		t.Fatalf("row not updated: %+v", got)
	}
	// Untouched fields stay.
	if got.InactiveDays == nil || *got.InactiveDays != 0 || *got.QuestID != 500 {
		t.Fatalf("partial update clobbered a field: %+v", got)
	}
}

func TestEventQuestPatchValidation(t *testing.T) {
	s, repo := adminTestServer(t)
	repo.eventQuests = []EventQuestRow{{ID: 1, QuestType: i8(1), QuestID: intp(500)}}
	cases := map[string]map[string]any{
		"negative active":   {"activeDays": -1},
		"negative inactive": {"inactiveDays": -2},
		"zero players":      {"maxPlayers": 0},
		"negative quest":    {"questId": -5},
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rr := adminRequest(t, s, "PATCH", "/v2/admin/event-quests/1", body)
			if rr.Code != http.StatusBadRequest {
				t.Fatalf("status %d: %s", rr.Code, rr.Body)
			}
		})
	}
}

func TestEventQuestPatchUnknownIs404(t *testing.T) {
	s, _ := adminTestServer(t)
	rr := adminRequest(t, s, "PATCH", "/v2/admin/event-quests/99", map[string]any{"activeDays": 1})
	if rr.Code != http.StatusNotFound {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
}

func TestEventQuestReset(t *testing.T) {
	s, repo := adminTestServer(t)
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	repo.eventQuests = []EventQuestRow{
		{ID: 1, QuestType: i8(1), QuestID: intp(1), StartTime: &old},
		{ID: 2, QuestType: i8(2), QuestID: intp(2), StartTime: &old},
	}

	// An empty body is valid and means "now".
	rr := adminRequest(t, s, "POST", "/v2/admin/event-quests/reset", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
	var resp struct {
		StartTime time.Time `json:"startTime"`
		Rows      int       `json:"rows"`
	}
	decodeInto(t, rr, &resp)
	if resp.Rows != 2 {
		t.Fatalf("rows = %d", resp.Rows)
	}
	if repo.eventQuests[0].StartTime.Equal(old) || repo.eventQuests[1].StartTime.Equal(old) {
		t.Fatal("reset did not move the start times")
	}

	// An explicit start time is honoured.
	want := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	rr = adminRequest(t, s, "POST", "/v2/admin/event-quests/reset",
		map[string]any{"startTime": want.Format(time.RFC3339)})
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
	if !repo.eventQuests[1].StartTime.Equal(want) {
		t.Fatalf("got %v want %v", repo.eventQuests[1].StartTime, want)
	}
}

func TestEventQuestResetBadBody(t *testing.T) {
	s, _ := adminTestServer(t)
	rr := adminRequest(t, s, "POST", "/v2/admin/event-quests/reset",
		map[string]any{"startTime": "not a date"})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
}

// ── Scope and auth ──────────────────────────────────────────────────────────

func TestShopAndEventQuestScopes(t *testing.T) {
	s, _, _ := apiKeyTestServer(t)
	contentKey, _ := createTestKey(t, s, "content", ScopeAdminContent)
	readKey, _ := createTestKey(t, s, "reader", ScopeReadPlayers)

	for _, target := range []string{
		"/v2/admin/shops/8/1",
		"/v2/admin/event-quests",
	} {
		if rr := doWithToken(t, s, contentKey, "GET", target, nil); rr.Code != http.StatusOK {
			t.Errorf("admin:content GET %s: %d %s", target, rr.Code, rr.Body)
		}
		if rr := doWithToken(t, s, readKey, "GET", target, nil); rr.Code != http.StatusForbidden {
			t.Errorf("read:players GET %s: %d, want 403", target, rr.Code)
		}
	}
}

func TestShopWritesNeedOperator(t *testing.T) {
	// A session token without users.op stops at AdminMiddleware.
	s, _ := adminTestServer(t)
	s.adminRepo.(*mockAPIAdminRepo).users[1].Op = false
	rr := adminRequest(t, s, "POST", "/v2/admin/shops/8/1",
		map[string]any{"id": 1, "itemId": 1, "cost": 1, "quantity": 1})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("status %d", rr.Code)
	}
}

func intp(v int) *int { return &v }

// readRepoFile reads a file relative to the repository root, so a test can
// pin a constant shared with the channel server without importing it.
func readRepoFile(rel string) (string, error) {
	b, err := os.ReadFile(filepath.Join("..", "..", rel))
	return string(b), err
}
