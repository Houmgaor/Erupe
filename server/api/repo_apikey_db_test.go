package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"erupe-ce/server/migrations"

	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"go.uber.org/zap"
)

// openTestDB connects to the database used by the migrations and channelserver
// tests and applies the full schema. It skips when no database is reachable,
// like the rest of the suite.
//
// It deliberately does NOT delete rows: `go test ./...` runs packages in
// parallel processes against this one database, and the channelserver tests
// migrate a schema (including users) under the feet of whoever runs with them.
// Each test snapshots the rows it needs and restores them on cleanup instead.
func openTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	host := envOr("TEST_DB_HOST", "localhost")
	port := envOr("TEST_DB_PORT", "5433")
	user := envOr("TEST_DB_USER", "test")
	password := envOr("TEST_DB_PASSWORD", "test")
	name := envOr("TEST_DB_NAME", "erupe_test")

	db, err := sqlx.Open("postgres", fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		host, port, user, password, name))
	if err != nil {
		t.Skipf("test database unavailable: %v", err)
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		t.Skipf("test database unavailable: %v", err)
	}
	logger := zap.NewNop()
	if _, err := migrations.Migrate(db, logger); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// snapshotTable records every row of a table (as text) so the test can put
// the database back as it found it, whoever else is sharing it.
func snapshotTable(t *testing.T, db *sqlx.DB, table string) func() {
	t.Helper()
	var cols []string
	if err := db.Select(&cols, `SELECT column_name FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = $1 ORDER BY ordinal_position`, table); err != nil {
		t.Fatalf("columns of %s: %v", table, err)
	}
	if len(cols) == 0 {
		t.Fatalf("table %s not found", table)
	}
	selectList := `"` + strings.Join(cols, `", "`) + `"`
	var rows [][]string
	q := fmt.Sprintf("SELECT %s FROM %s", "to_jsonb(x)::text", table)
	rows, err := queryStringRows(db, fmt.Sprintf("SELECT %s FROM (SELECT %s FROM %s) x", "row_to_json(x)::text", selectList, table))
	if err != nil {
		t.Fatalf("snapshot %s: %v", table, err)
	}
	_ = q
	return func() {
		if _, err := db.Exec("DELETE FROM " + table); err != nil {
			t.Logf("restore %s: delete: %v", table, err)
			return
		}
		for _, r := range rows {
			var obj map[string]interface{}
			if err := json.Unmarshal([]byte(r[0]), &obj); err != nil {
				t.Logf("restore %s: decode: %v", table, err)
				continue
			}
			names := make([]string, 0, len(cols))
			args := make([]interface{}, 0, len(cols))
			ph := make([]string, 0, len(cols))
			for _, c := range cols {
				if _, ok := obj[c]; !ok {
					continue
				}
				names = append(names, `"`+c+`"`)
				args = append(args, obj[c])
				ph = append(ph, fmt.Sprintf("$%d", len(args)))
			}
			ins := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)",
				table, strings.Join(names, ", "), strings.Join(ph, ", "))
			if _, err := db.Exec(ins, args...); err != nil {
				t.Logf("restore %s: %v", table, err)
			}
		}
	}
}

// queryStringRows runs a query returning one text column per row.
func queryStringRows(db *sqlx.DB, q string) ([][]string, error) {
	rows, err := db.Query(q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out [][]string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, []string{s})
	}
	return out, rows.Err()
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func insertUser(t *testing.T, db *sqlx.DB, name string, op bool) uint32 {
	t.Helper()
	var id uint32
	err := db.Get(&id,
		`INSERT INTO users (username, password, op) VALUES ($1, '', $2) RETURNING id`, name, op)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	return id
}

