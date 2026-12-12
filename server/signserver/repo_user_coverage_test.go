package signserver

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"erupe-ce/server/migrations"

	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"go.uber.org/zap"
)

var (
	covEDBOnce   sync.Once
	covEDB       *sqlx.DB
	covEDBFailed bool
)

func covEEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// covESetupDB connects to the test database (TEST_DB_* env vars), applies the
// schema once per test binary, then truncates all tables. Skips when the
// database is not reachable.
func covESetupDB(t *testing.T) *sqlx.DB {
	t.Helper()
	covEDBOnce.Do(func() {
		connStr := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
			covEEnv("TEST_DB_HOST", "localhost"), covEEnv("TEST_DB_PORT", "5433"),
			covEEnv("TEST_DB_USER", "test"), covEEnv("TEST_DB_PASSWORD", "test"),
			covEEnv("TEST_DB_NAME", "erupe_test"))
		db, err := sqlx.Open("postgres", connStr)
		if err != nil {
			covEDBFailed = true
			return
		}
		if err := db.Ping(); err != nil {
			_ = db.Close()
			covEDBFailed = true
			return
		}
		if _, err := db.Exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
			t.Logf("warning: failed to clean database: %v", err)
		}
		if _, err := migrations.Migrate(db, zap.NewNop()); err != nil {
			_ = db.Close()
			covEDBFailed = true
			t.Logf("migrations failed: %v", err)
			return
		}
		covEDB = db
	})
	if covEDBFailed || covEDB == nil {
		t.Skip("Test database not available")
		return nil
	}
	var tables []string
	if err := covEDB.Select(&tables, "SELECT tablename FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'schema_version'"); err != nil {
		t.Fatalf("list tables: %v", err)
	}
	if len(tables) > 0 {
		if _, err := covEDB.Exec("TRUNCATE " + strings.Join(tables, ", ") + " RESTART IDENTITY CASCADE"); err != nil {
			t.Fatalf("truncate: %v", err)
		}
	}
	return covEDB
}

func covECreateUser(t *testing.T, db *sqlx.DB, username string) uint32 {
	t.Helper()
	var id uint32
	if err := db.QueryRow(`INSERT INTO users (username, password, rights) VALUES ($1, 'hash', 0) RETURNING id`, username).Scan(&id); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return id
}

func TestCovE_SignUserRepo_CredentialsAndRegister(t *testing.T) {
	db := covESetupDB(t)
	repo := NewSignUserRepository(db)

	if _, _, err := repo.GetCredentials("covE_nobody"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetCredentials unknown err = %v", err)
	}
	expiry := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	uid, err := repo.Register("covE_reg", "pwhash", expiry)
	if err != nil || uid == 0 {
		t.Fatalf("Register = %d,%v", uid, err)
	}
	gotUID, hash, err := repo.GetCredentials("covE_reg")
	if err != nil || gotUID != uid || hash != "pwhash" {
		t.Errorf("GetCredentials = %d,%q,%v", gotUID, hash, err)
	}
	if exp, err := repo.GetReturnExpiry(uid); err != nil || !exp.Equal(expiry) {
		t.Errorf("GetReturnExpiry = %v,%v; want %v", exp, err, expiry)
	}
	newExp := expiry.Add(24 * time.Hour)
	if err := repo.UpdateReturnExpiry(uid, newExp); err != nil {
		t.Fatal(err)
	}
	if exp, _ := repo.GetReturnExpiry(uid); !exp.Equal(newExp) {
		t.Errorf("GetReturnExpiry after update = %v", exp)
	}
	// Rights default to 12 for a registered user.
	if r, err := repo.GetRights(uid); err != nil || r != 12 {
		t.Errorf("GetRights = %d,%v; want 12", r, err)
	}
	if lc, err := repo.GetLastCharacter(uid); err != nil || lc != 0 {
		t.Errorf("GetLastCharacter = %d,%v", lc, err)
	}
	// last_login NULL -> COALESCE to now().
	if ll, err := repo.GetLastLogin(uid); err != nil || time.Since(ll) > time.Minute {
		t.Errorf("GetLastLogin NULL = %v,%v", ll, err)
	}
	login := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := repo.UpdateLastLogin(uid, login); err != nil {
		t.Fatal(err)
	}
	if ll, _ := repo.GetLastLogin(uid); !ll.Equal(login) {
		t.Errorf("GetLastLogin = %v; want %v", ll, login)
	}
	// Duplicate username violates unique constraint.
	if _, err := repo.Register("covE_reg", "x", expiry); err == nil {
		t.Error("Register duplicate username: expected error")
	}
}

