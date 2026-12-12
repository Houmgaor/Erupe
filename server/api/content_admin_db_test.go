package api

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// Shop and event-quest repository methods against PostgreSQL. Both tables
// are snapshotted and restored, like the rest of the API DB tests, so these
// do not fight the channelserver tests sharing the database.

func TestShopRepoAgainstPostgres(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := NewAPIAdminRepository(db)

	restoreShop := snapshotTable(t, db, "shop_items")
	restoreBought := snapshotTable(t, db, "shop_items_bought")
	t.Cleanup(restoreShop)
	t.Cleanup(restoreBought)

	const shopType, shopID = 8, 4242

	// Insert, with a stable id so the purchase counter can be checked.
	item := ShopItemRow{ID: 987654, ItemID: 501, Cost: 300, Quantity: 2, MinHR: u16(5)}
	if err := repo.InsertShopItem(ctx, shopType, shopID, item); err != nil {
		t.Fatalf("insert: %v", err)
	}
	exists, err := repo.ShopItemExists(ctx, 987654)
	if err != nil || !exists {
		t.Fatalf("exists: %v %v", exists, err)
	}

	list, err := repo.QueryShopItems(ctx, shopType, shopID)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(list) != 1 || list[0].ItemID != 501 || list[0].Cost != 300 || list[0].MinHR == nil || *list[0].MinHR != 5 {
		t.Fatalf("rows: %+v", list)
	}

	// A purchase counter, then an update: the counter must survive.
	if _, err := db.Exec(`INSERT INTO shop_items_bought (character_id, shop_item_id, bought) VALUES (1, 987654, 3)`); err != nil {
		t.Fatalf("bought: %v", err)
	}
	item.Cost = 250
	if err := repo.UpdateShopItem(ctx, item); err != nil {
		t.Fatalf("update: %v", err)
	}
	var bought int
	if err := db.Get(&bought, `SELECT bought FROM shop_items_bought WHERE character_id=1 AND shop_item_id=987654`); err != nil || bought != 3 {
		t.Fatalf("counter after update: %d %v", bought, err)
	}

	// Updating an unknown id is the not-found signal, not a generic error.
	missing := item
	missing.ID = 111111
	if err := repo.UpdateShopItem(ctx, missing); !isNotFound(err) {
		t.Fatalf("update missing: %v", err)
	}

	// Delete takes the counters with it.
	if err := repo.DeleteShopItem(ctx, 987654); err != nil {
		t.Fatalf("delete: %v", err)
	}
	var n int
	if err := db.Get(&n, `SELECT count(*) FROM shop_items_bought WHERE shop_item_id=987654`); err != nil || n != 0 {
		t.Fatalf("orphan counters: %d %v", n, err)
	}
	if err := repo.DeleteShopItem(ctx, 987654); !isNotFound(err) {
		t.Fatalf("delete twice: %v", err)
	}
}