func TestAPIKeyRepoRoundTrip(t *testing.T) {
	db := openTestDB(t)
	defer snapshotTable(t, db, "api_keys")()
	defer snapshotTable(t, db, "admin_audit")()
	defer snapshotTable(t, db, "users")()
	repo := NewAPIKeyRepository(db)
	ctx := context.Background()
	uid := insertUser(t, db, "apikey-rt-op", true)
	other := insertUser(t, db, "apikey-rt-other", true)

	expires := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	row, err := repo.CreateAPIKey(ctx, uid, "ci", "hash-one", "erupe_abc…", "admin:users,read:players", &expires)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if row.ID == 0 || row.UserID != uid || row.ExpiresAt == nil || !row.ExpiresAt.Equal(expires) {
		t.Fatalf("unexpected row: %+v", row)
	}
	if _, err := repo.CreateAPIKey(ctx, uid, "noexpiry", "hash-two", "erupe_def…", "read:players", nil); err != nil {
		t.Fatalf("create without expiry: %v", err)
	}

	// The hash must be unique: a duplicate insert fails rather than shadowing.
	if _, err := repo.CreateAPIKey(ctx, uid, "dup", "hash-one", "erupe_dup…", "read:players", nil); err == nil {
		t.Error("duplicate token hash was accepted")
	}

	list, err := repo.ListAPIKeys(ctx, uid)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %v, %d rows", err, len(list))
	}
	if list[0].Prefix != "erupe_abc…" || list[1].ExpiresAt != nil {
		t.Errorf("list rows unexpected: %+v", list)
	}
	if otherList, _ := repo.ListAPIKeys(ctx, other); len(otherList) != 0 {
		t.Errorf("another user sees %d keys", len(otherList))
	}

	owner, err := repo.GetAPIKeyByHash(ctx, "hash-one")
	if err != nil {
		t.Fatalf("get by hash: %v", err)
	}
	if owner.UserID != uid || owner.KeyID != row.ID {
		t.Errorf("owner = %+v", owner)
	}
	if len(owner.Scopes) != 2 || owner.Scopes[0] != "admin:users" {
		t.Errorf("scopes = %v, want parsed list", owner.Scopes)
	}
	if _, err := repo.GetAPIKeyByHash(ctx, "nope"); err == nil {
		t.Error("unknown hash should not resolve")
	}

	if err := repo.TouchAPIKey(ctx, row.ID); err != nil {
		t.Fatalf("touch: %v", err)
	}
	list, _ = repo.ListAPIKeys(ctx, uid)
	if list[0].LastUsedAt == nil {
		t.Error("last_used_at was not recorded")
	}

	// Another user cannot delete the key; the owner can.
	if ok, err := repo.DeleteAPIKey(ctx, other, row.ID); err != nil || ok {
		t.Errorf("foreign delete: ok=%v err=%v", ok, err)
	}
	if ok, err := repo.DeleteAPIKey(ctx, uid, row.ID); err != nil || !ok {
		t.Errorf("owner delete: ok=%v err=%v", ok, err)
	}
	if _, err := repo.GetAPIKeyByHash(ctx, "hash-one"); err == nil {
		t.Error("deleted key still resolves")
	}
}

func TestAPIKeyRepoCascadesOnUserDelete(t *testing.T) {
	db := openTestDB(t)
	defer snapshotTable(t, db, "api_keys")()
	defer snapshotTable(t, db, "users")()
	repo := NewAPIKeyRepository(db)
	ctx := context.Background()
	uid := insertUser(t, db, "apikey-cascade", true)

	if _, err := repo.CreateAPIKey(ctx, uid, "k", "cascade-hash", "erupe_x…", "read:players", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM users WHERE id = $1`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetAPIKeyByHash(ctx, "cascade-hash"); err == nil {
		t.Error("key survived its owner's deletion")
	}
}

func TestAuditRepoRecordAndList(t *testing.T) {
	db := openTestDB(t)
	defer snapshotTable(t, db, "admin_audit")()
	defer snapshotTable(t, db, "api_keys")()
	defer snapshotTable(t, db, "users")()
	repo := NewAuditRepository(db)
	keys := NewAPIKeyRepository(db)
	ctx := context.Background()
	uid := insertUser(t, db, "audit-op", true)
	other := insertUser(t, db, "audit-other", true)

	key, err := keys.CreateAPIKey(ctx, uid, "cli", "audit-hash", "erupe_a…", "admin:users", nil)
	if err != nil {
		t.Fatal(err)
	}

	uidCopy, keyCopy := uid, key.ID
	if err := repo.Record(ctx, AuditEntry{ActorID: &uidCopy, KeyID: &keyCopy, Action: "ban", Target: "user=2", Detail: "expires=none", Remote: "10.0.0.1"}); err != nil {
		t.Fatalf("record: %v", err)
	}
	if err := repo.Record(ctx, AuditEntry{ActorID: &other, Action: "start event", Target: "type=festa"}); err != nil {
		t.Fatalf("record without key: %v", err)
	}

	all, err := repo.ListAudit(ctx, 50, 0)
	if err != nil || len(all) != 2 {
		t.Fatalf("list: %v, %d rows", err, len(all))
	}
	if all[0].Action != "start event" {
		t.Errorf("newest first expected, got %q", all[0].Action)
	}
	if all[1].KeyID == nil || *all[1].KeyID != key.ID || all[1].Remote != "10.0.0.1" {
		t.Errorf("key/remote not stored: %+v", all[1])
	}

	mine, err := repo.ListAudit(ctx, 50, uid)
	if err != nil || len(mine) != 1 || mine[0].Action != "ban" {
		t.Errorf("actor filter: %v, %+v", err, mine)
	}
	if limited, _ := repo.ListAudit(ctx, 1, 0); len(limited) != 1 {
		t.Errorf("limit ignored: %d rows", len(limited))
	}

	// Revoking the key keeps its history but clears key_id (ON DELETE SET NULL).
	if _, err := keys.DeleteAPIKey(ctx, uid, key.ID); err != nil {
		t.Fatal(err)
	}
	after, _ := repo.ListAudit(ctx, 50, uid)
	if len(after) != 1 {
		t.Fatalf("audit row lost with the key")
	}
	if after[0].KeyID != nil {
		t.Errorf("key_id = %v, want NULL after revocation", *after[0].KeyID)
	}
}
