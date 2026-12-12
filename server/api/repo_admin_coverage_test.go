package api

import (
	"context"
	"fmt"
	"testing"
	"time"

	"erupe-ce/server/channelserver"

	"github.com/jmoiron/sqlx"
)

// covDInsertUser creates a uniquely named user and removes it (with its bans
// and characters) when the test ends.
func covDInsertUser(t *testing.T, db *sqlx.DB, prefix string) uint32 {
	t.Helper()
	var id uint32
	name := fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	if err := db.QueryRow(`INSERT INTO users (username, password, rights) VALUES ($1, 'x', 12) RETURNING id`, name).Scan(&id); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM user_binary WHERE id IN (SELECT id FROM characters WHERE user_id=$1)`, id)
		_, _ = db.Exec(`DELETE FROM characters WHERE user_id=$1`, id)
		_, _ = db.Exec(`DELETE FROM bans WHERE user_id=$1`, id)
		_, _ = db.Exec(`DELETE FROM users WHERE id=$1`, id)
	})
	return id
}

func TestCovD_AdminRepoUsersAgainstPostgres(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := NewAPIAdminRepository(db)
	uid := covDInsertUser(t, db, "covdadm")

	if op, err := repo.IsOp(ctx, uid); err != nil || op {
		t.Fatalf("IsOp fresh user = %v, %v", op, err)
	}
	if _, err := repo.IsOp(ctx, 0); !isNotFound(err) {
		t.Fatalf("IsOp unknown user: %v", err)
	}
	if err := repo.SetOp(ctx, uid, true); err != nil {
		t.Fatal(err)
	}
	if op, _ := repo.IsOp(ctx, uid); !op {
		t.Fatal("SetOp not applied")
	}
	if err := repo.SetRights(ctx, uid, 62); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetPasswordHash(ctx, uid, "newhash"); err != nil {
		t.Fatal(err)
	}
	var pw string
	if err := db.Get(&pw, `SELECT password FROM users WHERE id=$1`, uid); err != nil || pw != "newhash" {
		t.Fatalf("password = %q, %v", pw, err)
	}
	if err := repo.SetRights(ctx, 0, 1); !isNotFound(err) {
		t.Fatalf("SetRights unknown user: %v", err)
	}
	if err := repo.SetPasswordHash(ctx, 0, "h"); !isNotFound(err) {
		t.Fatalf("SetPasswordHash unknown user: %v", err)
	}

	u, err := repo.GetUser(ctx, uid)
	if err != nil || u.ID != uid || u.Rights != 62 || !u.Op || u.Banned {
		t.Fatalf("GetUser = %+v, %v", u, err)
	}
	if _, err := repo.GetUser(ctx, 0); !isNotFound(err) {
		t.Fatalf("GetUser unknown: %v", err)
	}
	rows, err := repo.SearchUsers(ctx, u.Username, 10)
	if err != nil || len(rows) != 1 || rows[0].ID != uid {
		t.Fatalf("SearchUsers = %+v, %v", rows, err)
	}
	if rows, err := repo.SearchUsers(ctx, "", 1); err != nil || len(rows) != 1 {
		t.Fatalf("SearchUsers empty query limit 1 = %d rows, %v", len(rows), err)
	}

	// Temporary ban, then upgraded to permanent, then lifted.
	exp := time.Now().Add(time.Hour)
	if err := repo.Ban(ctx, uid, &exp); err != nil {
		t.Fatal(err)
	}
	if u, _ := repo.GetUser(ctx, uid); !u.Banned || u.BanExpires == nil {
		t.Fatalf("temp ban: %+v", u)
	}
	if err := repo.Ban(ctx, uid, nil); err != nil {
		t.Fatal(err)
	}
	if u, _ := repo.GetUser(ctx, uid); !u.Banned || u.BanExpires != nil {
		t.Fatalf("perm ban: %+v", u)
	}
	// An expired ban is not reported as banned.
	past := time.Now().Add(-time.Hour)
	if err := repo.Ban(ctx, uid, &past); err != nil {
		t.Fatal(err)
	}
	if u, _ := repo.GetUser(ctx, uid); u.Banned {
		t.Fatalf("expired ban still active: %+v", u)
	}
	if err := repo.Unban(ctx, uid); err != nil {
		t.Fatal(err)
	}
	var bans int
	if err := db.Get(&bans, `SELECT COUNT(*) FROM bans WHERE user_id=$1`, uid); err != nil || bans != 0 {
		t.Fatalf("bans after unban = %d, %v", bans, err)
	}
}

func TestCovD_AdminRepoNoticesAgainstPostgres(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := NewAPIAdminRepository(db)

	live, err := repo.CreateNotice(ctx, "covd live", nil)
	if err != nil || live.ID == 0 || live.Body != "covd live" || live.ExpiresAt != nil {
		t.Fatalf("CreateNotice = %+v, %v", live, err)
	}
	past := time.Now().Add(-time.Hour)
	old, err := repo.CreateNotice(ctx, "covd old", &past)
	if err != nil || old.ExpiresAt == nil {
		t.Fatalf("CreateNotice expired = %+v, %v", old, err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`DELETE FROM notices WHERE id IN ($1, $2)`, live.ID, old.ID) })

	has := func(rows []NoticeRow, id int) bool {
		for _, r := range rows {
			if r.ID == id {
				return true
			}
		}
		return false
	}
	active, err := repo.ListNotices(ctx, true)
	if err != nil || !has(active, live.ID) || has(active, old.ID) {
		t.Fatalf("active notices = %+v, %v", active, err)
	}
	all, err := repo.ListNotices(ctx, false)
	if err != nil || !has(all, live.ID) || !has(all, old.ID) {
		t.Fatalf("all notices = %+v, %v", all, err)
	}
	if err := repo.DeleteNotice(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteNotice(ctx, old.ID); !isNotFound(err) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestCovD_AdminRepoDistributionsAgainstPostgres(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := NewAPIAdminRepository(db)

	item, qty := 482, 3
	minHR := 10
	sel := true
	deadline := time.Now().Add(24 * time.Hour).Truncate(time.Second)
	d := DistributionRow{
		Type: 1, Deadline: &deadline, TimesAcceptable: 2, MinHR: &minHR, Selection: &sel,
		EventName:   channelserver.NewLocalizedPlain("CovD gift"),
		Description: channelserver.NewLocalizedPlain("desc"),
	}
	id, err := repo.CreateDistribution(ctx, d, []DistributionItemRow{
		{ItemType: 7, ItemID: &item, Quantity: &qty},
		{ItemType: 10, Quantity: &qty},
	})
	if err != nil || id == 0 {
		t.Fatalf("CreateDistribution = %d, %v", id, err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM distribution_items WHERE distribution_id=$1`, id)
		_, _ = db.Exec(`DELETE FROM distribution WHERE id=$1`, id)
	})

	list, err := repo.ListDistributions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got *DistributionRow
	for i := range list {
		if list[i].ID == id {
			got = &list[i]
		}
	}
	if got == nil || got.TimesAcceptable != 2 || got.MinHR == nil || *got.MinHR != 10 ||
		got.Selection == nil || !*got.Selection || got.Deadline == nil {
		t.Fatalf("listed distribution = %+v", got)
	}
	items, err := repo.GetDistributionItems(ctx, id)
	if err != nil || len(items) != 2 || items[0].ItemID == nil || *items[0].ItemID != 482 || items[1].ItemID != nil {
		t.Fatalf("items = %+v, %v", items, err)
	}
	if items, err := repo.GetDistributionItems(ctx, -1); err != nil || len(items) != 0 {
		t.Fatalf("items of unknown distribution = %+v, %v", items, err)
	}
	if err := repo.DeleteDistribution(ctx, id); err != nil {
		t.Fatal(err)
	}
	if items, _ := repo.GetDistributionItems(ctx, id); len(items) != 0 {
		t.Fatalf("items survived delete: %+v", items)
	}
	if err := repo.DeleteDistribution(ctx, id); !isNotFound(err) {
		t.Fatalf("second delete: %v", err)
	}

	// A failing item insert rolls the whole distribution back.
	before, _ := repo.ListDistributions(ctx)
	huge := 1 << 40
	if _, err := repo.CreateDistribution(ctx, d, []DistributionItemRow{{ItemType: 7, Quantity: &huge}}); err == nil {
		t.Fatal("out-of-range quantity accepted")
	}
	after, _ := repo.ListDistributions(ctx)
	if len(after) != len(before) {
		t.Fatalf("rolled-back distribution persisted: %d -> %d", len(before), len(after))
	}
}

