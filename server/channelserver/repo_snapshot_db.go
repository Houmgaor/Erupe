package channelserver

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

// ErrSnapshotNotFound is returned when a snapshot id does not belong to the
// requested character (or no longer exists).
var ErrSnapshotNotFound = errors.New("savedata snapshot not found")

// SavedataSnapshotRepository is the PostgreSQL implementation of
// SavedataSnapshotRepo (#77).
type SavedataSnapshotRepository struct {
	db *sqlx.DB
}

// NewSavedataSnapshotRepository creates a new SavedataSnapshotRepository.
func NewSavedataSnapshotRepository(db *sqlx.DB) *SavedataSnapshotRepository {
	return &SavedataSnapshotRepository{db: db}
}

// The snapshot columns copied from the live rows. They are listed once so the
// insert, the restore and the listing cannot drift apart.
const savedataSnapshotColumns = `savedata, savedata_hash, hr, gr, is_female,
	weapon_type, weapon_id, house_tier, house_data, bookshelf, gallery, tore, garden`

// insertSnapshotTx copies the character's current saved data into a new
// snapshot, inside an existing transaction. The character fields come from
// characters; the house fields come from user_binary, which a left join keeps
// optional because old characters may never have had a row there.
func insertSnapshotTx(tx *sqlx.Tx, charID uint32, now time.Time) error {
	_, err := tx.Exec(`
		INSERT INTO savedata_snapshots (char_id, taken_at, `+savedataSnapshotColumns+`)
		SELECT c.id, $2, c.savedata, c.savedata_hash, c.hr, c.gr, c.is_female,
		       c.weapon_type, c.weapon_id,
		       u.house_tier, u.house_data, u.bookshelf, u.gallery, u.tore, u.garden
		FROM characters c
		LEFT JOIN user_binary u ON u.id = c.id
		WHERE c.id = $1 AND c.savedata IS NOT NULL
	`, charID, now)
	if err != nil {
		return fmt.Errorf("insert snapshot: %w", err)
	}
	return nil
}

// pruneTx deletes snapshots beyond the policy's count and age limits. The
// newest snapshot is always kept, even when the age limit alone would delete
// everything: an empty history for a character that has never logged in for
// months would silently remove the only copy an operator could fall back on.
func pruneTx(tx *sqlx.Tx, charID uint32, policy SavedataSnapshotPolicy, now time.Time) (int64, error) {
	var removed int64

	if policy.MaxPerChar > 0 {
		res, err := tx.Exec(`
			DELETE FROM savedata_snapshots
			WHERE char_id = $1 AND id NOT IN (
				SELECT id FROM savedata_snapshots
				WHERE char_id = $1
				ORDER BY taken_at DESC, id DESC
				LIMIT $2
			)`, charID, policy.MaxPerChar)
		if err != nil {
			return 0, fmt.Errorf("prune snapshots by count: %w", err)
		}
		n, _ := res.RowsAffected()
		removed += n
	}

	if policy.MaxAge > 0 {
		res, err := tx.Exec(`
			DELETE FROM savedata_snapshots
			WHERE char_id = $1 AND taken_at < $2
			  AND id <> (SELECT id FROM savedata_snapshots
			             WHERE char_id = $1
			             ORDER BY taken_at DESC, id DESC LIMIT 1)`,
			charID, now.Add(-policy.MaxAge))
		if err != nil {
			return 0, fmt.Errorf("prune snapshots by age: %w", err)
		}
		n, _ := res.RowsAffected()
		removed += n
	}

	return removed, nil
}

// snapshotDueTx reports whether a new snapshot should be taken now: none
// exists yet, or the newest is at least policy.Interval old.
func snapshotDueTx(tx *sqlx.Tx, charID uint32, policy SavedataSnapshotPolicy, now time.Time) (bool, error) {
	var newest sql.NullTime
	err := tx.QueryRow(`SELECT MAX(taken_at) FROM savedata_snapshots WHERE char_id = $1`, charID).Scan(&newest)
	if err != nil {
		return false, fmt.Errorf("query newest snapshot: %w", err)
	}
	if !newest.Valid {
		return true, nil
	}
	return policy.Interval <= 0 || !newest.Time.Add(policy.Interval).After(now), nil
}

