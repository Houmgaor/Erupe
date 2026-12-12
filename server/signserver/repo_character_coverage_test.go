package signserver

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"testing"

	"github.com/jmoiron/sqlx"
)

func covECreateChar(t *testing.T, db *sqlx.DB, uid uint32, name string, isNew bool) uint32 {
	t.Helper()
	var id uint32
	err := db.QueryRow(`INSERT INTO characters (user_id, is_female, is_new_character, name, unk_desc_string, hr, gr, weapon_type, last_login)
		VALUES ($1, true, $2, $3, 'desc', 7, 3, 11, 1234) RETURNING id`, uid, isNew, name).Scan(&id)
	if err != nil {
		t.Fatalf("create character: %v", err)
	}
	return id
}

func TestCovE_SignCharRepo_CreateAndList(t *testing.T) {
	db := covESetupDB(t)
	repo := NewSignCharacterRepository(db)
	uid := covECreateUser(t, db, "covE_chars")

	if n, err := repo.CountNewCharacters(uid); err != nil || n != 0 {
		t.Fatalf("CountNewCharacters = %d,%v", n, err)
	}
	if chars, err := repo.GetForUser(uid); err != nil || len(chars) != 0 || chars == nil {
		t.Fatalf("GetForUser empty = %v,%v; want non-nil empty", chars, err)
	}
	if err := repo.CreateCharacter(uid, 999); err != nil {
		t.Fatal(err)
	}
	if n, _ := repo.CountNewCharacters(uid); n != 1 {
		t.Errorf("CountNewCharacters after create = %d", n)
	}
	old := covECreateChar(t, db, uid, "covEOld", false)

	chars, err := repo.GetForUser(uid)
	if err != nil || len(chars) != 2 {
		t.Fatalf("GetForUser = %v,%v", chars, err)
	}
	if !chars[0].IsNewCharacter || chars[0].LastLogin != 999 || chars[0].Name != "" {
		t.Errorf("created char = %+v", chars[0])
	}
	if c := chars[1]; c.ID != old || !c.IsFemale || c.HR != 7 || c.GR != 3 || c.WeaponType != 11 || c.UnkDescString != "desc" {
		t.Errorf("existing char = %+v", c)
	}
	// user_binary row is created alongside the character.
	var ub int
	if err := db.QueryRow(`SELECT count(*) FROM user_binary WHERE id=$1`, chars[0].ID).Scan(&ub); err != nil || ub != 1 {
		t.Errorf("user_binary rows = %d,%v", ub, err)
	}

	if isNew, err := repo.IsNewCharacter(int(chars[0].ID)); err != nil || !isNew {
		t.Errorf("IsNewCharacter(new) = %v,%v", isNew, err)
	}
	if isNew, err := repo.IsNewCharacter(int(old)); err != nil || isNew {
		t.Errorf("IsNewCharacter(old) = %v,%v", isNew, err)
	}
	if _, err := repo.IsNewCharacter(999999); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("IsNewCharacter(missing) err = %v", err)
	}

	// Creating for a non-existent user fails on the FK.
	if err := repo.CreateCharacter(999999, 1); err == nil {
		t.Error("CreateCharacter for unknown user: expected error")
	}
}

func TestCovE_SignCharRepo_Delete(t *testing.T) {
	db := covESetupDB(t)
	repo := NewSignCharacterRepository(db)
	uid := covECreateUser(t, db, "covE_del")
	hard := covECreateChar(t, db, uid, "covEHard", true)
	soft := covECreateChar(t, db, uid, "covESoft", false)

	if err := repo.HardDelete(int(hard)); err != nil {
		t.Fatal(err)
	}
	if err := repo.SoftDelete(int(soft)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM characters WHERE id=$1`, hard).Scan(&n); err != nil || n != 0 {
		t.Errorf("hard-deleted rows = %d,%v", n, err)
	}
	var deleted bool
	if err := db.QueryRow(`SELECT deleted FROM characters WHERE id=$1`, soft).Scan(&deleted); err != nil || !deleted {
		t.Errorf("soft-deleted flag = %v,%v", deleted, err)
	}
	if chars, _ := repo.GetForUser(uid); len(chars) != 0 {
		t.Errorf("GetForUser after deletes = %v", chars)
	}
}

func TestCovE_SignCharRepo_Friends(t *testing.T) {
	db := covESetupDB(t)
	repo := NewSignCharacterRepository(db)
	uid := covECreateUser(t, db, "covE_fr")
	me := covECreateChar(t, db, uid, "covEMe", false)
	f1 := covECreateChar(t, db, uid, "covEF1", false)
	f2 := covECreateChar(t, db, uid, "covEF2", false)

	if _, err := repo.GetFriends(999999); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("GetFriends(missing) err = %v", err)
	}
	if fr, err := repo.GetFriends(me); err != nil || fr != nil {
		t.Errorf("GetFriends empty CSV = %v,%v", fr, err)
	}
	if _, err := db.Exec(`UPDATE characters SET friends=' , ,' WHERE id=$1`, me); err != nil {
		t.Fatal(err)
	}
	if fr, err := repo.GetFriends(me); err != nil || fr != nil {
		t.Errorf("GetFriends blank entries = %v,%v", fr, err)
	}
	if _, err := db.Exec(`UPDATE characters SET friends=$1 WHERE id=$2`, fmt.Sprintf("%d, %d,", f1, f2), me); err != nil {
		t.Fatal(err)
	}
	fr, err := repo.GetFriends(me)
	if err != nil || len(fr) != 2 {
		t.Fatalf("GetFriends = %v,%v", fr, err)
	}
	sort.Slice(fr, func(i, j int) bool { return fr[i].ID < fr[j].ID })
	if fr[0].ID != f1 || fr[0].Name != "covEF1" || fr[1].ID != f2 || fr[1].Name != "covEF2" {
		t.Errorf("friends = %+v", fr)
	}
	// Non-numeric IDs make the int[] cast fail.
	if _, err := db.Exec(`UPDATE characters SET friends='abc' WHERE id=$1`, me); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetFriends(me); err == nil {
		t.Error("GetFriends with non-numeric CSV: expected error")
	}
}

func TestCovE_SignCharRepo_Guildmates(t *testing.T) {
	db := covESetupDB(t)
	repo := NewSignCharacterRepository(db)
	uid := covECreateUser(t, db, "covE_gm")
	leader := covECreateChar(t, db, uid, "covELeader", false)
	mate := covECreateChar(t, db, uid, "covEMate", false)
	loner := covECreateChar(t, db, uid, "covELoner", false)

	var gid int
	if err := db.QueryRow(`INSERT INTO guilds (name, leader_id) VALUES ('covEGuild', $1) RETURNING id`, leader).Scan(&gid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO guild_characters (guild_id, character_id) VALUES ($1, $2), ($1, $3)`, gid, leader, mate); err != nil {
		t.Fatal(err)
	}

	if gm, err := repo.GetGuildmates(loner); err != nil || gm != nil {
		t.Errorf("GetGuildmates(no guild) = %v,%v", gm, err)
	}
	gm, err := repo.GetGuildmates(leader)
	if err != nil || len(gm) != 1 || gm[0].ID != mate || gm[0].Name != "covEMate" {
		t.Errorf("GetGuildmates(leader) = %+v,%v", gm, err)
	}
}