func TestCovD_AdminRepoEventsAgainstPostgres(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := NewAPIAdminRepository(db)
	restore := snapshotTable(t, db, "events")
	t.Cleanup(restore)

	start := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	ev, err := repo.ReplaceEvent(ctx, "vs", start)
	if err != nil || ev.EventType != "vs" || !ev.StartTime.Equal(start) {
		t.Fatalf("ReplaceEvent = %+v, %v", ev, err)
	}
	ev2, err := repo.ReplaceEvent(ctx, "vs", start.Add(time.Hour))
	if err != nil || ev2.ID == ev.ID {
		t.Fatalf("second ReplaceEvent = %+v, %v", ev2, err)
	}
	evs, err := repo.ListEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range evs {
		if e.EventType == "vs" {
			n++
			if e.ID != ev2.ID {
				t.Fatalf("stale vs row %+v", e)
			}
		}
	}
	if n != 1 {
		t.Fatalf("vs rows = %d", n)
	}
	if _, err := repo.ReplaceEvent(ctx, "bogus", start); err == nil {
		t.Fatal("ReplaceEvent accepted an unknown enum value")
	}
	if removed, err := repo.DeleteEvents(ctx, "vs"); err != nil || removed != 1 {
		t.Fatalf("DeleteEvents = %d, %v", removed, err)
	}
	if removed, err := repo.DeleteEvents(ctx, "vs"); err != nil || removed != 0 {
		t.Fatalf("DeleteEvents again = %d, %v", removed, err)
	}
	if _, err := repo.DeleteEvents(ctx, "bogus"); err == nil {
		t.Fatal("DeleteEvents accepted an unknown enum value")
	}
}