// CaptureSnapshotIfDue implements SavedataSnapshotRepo.
func (r *SavedataSnapshotRepository) CaptureSnapshotIfDue(charID uint32, policy SavedataSnapshotPolicy, now time.Time) (bool, error) {
	tx, err := r.db.Beginx()
	if err != nil {
		return false, fmt.Errorf("begin snapshot tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback is a no-op after commit

	due, err := snapshotDueTx(tx, charID, policy, now)
	if err != nil || !due {
		return false, err
	}
	if err := insertSnapshotTx(tx, charID, now); err != nil {
		return false, err
	}
	if _, err := pruneTx(tx, charID, policy, now); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit snapshot tx: %w", err)
	}
	return true, nil
}

// ListSnapshots implements SavedataSnapshotRepo.
func (r *SavedataSnapshotRepository) ListSnapshots(charID uint32) ([]SavedataSnapshot, error) {
	rows, err := r.db.Query(`
		SELECT id, char_id, taken_at, savedata_hash, hr, gr, is_female,
		       weapon_type, weapon_id, octet_length(savedata),
		       house_data IS NOT NULL
		FROM savedata_snapshots
		WHERE char_id = $1
		ORDER BY taken_at DESC, id DESC`, charID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // rows.Close error is non-actionable here

	list := make([]SavedataSnapshot, 0)
	for rows.Next() {
		var s SavedataSnapshot
		if err := rows.Scan(&s.ID, &s.CharID, &s.TakenAt, &s.Hash, &s.HR, &s.GR,
			&s.IsFemale, &s.WeaponType, &s.WeaponID, &s.Size, &s.HasHouse); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

// GetSnapshot implements SavedataSnapshotRepo.
func (r *SavedataSnapshotRepository) GetSnapshot(charID uint32, id int64) (SavedataSnapshot, error) {
	var s SavedataSnapshot
	err := r.db.QueryRow(`
		SELECT id, char_id, taken_at, `+savedataSnapshotColumns+`, octet_length(savedata),
		       house_data IS NOT NULL
		FROM savedata_snapshots
		WHERE id = $1 AND char_id = $2`, id, charID).
		Scan(&s.ID, &s.CharID, &s.TakenAt, &s.Save, &s.Hash, &s.HR, &s.GR,
			&s.IsFemale, &s.WeaponType, &s.WeaponID,
			&s.HouseTier, &s.HouseData, &s.Bookshelf, &s.Gallery, &s.Tore, &s.Garden,
			&s.Size, &s.HasHouse)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrSnapshotNotFound
	}
	return s, err
}

// RestoreSnapshot implements SavedataSnapshotRepo. The replaced state is
// captured first, in the same transaction, so undoing a mistaken restore is
// one more restore rather than a lost character.
//
// user_binary is only touched when the character has a row: an UPDATE
// matching nothing silently loses the restore, and an INSERT would need to
// guess the other columns the house depends on.
func (r *SavedataSnapshotRepository) RestoreSnapshot(charID uint32, id int64, policy SavedataSnapshotPolicy, now time.Time) error {
	tx, err := r.db.Beginx()
	if err != nil {
		return fmt.Errorf("begin restore tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback is a no-op after commit

	var snap SavedataSnapshot
	err = tx.QueryRow(`
		SELECT id, char_id, taken_at, `+savedataSnapshotColumns+`
		FROM savedata_snapshots
		WHERE id = $1 AND char_id = $2 FOR UPDATE`, id, charID).
		Scan(&snap.ID, &snap.CharID, &snap.TakenAt, &snap.Save, &snap.Hash, &snap.HR, &snap.GR,
			&snap.IsFemale, &snap.WeaponType, &snap.WeaponID,
			&snap.HouseTier, &snap.HouseData, &snap.Bookshelf, &snap.Gallery, &snap.Tore, &snap.Garden)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSnapshotNotFound
	}
	if err != nil {
		return fmt.Errorf("load snapshot: %w", err)
	}

	// Capture what is about to be replaced. Failure aborts the restore: a
	// restore that cannot be undone is not what the operator asked for.
	if err := insertSnapshotTx(tx, charID, now); err != nil {
		return err
	}

	res, err := tx.Exec(`
		UPDATE characters
		SET savedata = $2, savedata_hash = $3, hr = $4, gr = $5,
		    is_female = $6, weapon_type = $7, weapon_id = $8
		WHERE id = $1`,
		charID, snap.Save, snap.Hash, snap.HR, snap.GR,
		snap.IsFemale, snap.WeaponType, snap.WeaponID)
	if err != nil {
		return fmt.Errorf("restore character save: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrCharacterNotFound
	}

	var hasUserBinary bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM user_binary WHERE id = $1)`, charID).
		Scan(&hasUserBinary); err != nil {
		return fmt.Errorf("check user_binary: %w", err)
	}
	if hasUserBinary {
		if _, err := tx.Exec(`
			UPDATE user_binary
			SET house_tier = $2, house_data = $3, bookshelf = $4,
			    gallery = $5, tore = $6, garden = $7
			WHERE id = $1`,
			charID, snap.HouseTier, snap.HouseData, snap.Bookshelf,
			snap.Gallery, snap.Tore, snap.Garden); err != nil {
			return fmt.Errorf("restore house data: %w", err)
		}
	}

	if _, err := pruneTx(tx, charID, policy, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit restore tx: %w", err)
	}
	return nil
}

// PruneSnapshots implements SavedataSnapshotRepo.
func (r *SavedataSnapshotRepository) PruneSnapshots(charID uint32, policy SavedataSnapshotPolicy, now time.Time) (int64, error) {
	tx, err := r.db.Beginx()
	if err != nil {
		return 0, fmt.Errorf("begin prune tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback is a no-op after commit

	removed, err := pruneTx(tx, charID, policy, now)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit prune tx: %w", err)
	}
	return removed, nil
}
