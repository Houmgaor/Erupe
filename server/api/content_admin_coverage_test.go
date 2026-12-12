package api

import (
	"database/sql"
	"net/http"
	"strings"
	"testing"
	"time"
)

func covDShopRow(id uint32) mockShopRow {
	return mockShopRow{ShopType: 8, ShopID: 1, Item: ShopItemRow{ID: id, ItemID: 1, Quantity: 1}}
}

func TestCovD_ShopInsertRaceIsConflict(t *testing.T) {
	s, _ := covDFailServer(t, covDUniqueErr{}, "InsertShopItem")
	rr := adminRequest(t, s, "POST", "/v2/admin/shops/8/1", map[string]any{"id": 9, "itemId": 1})
	if rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "already_exists") {
		t.Fatalf("got %d %s", rr.Code, rr.Body)
	}
}

func TestCovD_ShopCreateOverCapStillSucceeds(t *testing.T) {
	s, f := covDFailServer(t, nil)
	for i := 0; i < maxItemShopRows; i++ {
		f.shops = append(f.shops, covDShopRow(uint32(1000+i)))
	}
	rr := adminRequest(t, s, "POST", "/v2/admin/shops/8/1", map[string]any{"id": 9, "itemId": 1})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create over cap: %d %s", rr.Code, rr.Body)
	}
	var item ShopItemRow
	decodeInto(t, rr, &item)
	if item.Quantity != 1 {
		t.Errorf("default quantity = %d", item.Quantity)
	}
	rr = adminRequest(t, s, "GET", "/v2/admin/shops/8/1", nil)
	var tab ShopTabResponse
	decodeInto(t, rr, &tab)
	if !tab.Truncated || len(tab.Items) != maxItemShopRows+1 {
		t.Fatalf("tab truncated=%v rows=%d", tab.Truncated, len(tab.Items))
	}

	// The post-write row count check failing does not fail the write.
	s, f = covDFailServer(t, nil)
	f.failShopQueryFrom = 1
	rr = adminRequest(t, s, "POST", "/v2/admin/shops/8/1", map[string]any{"id": 10, "itemId": 1})
	if rr.Code != http.StatusCreated || len(f.shops) != 1 {
		t.Fatalf("create with failing recount: %d %s", rr.Code, rr.Body)
	}
}

func TestCovD_ShopPatchBranches(t *testing.T) {
	cases := []struct {
		name string
		body map[string]any
		fail string
		want int
		code string
	}{
		{"missing itemId", map[string]any{"cost": 3}, "", 400, "itemId is required"},
		{"store level", map[string]any{"itemId": 1, "storeLevel": 256}, "", 400, "storeLevel"},
		{"id change", map[string]any{"id": 10, "itemId": 1}, "", 400, "cannot be changed"},
		{"vanished", map[string]any{"itemId": 1}, "notfound", 404, "not_found"},
		{"ok default quantity", map[string]any{"itemId": 4, "quantity": 0}, "", 200, `"quantity":1`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var s *APIServer
			var f *covDFailRepo
			if tc.fail == "notfound" {
				s, f = covDFailServer(t, errNotFound, "UpdateShopItem")
			} else {
				s, f = covDFailServer(t, nil)
			}
			f.shops = []mockShopRow{covDShopRow(9)}
			rr := adminRequest(t, s, "PATCH", "/v2/admin/shops/8/1/9", tc.body)
			if rr.Code != tc.want || !strings.Contains(rr.Body.String(), tc.code) {
				t.Fatalf("got %d %s", rr.Code, rr.Body)
			}
			if tc.want == 200 && f.shops[0].Item.ItemID != 4 {
				t.Errorf("stored = %+v", f.shops[0].Item)
			}
		})
	}
}

func TestCovD_ShopDeleteVanishedIs404(t *testing.T) {
	s, f := covDFailServer(t, errNotFound, "DeleteShopItem")
	f.shops = []mockShopRow{covDShopRow(9)}
	rr := adminRequest(t, s, "DELETE", "/v2/admin/shops/8/1/9", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("got %d %s", rr.Code, rr.Body)
	}
	s, f = covDFailServer(t, nil)
	f.shops = []mockShopRow{covDShopRow(9)}
	if rr := adminRequest(t, s, "DELETE", "/v2/admin/shops/8/1/9", nil); rr.Code != http.StatusNoContent || len(f.shops) != 0 {
		t.Fatalf("delete: %d, rows left %d", rr.Code, len(f.shops))
	}
}

func TestCovD_EventQuestPatchAndReset(t *testing.T) {
	s, _ := covDFailServer(t, sql.ErrNoRows, "UpdateEventQuest")
	rr := adminRequest(t, s, "PATCH", "/v2/admin/event-quests/5", map[string]any{"activeDays": 2})
	if rr.Code != http.StatusNotFound {
		t.Fatalf("no rows: %d %s", rr.Code, rr.Body)
	}

	s, f := covDFailServer(t, nil)
	f.eventQuests = []EventQuestRow{{ID: 5}, {ID: 6}}
	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	rr = adminRequest(t, s, "PATCH", "/v2/admin/event-quests/5",
		map[string]any{"startTime": start, "activeDays": 3, "inactiveDays": 4})
	if rr.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", rr.Code, rr.Body)
	}
	q := f.eventQuests[0]
	if q.StartTime == nil || !q.StartTime.Equal(start) || *q.ActiveDays != 3 || *q.InactiveDays != 4 {
		t.Fatalf("stored = %+v", q)
	}

	rr = adminRequest(t, s, "POST", "/v2/admin/event-quests/reset", map[string]any{"startTime": start.Add(time.Hour)})
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"rows":2`) {
		t.Fatalf("reset: %d %s", rr.Code, rr.Body)
	}
	if !f.eventQuests[1].StartTime.Equal(start.Add(time.Hour)) {
		t.Fatalf("reset start = %v", f.eventQuests[1].StartTime)
	}
}

func TestCovD_IsUniqueViolation(t *testing.T) {
	if !isUniqueViolation(covDUniqueErr{}) {
		t.Error("23505 not recognised")
	}
	if isUniqueViolation(errMockAdminDB) {
		t.Error("plain error reported as unique violation")
	}
}
