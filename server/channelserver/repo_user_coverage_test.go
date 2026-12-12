package channelserver

import (
	"bytes"
	"database/sql"
	"errors"
	"testing"
)

func covESetupUserRepo(t *testing.T) (*UserRepository, uint32) {
	t.Helper()
	db := SetupTestDB(t)
	uid := CreateTestUser(t, db, "covE_user")
	return NewUserRepository(db), uid
}

func TestCovE_UserRepo_GachaCurrencies(t *testing.T) {
	repo, uid := covESetupUserRepo(t)

	fp, prem, trial, err := repo.GetGachaPoints(uid)
	if err != nil || fp != 0 || prem != 0 || trial != 0 {
		t.Fatalf("GetGachaPoints initial = %d,%d,%d,%v; want zeros", fp, prem, trial, err)
	}
	if bal, err := repo.AdjustFrontierPointsCredit(uid, 100); err != nil || bal != 100 {
		t.Fatalf("AdjustFrontierPointsCredit on NULL = %d,%v; want 100", bal, err)
	}
	if bal, err := repo.AdjustFrontierPointsDeduct(uid, 30); err != nil || bal != 70 {
		t.Fatalf("AdjustFrontierPointsDeduct = %d,%v; want 70", bal, err)
	}
	if err := repo.AddFrontierPoints(uid, 10); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeductFrontierPoints(uid, 5); err != nil {
		t.Fatal(err)
	}

	// gacha_premium / gacha_trial start NULL: seed them so arithmetic works.
	if _, err := repo.db.Exec(`UPDATE users SET gacha_premium=0, gacha_trial=0 WHERE id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddPremiumCoins(uid, 50); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeductPremiumCoins(uid, 20); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddTrialCoins(uid, 40); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeductTrialCoins(uid, 15); err != nil {
		t.Fatal(err)
	}
	if tc, err := repo.GetTrialCoins(uid); err != nil || tc != 25 {
		t.Fatalf("GetTrialCoins = %d,%v; want 25", tc, err)
	}

	// Frontier points from a gacha entry definition.
	if _, err := repo.db.Exec(`INSERT INTO gacha_entries (gacha_id, entry_type, frontier_points) VALUES (7, 2, 12)`); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddFrontierPointsFromGacha(uid, 7, 2); err != nil {
		t.Fatal(err)
	}

	fp, prem, trial, err = repo.GetGachaPoints(uid)
	if err != nil {
		t.Fatal(err)
	}
	if fp != 87 || prem != 30 || trial != 25 {
		t.Errorf("GetGachaPoints = fp %d prem %d trial %d; want 87, 30, 25", fp, prem, trial)
	}
}

func TestCovE_UserRepo_RightsOpTimer(t *testing.T) {
	repo, uid := covESetupUserRepo(t)

	if r, err := repo.GetRights(uid); err != nil || r != 0 {
		t.Fatalf("GetRights = %d,%v; want 0", r, err)
	}
	if err := repo.SetRights(uid, 0x1E); err != nil {
		t.Fatal(err)
	}
	if r, _ := repo.GetRights(uid); r != 0x1E {
		t.Errorf("GetRights after set = %#x", r)
	}

	// op is NULL by default -> scan error.
	if _, err := repo.IsOp(uid); err == nil {
		t.Error("IsOp with NULL op: expected scan error")
	}
	if _, err := repo.db.Exec(`UPDATE users SET op=true WHERE id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	if op, err := repo.IsOp(uid); err != nil || !op {
		t.Errorf("IsOp = %v,%v; want true", op, err)
	}

	if tm, err := repo.GetTimer(uid); err != nil || tm {
		t.Fatalf("GetTimer default = %v,%v; want false", tm, err)
	}
	if err := repo.SetTimer(uid, true); err != nil {
		t.Fatal(err)
	}
	if tm, _ := repo.GetTimer(uid); !tm {
		t.Error("GetTimer after SetTimer(true) = false")
	}

	if err := repo.SetLastCharacter(uid, 4242); err != nil {
		t.Fatal(err)
	}
	var last uint32
	if err := repo.db.QueryRow(`SELECT last_character FROM users WHERE id=$1`, uid).Scan(&last); err != nil || last != 4242 {
		t.Errorf("last_character = %d,%v; want 4242", last, err)
	}
}

func TestCovE_UserRepo_Language(t *testing.T) {
	repo, uid := covESetupUserRepo(t)
	cid := CreateTestCharacter(t, repo.db, uid, "covELang")

	if l, err := repo.GetLanguage(uid); err != nil || l != "" {
		t.Fatalf("GetLanguage unset = %q,%v", l, err)
	}
	if l, err := repo.GetLanguageForChar(cid); err != nil || l != "" {
		t.Fatalf("GetLanguageForChar unset = %q,%v", l, err)
	}
	if err := repo.SetLanguage(uid, "fr"); err != nil {
		t.Fatal(err)
	}
	if l, _ := repo.GetLanguage(uid); l != "fr" {
		t.Errorf("GetLanguage = %q; want fr", l)
	}
	if l, _ := repo.GetLanguageForChar(cid); l != "fr" {
		t.Errorf("GetLanguageForChar = %q; want fr", l)
	}
	if err := repo.SetLanguage(uid, ""); err != nil {
		t.Fatal(err)
	}
	if l, _ := repo.GetLanguage(uid); l != "" {
		t.Errorf("GetLanguage after clear = %q", l)
	}
	// Unknown character -> no row -> empty, no error.
	if l, err := repo.GetLanguageForChar(999999); err != nil || l != "" {
		t.Errorf("GetLanguageForChar unknown = %q,%v", l, err)
	}
	// Unknown user -> ErrNoRows surfaces.
	if _, err := repo.GetLanguage(999999); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("GetLanguage unknown err = %v; want ErrNoRows", err)
	}
}