func TestCovE_SignUserRepo_Bans(t *testing.T) {
	db := covESetupDB(t)
	repo := NewSignUserRepository(db)
	perm := covECreateUser(t, db, "covE_perm")
	temp := covECreateUser(t, db, "covE_temp")
	old := covECreateUser(t, db, "covE_old")

	if _, err := db.Exec(`INSERT INTO bans (user_id, expires) VALUES ($1, NULL), ($2, now() + interval '1 day'), ($3, now() - interval '1 day')`, perm, temp, old); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		uid            uint32
		wantPerm, want int
	}{{perm, 1, 0}, {temp, 0, 1}, {old, 0, 0}}
	for _, c := range cases {
		p, err := repo.CountPermanentBans(c.uid)
		if err != nil || p != c.wantPerm {
			t.Errorf("CountPermanentBans(%d) = %d,%v; want %d", c.uid, p, err, c.wantPerm)
		}
		a, err := repo.CountActiveBans(c.uid)
		if err != nil || a != c.want {
			t.Errorf("CountActiveBans(%d) = %d,%v; want %d", c.uid, a, err, c.want)
		}
	}
}

func TestCovE_SignUserRepo_PlatformIDs(t *testing.T) {
	db := covESetupDB(t)
	repo := NewSignUserRepository(db)
	uid := covECreateUser(t, db, "covE_psn")

	if _, err := repo.GetByWiiUKey("covEkey"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("GetByWiiUKey unknown err = %v", err)
	}
	if _, err := db.Exec(`UPDATE users SET wiiu_key='covEkey' WHERE id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.GetByWiiUKey("covEkey"); err != nil || got != uid {
		t.Errorf("GetByWiiUKey = %d,%v", got, err)
	}

	if p, err := repo.GetPSNIDForUsername("covE_psn"); err != nil || p != "" {
		t.Errorf("GetPSNIDForUsername NULL = %q,%v", p, err)
	}
	// psn_id NULL -> scanning into string fails.
	if _, err := repo.GetPSNIDForUser(uid); err == nil {
		t.Error("GetPSNIDForUser NULL: expected scan error")
	}
	if n, err := repo.CountByPSNID("covE_P"); err != nil || n != 0 {
		t.Errorf("CountByPSNID = %d,%v", n, err)
	}
	if err := repo.SetPSNID("covE_psn", "covE_P"); err != nil {
		t.Fatal(err)
	}
	if n, _ := repo.CountByPSNID("covE_P"); n != 1 {
		t.Errorf("CountByPSNID after set = %d", n)
	}
	if got, err := repo.GetByPSNID("covE_P"); err != nil || got != uid {
		t.Errorf("GetByPSNID = %d,%v", got, err)
	}
	if p, _ := repo.GetPSNIDForUsername("covE_psn"); p != "covE_P" {
		t.Errorf("GetPSNIDForUsername = %q", p)
	}
	if p, err := repo.GetPSNIDForUser(uid); err != nil || p != "covE_P" {
		t.Errorf("GetPSNIDForUser = %q,%v", p, err)
	}
}

func TestCovE_SignNoticeRepo_ActiveNotices(t *testing.T) {
	db := covESetupDB(t)
	if _, err := db.Exec(`INSERT INTO notices (body, expires_at) VALUES
		('covE_forever', NULL), ('covE_expired', now() - interval '1 hour'), ('covE_future', now() + interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	got, err := NewSignNoticeRepository(db).ActiveNotices()
	if err != nil || len(got) != 2 || got[0] != "covE_forever" || got[1] != "covE_future" {
		t.Errorf("ActiveNotices = %v,%v", got, err)
	}
}
