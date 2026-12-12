package api

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
)

func TestCovD_CharacterRepoAgainstPostgres(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := NewAPICharacterRepository(db)
	uid := covDInsertUser(t, db, "covdchar")

	if _, err := repo.GetNewCharacter(ctx, uid); !isNotFound(err) {
		t.Fatalf("GetNewCharacter without one: %v", err)
	}
	c, err := repo.Create(ctx, uid, 1234)
	if err != nil || c.ID == 0 || c.LastLogin != 1234 {
		t.Fatalf("Create = %+v, %v", c, err)
	}
	var ub int
	if err := db.Get(&ub, `SELECT COUNT(*) FROM user_binary WHERE id=$1`, c.ID); err != nil || ub != 1 {
		t.Fatalf("user_binary rows = %d, %v", ub, err)
	}
	nc, err := repo.GetNewCharacter(ctx, uid)
	if err != nil || nc.ID != c.ID {
		t.Fatalf("GetNewCharacter = %+v, %v", nc, err)
	}
	if n, err := repo.CountForUser(ctx, uid); err != nil || n != 1 {
		t.Fatalf("CountForUser = %d, %v", n, err)
	}
	if isNew, err := repo.IsNew(c.ID); err != nil || !isNew {
		t.Fatalf("IsNew = %v, %v", isNew, err)
	}
	// New characters are hidden from the list until finished.
	if list, err := repo.GetForUser(ctx, uid); err != nil || len(list) != 0 {
		t.Fatalf("GetForUser with only a new character = %+v, %v", list, err)
	}
	if _, err := db.Exec(`UPDATE characters SET is_new_character=false, name='CovD', hr=7 WHERE id=$1`, c.ID); err != nil {
		t.Fatal(err)
	}
	list, err := repo.GetForUser(ctx, uid)
	if err != nil || len(list) != 1 || list[0].Name != "CovD" || list[0].HR != 7 {
		t.Fatalf("GetForUser = %+v, %v", list, err)
	}

	exp, err := repo.ExportSave(ctx, uid, c.ID)
	if err != nil || exp["name"] != "CovD" {
		t.Fatalf("ExportSave name = %v, %v", exp["name"], err)
	}
	if _, err := repo.ExportSave(ctx, uid+100000, c.ID); !isNotFound(err) {
		t.Fatalf("ExportSave foreign user: %v", err)
	}

	st, err := repo.ExportSaveState(ctx, uid, c.ID)
	if err != nil || st.SavedataHash != nil || st.ImportTokenActive {
		t.Fatalf("ExportSaveState fresh = %+v, %v", st, err)
	}
	if _, err := repo.ExportSaveState(ctx, uid+100000, c.ID); !isNotFound(err) {
		t.Fatalf("ExportSaveState foreign user: %v", err)
	}

	// Token lifecycle: grant, revoke, grant, import.
	if err := repo.GrantImportToken(ctx, c.ID, uid+100000, "tok", time.Now().Add(time.Hour)); err == nil {
		t.Fatal("GrantImportToken for another user succeeded")
	}
	if err := repo.GrantImportToken(ctx, c.ID, uid, "tok", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if st, _ := repo.ExportSaveState(ctx, uid, c.ID); !st.ImportTokenActive {
		t.Fatal("token not active after grant")
	}
	if err := repo.RevokeImportToken(ctx, c.ID, uid); err != nil {
		t.Fatal(err)
	}
	if st, _ := repo.ExportSaveState(ctx, uid, c.ID); st.ImportTokenActive {
		t.Fatal("token still active after revoke")
	}
	blobs := SaveBlobs{Savedata: []byte{1, 2, 3}, SavedataHash: []byte{9, 9}, Partner: []byte{4}}
	if err := repo.ImportSave(ctx, c.ID, uid, "tok", blobs); err == nil {
		t.Fatal("ImportSave with revoked token succeeded")
	}
	if err := repo.GrantImportToken(ctx, c.ID, uid, "tok2", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := repo.ImportSave(ctx, c.ID, uid, "wrong", blobs); err == nil {
		t.Fatal("ImportSave with wrong token succeeded")
	}
	if err := repo.ImportSave(ctx, c.ID, uid, "tok2", blobs); err != nil {
		t.Fatalf("ImportSave: %v", err)
	}
	var saved, partner []byte
	if err := db.QueryRow(`SELECT savedata, partner FROM characters WHERE id=$1`, c.ID).Scan(&saved, &partner); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(saved, blobs.Savedata) || !bytes.Equal(partner, blobs.Partner) {
		t.Fatalf("stored savedata=%v partner=%v", saved, partner)
	}
	st, _ = repo.ExportSaveState(ctx, uid, c.ID)
	if !bytes.Equal(st.SavedataHash, blobs.SavedataHash) || st.ImportTokenActive {
		t.Fatalf("state after import = %+v", st)
	}
	// The token is single-use.
	if err := repo.ImportSave(ctx, c.ID, uid, "tok2", blobs); err == nil {
		t.Fatal("token reused")
	}

	if err := repo.SoftDelete(c.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := repo.GetForUser(ctx, uid); len(list) != 0 {
		t.Fatalf("soft-deleted character listed: %+v", list)
	}
	if _, err := repo.ExportSaveState(ctx, uid, c.ID); !isNotFound(err) {
		t.Fatalf("ExportSaveState of deleted character: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM user_binary WHERE id=$1`, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.HardDelete(c.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := repo.CountForUser(ctx, uid); n != 0 {
		t.Fatalf("CountForUser after hard delete = %d", n)
	}
	if _, err := repo.IsNew(c.ID); !isNotFound(err) {
		t.Fatalf("IsNew after delete: %v", err)
	}
}

func TestCovD_CharacterRepoUnreachableDB(t *testing.T) {
	db, err := sqlx.Open("postgres", "host=127.0.0.1 port=1 user=x dbname=x sslmode=disable connect_timeout=1")
	if err != nil {
		t.Skip(err)
	}
	_ = db.Close()
	ctx := context.Background()
	repo := NewAPICharacterRepository(db)
	if _, err := repo.Create(ctx, 1, 0); err == nil {
		t.Error("Create succeeded")
	}
	if _, err := repo.GetForUser(ctx, 1); err == nil {
		t.Error("GetForUser succeeded")
	}
	if err := repo.GrantImportToken(ctx, 1, 1, "t", time.Now()); err == nil {
		t.Error("GrantImportToken succeeded")
	}
	if err := repo.ImportSave(ctx, 1, 1, "t", SaveBlobs{}); err == nil {
		t.Error("ImportSave succeeded")
	}
}