func TestCovE_UserRepo_PSNDiscordItemBox(t *testing.T) {
	repo, uid := covESetupUserRepo(t)
	cid := CreateTestCharacter(t, repo.db, uid, "covEChar")

	if n, err := repo.CountByPSNID("covE_psn"); err != nil || n != 0 {
		t.Fatalf("CountByPSNID = %d,%v", n, err)
	}
	if err := repo.SetPSNID(uid, "covE_psn"); err != nil {
		t.Fatal(err)
	}
	if n, _ := repo.CountByPSNID("covE_psn"); n != 1 {
		t.Errorf("CountByPSNID after set = %d; want 1", n)
	}

	if err := repo.SetDiscordToken(uid, "tok123"); err != nil {
		t.Fatal(err)
	}
	if tok, err := repo.GetDiscordToken(uid); err != nil || tok != "tok123" {
		t.Errorf("GetDiscordToken = %q,%v", tok, err)
	}
	if id, err := repo.LinkDiscord("disc-1", "tok123"); err != nil || id != "disc-1" {
		t.Errorf("LinkDiscord = %q,%v", id, err)
	}
	if _, err := repo.LinkDiscord("disc-2", "nope"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("LinkDiscord bad token err = %v; want ErrNoRows", err)
	}
	if err := repo.SetPasswordByDiscordID("disc-1", []byte("newhash")); err != nil {
		t.Fatal(err)
	}
	var pw string
	if err := repo.db.QueryRow(`SELECT password FROM users WHERE id=$1`, uid).Scan(&pw); err != nil || pw != "newhash" {
		t.Errorf("password = %q,%v", pw, err)
	}

	if data, err := repo.GetItemBox(uid); err != nil || data != nil {
		t.Errorf("GetItemBox empty = %v,%v", data, err)
	}
	if data, err := repo.GetItemBox(999999); err != nil || data != nil {
		t.Errorf("GetItemBox missing user = %v,%v; want nil,nil", data, err)
	}
	if err := repo.SetItemBox(uid, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if data, _ := repo.GetItemBox(uid); !bytes.Equal(data, []byte{1, 2, 3}) {
		t.Errorf("GetItemBox = %v", data)
	}

	gotUID, name, err := repo.GetByIDAndUsername(cid)
	if err != nil || gotUID != uid || name != "covE_user" {
		t.Errorf("GetByIDAndUsername = %d,%q,%v", gotUID, name, err)
	}
}
