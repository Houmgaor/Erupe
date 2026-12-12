package signserver

import (
	"database/sql"
	"errors"
	"testing"
)

func TestCovE_SignSessionRepo(t *testing.T) {
	db := covESetupDB(t)
	repo := NewSignSessionRepository(db)
	uid := covECreateUser(t, db, "covE_sess")

	tid, err := repo.RegisterUID(uid, "covEtokenUID0001")
	if err != nil || tid == 0 {
		t.Fatalf("RegisterUID = %d,%v", tid, err)
	}
	ptid, err := repo.RegisterPSN("covE_psn_id", "covEtokenPSN0001")
	if err != nil || ptid == 0 || ptid == tid {
		t.Fatalf("RegisterPSN = %d,%v", ptid, err)
	}
	if ok, err := repo.Validate("covEtokenUID0001", tid); err != nil || !ok {
		t.Errorf("Validate(tok, tid) = %v,%v; want true", ok, err)
	}
	if ok, err := repo.Validate("covEtokenUID0001", ptid); err != nil || ok {
		t.Errorf("Validate(tok, wrong id) = %v,%v; want false", ok, err)
	}
	if psn, err := repo.GetPSNIDByToken("covEtokenPSN0001"); err != nil || psn != "covE_psn_id" {
		t.Errorf("GetPSNIDByToken = %q,%v", psn, err)
	}
	if _, err := repo.GetPSNIDByToken("missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("GetPSNIDByToken missing err = %v", err)
	}
	// tokenID == 0 means "match by token only".
	if ok, err := repo.Validate("covEtokenUID0001", 0); err != nil || !ok {
		t.Errorf("Validate(tok, 0) = %v,%v; want true", ok, err)
	}
	if ok, err := repo.Validate("missing", 0); err != nil || ok {
		t.Errorf("Validate(missing, 0) = %v,%v; want false", ok, err)
	}
}