func TestCovD_AdminRepoClosedDB(t *testing.T) {
	db := openTestDB(t)
	closed, err := sqlx.Open("postgres", "host=127.0.0.1 port=1 user=x dbname=x sslmode=disable connect_timeout=1")
	if err != nil {
		t.Skip(err)
	}
	_ = closed.Close()
	_ = db
	ctx := context.Background()
	repo := NewAPIAdminRepository(closed)
	if err := repo.SetOp(ctx, 1, true); err == nil {
		t.Error("SetOp on closed db succeeded")
	}
	if err := repo.DeleteNotice(ctx, 1); err == nil {
		t.Error("DeleteNotice on closed db succeeded")
	}
	if _, err := repo.CreateDistribution(ctx, DistributionRow{}, nil); err == nil {
		t.Error("CreateDistribution on closed db succeeded")
	}
	if err := repo.DeleteDistribution(ctx, 1); err == nil {
		t.Error("DeleteDistribution on closed db succeeded")
	}
	if _, err := repo.ReplaceEvent(ctx, "vs", time.Now()); err == nil {
		t.Error("ReplaceEvent on closed db succeeded")
	}
	if _, err := repo.DeleteEvents(ctx, "vs"); err == nil {
		t.Error("DeleteEvents on closed db succeeded")
	}
}