func TestShopRepoOrderingIsThePreviewOrder(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := NewAPIAdminRepository(db)
	restore := snapshotTable(t, db, "shop_items")
	t.Cleanup(restore)

	const shopType, shopID = 9, 4343
	for _, it := range []ShopItemRow{
		{ID: 30, ItemID: 1, Cost: 900, Quantity: 1},
		{ID: 10, ItemID: 1, Cost: 100, Quantity: 1},
		{ID: 20, ItemID: 1, Cost: 500, Quantity: 1},
	} {
		if err := repo.InsertShopItem(ctx, shopType, shopID, it); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := repo.QueryShopItems(ctx, shopType, shopID)
	if err != nil {
		t.Fatal(err)
	}
	// Cheap first, which is also the order the client keeps when it cuts the
	// tab at 256 rows: the API shows rows in exactly that order.
	if len(rows) != 3 || rows[0].Cost != 100 || rows[1].Cost != 500 || rows[2].Cost != 900 {
		t.Fatalf("order: %+v", rows)
	}
}

func TestEventQuestRepoAgainstPostgres(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := NewAPIAdminRepository(db)
	restore := snapshotTable(t, db, "event_quests")
	t.Cleanup(restore)

	var id uint32
	start := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	if err := db.QueryRow(`INSERT INTO event_quests (quest_type, quest_id, max_players, mark, flags, start_time, active_days, inactive_days)
		VALUES (1, 777001, 4, 0, -1, $1, 7, 0) RETURNING id`, start).Scan(&id); err != nil {
		t.Fatalf("seed: %v", err)
	}

	rows, err := repo.QueryEventQuests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found *EventQuestRow
	for i := range rows {
		if rows[i].ID == id {
			found = &rows[i]
		}
	}
	if found == nil {
		t.Fatalf("row %d not listed", id)
	}
	if found.QuestID == nil || *found.QuestID != 777001 || found.StartTime == nil || !found.StartTime.Equal(start) {
		t.Fatalf("row: %+v", found)
	}

	// Partial update: only activeDays.
	active := 3
	if err := repo.UpdateEventQuest(ctx, EventQuestRow{ID: id, ActiveDays: &active}); err != nil {
		t.Fatalf("update: %v", err)
	}
	var gotActive, gotInactive int
	var gotStart time.Time
	if err := db.QueryRow(`SELECT active_days, inactive_days, start_time FROM event_quests WHERE id=$1`, id).
		Scan(&gotActive, &gotInactive, &gotStart); err != nil {
		t.Fatal(err)
	}
	if gotActive != 3 || gotInactive != 0 || !gotStart.Equal(start) {
		t.Fatalf("after update: active=%d inactive=%d start=%v", gotActive, gotInactive, gotStart)
	}

	if err := repo.UpdateEventQuest(ctx, EventQuestRow{ID: 987654321, ActiveDays: &active}); !isNotFound(err) {
		t.Fatalf("update unknown: %v", err)
	}

	// Reset moves every row to one instant.
	when := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	n, err := repo.ResetEventQuestStartTimes(ctx, when)
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	if n < 1 {
		t.Fatalf("reset changed %d rows", n)
	}
	if err := db.QueryRow(`SELECT start_time FROM event_quests WHERE id=$1`, id).Scan(&gotStart); err != nil {
		t.Fatal(err)
	}
	if !gotStart.Equal(when) {
		t.Fatalf("start after reset: %v", gotStart)
	}
}

func TestShopDuplicateInsertIsAUniqueViolation(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := NewAPIAdminRepository(db)
	restore := snapshotTable(t, db, "shop_items")
	t.Cleanup(restore)

	item := ShopItemRow{ID: 555555, ItemID: 1, Cost: 1, Quantity: 1}
	if err := repo.InsertShopItem(ctx, 8, 4444, item); err != nil {
		t.Fatal(err)
	}
	err := repo.InsertShopItem(ctx, 8, 4445, item)
	if err == nil {
		t.Fatal("duplicate id accepted")
	}
	// The handler turns this into a 409; the check depends on the code.
	if !isUniqueViolation(err) {
		t.Fatalf("not recognised as a unique violation: %v", err)
	}
}

func TestMailRepoAgainstPostgres(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := NewAPIAdminRepository(db)

	restoreUsers := snapshotTable(t, db, "users")
	restoreChars := snapshotTable(t, db, "characters")
	restoreMail := snapshotTable(t, db, "mail")
	// Cleanups run last-registered first: mail, then characters, then users,
	// so no foreign key blocks a restore.
	t.Cleanup(restoreUsers)
	t.Cleanup(restoreChars)
	t.Cleanup(restoreMail)

	var userID, charID uint32
	// A unique account name: another package's tests can restore a snapshot of
	// `users` while this runs, and a fixed name would then collide with the
	// copy they put back.
	name := fmt.Sprintf("maili18n_%d", time.Now().UnixNano())
	if err := db.QueryRow(`INSERT INTO users (username, password, language) VALUES ($1, 'x', 'fr') RETURNING id`, name).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	// A character's id is used verbatim, so pick one nobody else in this
	// database uses while the test runs.
	charID = 990001
	if _, err := db.Exec(`INSERT INTO characters (id, user_id, name, deleted) VALUES ($1, $2, 'I18n', false)`, charID, userID); err != nil {
		t.Fatalf("character: %v", err)
	}

	lang, err := repo.GetLanguageForChar(ctx, charID)
	if err != nil || lang != "fr" {
		t.Fatalf("language = %q %v", lang, err)
	}
	if _, err := repo.GetLanguageForChar(ctx, 990002); !isNotFound(err) {
		t.Fatalf("unknown character: %v", err)
	}

	all, err := repo.ListMailRecipientChars(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, r := range all {
		if r.charID == charID {
			found = true
			if r.lang != "fr" {
				t.Errorf("list language = %q", r.lang)
			}
		}
	}
	if !found {
		t.Fatal("live character missing from the recipient list")
	}

	if err := repo.SendSystemMail(ctx, charID, "メンテ", "1時間後に再開します。"); err != nil {
		t.Fatalf("send: %v", err)
	}
	var subject, body string
	var sender int
	var isSys bool
	if err := db.QueryRow(`SELECT sender_id, subject, body, is_sys_message FROM mail WHERE recipient_id=$1 ORDER BY id DESC LIMIT 1`, charID).
		Scan(&sender, &subject, &body, &isSys); err != nil {
		t.Fatal(err)
	}
	// The sender is a real character: the column is a foreign key.
	if sender == 0 || !isSys || subject != "メンテ" || body != "1時間後に再開します。" {
		t.Fatalf("stored mail: sender=%d sys=%v subject=%q", sender, isSys, subject)
	}

	// A deleted character is not a recipient: mail to it would never be read.
	if _, err := db.Exec(`UPDATE characters SET deleted=true WHERE id=$1`, charID); err != nil {
		t.Fatal(err)
	}
	all, err = repo.ListMailRecipientChars(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range all {
		if r.charID == charID {
			t.Fatal("deleted character still selected")
		}
	}
}

func TestSetLanguageAgainstPostgres(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := NewAPIAdminRepository(db)
	restore := snapshotTable(t, db, "users")
	t.Cleanup(restore)

	var uid uint32
	// See TestMailRepoAgainstPostgres: the name must not be reusable by a
	// snapshot restored elsewhere.
	name := fmt.Sprintf("langadmin_%d", time.Now().UnixNano())
	if err := db.QueryRow(`INSERT INTO users (username, password) VALUES ($1, 'x') RETURNING id`, name).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetLanguage(ctx, uid, "es"); err != nil {
		t.Fatal(err)
	}
	var lang *string
	if err := db.QueryRow(`SELECT language FROM users WHERE id=$1`, uid).Scan(&lang); err != nil {
		t.Fatal(err)
	}
	if lang == nil || *lang != "es" {
		t.Fatalf("language = %v", lang)
	}
	if err := repo.SetLanguage(ctx, uid, ""); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT language FROM users WHERE id=$1`, uid).Scan(&lang); err != nil {
		t.Fatal(err)
	}
	if lang != nil {
		t.Fatalf("clearing left %v", lang)
	}
}
