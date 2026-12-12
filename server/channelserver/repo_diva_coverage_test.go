package channelserver

import (
	"testing"
	"time"
)

func TestCovE_DivaRepo_Points(t *testing.T) {
	db := SetupTestDB(t)
	repo := NewDivaRepository(db)
	uid := CreateTestUser(t, db, "covE_diva")
	c1 := CreateTestCharacter(t, db, uid, "covED1")
	c2 := CreateTestCharacter(t, db, uid, "covED2")

	if err := repo.InsertEvent(uint32(time.Now().Unix())); err != nil {
		t.Fatal(err)
	}
	events, err := repo.GetEvents()
	if err != nil || len(events) != 1 {
		t.Fatalf("GetEvents = %v,%v", events, err)
	}
	ev := events[0].ID

	if _, _, err := repo.GetPoints(c1, ev); err == nil {
		t.Error("GetPoints with no row: expected error")
	}
	if err := repo.AddPoints(c1, ev, 10, 2); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddPoints(c1, ev, 5, 1); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddPoints(c2, ev, 100, 50); err != nil {
		t.Fatal(err)
	}
	if qp, bp, err := repo.GetPoints(c1, ev); err != nil || qp != 15 || bp != 3 {
		t.Errorf("GetPoints c1 = %d,%d,%v; want 15,3", qp, bp, err)
	}
	if qp, bp, err := repo.GetTotalPoints(ev); err != nil || qp != 115 || bp != 53 {
		t.Errorf("GetTotalPoints = %d,%d,%v; want 115,53", qp, bp, err)
	}
	if qp, bp, err := repo.GetTotalPoints(ev + 1000); err != nil || qp != 0 || bp != 0 {
		t.Errorf("GetTotalPoints empty = %d,%d,%v", qp, bp, err)
	}
}

func TestCovE_DivaRepo_Beads(t *testing.T) {
	db := SetupTestDB(t)
	repo := NewDivaRepository(db)
	uid := CreateTestUser(t, db, "covE_bead")
	c1 := CreateTestCharacter(t, db, uid, "covEB1")
	c2 := CreateTestCharacter(t, db, uid, "covEB2")

	if _, err := db.Exec(`INSERT INTO diva_beads (type) VALUES (3), (1), (7)`); err != nil {
		t.Fatal(err)
	}
	beads, err := repo.GetBeads()
	if err != nil || len(beads) != 3 || beads[0] != 3 || beads[2] != 7 {
		t.Fatalf("GetBeads = %v,%v", beads, err)
	}

	if err := repo.AssignBead(c1, 1, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM diva_beads_assignment WHERE character_id=$1`, c1).Scan(&n); err != nil || n != 1 {
		t.Errorf("assignments = %d,%v", n, err)
	}

	for _, p := range []struct {
		cid uint32
		idx int
		pts int
	}{{c1, 0, 10}, {c1, 0, 5}, {c1, 2, 7}, {c2, 2, 100}} {
		if err := repo.AddBeadPoints(p.cid, p.idx, p.pts); err != nil {
			t.Fatal(err)
		}
	}
	m, err := repo.GetCharacterBeadPoints(c1)
	if err != nil || len(m) != 2 || m[0] != 15 || m[2] != 7 {
		t.Errorf("GetCharacterBeadPoints = %v,%v", m, err)
	}
	if total, err := repo.GetTotalBeadPoints(); err != nil || total != 122 {
		t.Errorf("GetTotalBeadPoints = %d,%v; want 122", total, err)
	}
	if top, err := repo.GetTopBeadPerDay(0); err != nil || top != 2 {
		t.Errorf("GetTopBeadPerDay(0) = %d,%v; want 2", top, err)
	}
	if top, err := repo.GetTopBeadPerDay(5); err != nil || top != 0 {
		t.Errorf("GetTopBeadPerDay(5) = %d,%v; want 0,nil", top, err)
	}

	if err := repo.CleanupBeads(); err != nil {
		t.Fatal(err)
	}
	if beads, _ := repo.GetBeads(); len(beads) != 0 {
		t.Errorf("beads after cleanup = %v", beads)
	}
	if total, _ := repo.GetTotalBeadPoints(); total != 0 {
		t.Errorf("bead points after cleanup = %d", total)
	}
	if m, _ := repo.GetCharacterBeadPoints(c1); len(m) != 0 {
		t.Errorf("char bead points after cleanup = %v", m)
	}
}

func TestCovE_DivaRepo_Prizes(t *testing.T) {
	db := SetupTestDB(t)
	repo := NewDivaRepository(db)

	if _, err := db.Exec(`INSERT INTO diva_prizes (type, points_req, item_type, item_id, quantity, gr, repeatable) VALUES
		('personal', 500, 7, 100, 1, false, false),
		('personal', 100, 7, 101, 2, true, false),
		('guild', 1000, 8, 200, 3, false, true)`); err != nil {
		t.Fatal(err)
	}
	personal, err := repo.GetPersonalPrizes()
	if err != nil || len(personal) != 2 {
		t.Fatalf("GetPersonalPrizes = %v,%v", personal, err)
	}
	if personal[0].PointsReq != 100 || personal[0].ItemID != 101 || personal[0].Quantity != 2 || !personal[0].GR || personal[0].Type != "personal" {
		t.Errorf("personal[0] = %+v", personal[0])
	}
	if personal[1].PointsReq != 500 {
		t.Errorf("prizes not ordered by points_req: %+v", personal)
	}
	guild, err := repo.GetGuildPrizes()
	if err != nil || len(guild) != 1 || !guild[0].Repeatable || guild[0].ItemType != 8 {
		t.Errorf("GetGuildPrizes = %+v,%v", guild, err)
	}
}

func TestCovE_DivaRepo_InterceptionPoints(t *testing.T) {
	db := SetupTestDB(t)
	repo := NewDivaRepository(db)
	uid := CreateTestUser(t, db, "covE_icpt")
	cid := CreateTestCharacter(t, db, uid, "covEI")
	CreateTestGuild(t, db, cid, "covEGuild")

	// Guild member with no points yet: empty map, no error.
	m, err := repo.GetCharacterInterceptionPoints(cid)
	if err != nil || m == nil || len(m) != 0 {
		t.Fatalf("GetCharacterInterceptionPoints = %v,%v; want empty map", m, err)
	}

	if err := repo.AddInterceptionPoints(cid, 58079, 10); err != nil {
		t.Fatalf("AddInterceptionPoints: %v", err)
	}
	if err := repo.AddInterceptionPoints(cid, 58079, 5); err != nil {
		t.Fatalf("AddInterceptionPoints (second): %v", err)
	}
	if err := repo.AddInterceptionPoints(cid, 58080, 3); err != nil {
		t.Fatalf("AddInterceptionPoints (other quest): %v", err)
	}
	m, err = repo.GetCharacterInterceptionPoints(cid)
	if err != nil || m["58079"] != 15 || m["58080"] != 3 {
		t.Errorf("GetCharacterInterceptionPoints after add = %v,%v; want 58079:15 58080:3", m, err)
	}

	// Character outside any guild: no row, empty map, no error.
	loner := CreateTestCharacter(t, db, uid, "covELoner")
	m, err = repo.GetCharacterInterceptionPoints(loner)
	if err != nil || len(m) != 0 {
		t.Errorf("GetCharacterInterceptionPoints(guildless) = %v,%v; want empty map", m, err)
	}
}
