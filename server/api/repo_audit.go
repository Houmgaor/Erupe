package api

import (
	"context"
	"time"

	"github.com/jmoiron/sqlx"
)

// AuditRow is one persistent operator-mutation record (#53 phase 3).
type AuditRow struct {
	ID        int64     `db:"id" json:"id"`
	CreatedAt time.Time `db:"created_at" json:"createdAt"`
	// ActorID is the account whose credential performed the action; nil when
	// the action has no account behind it.
	ActorID *uint32 `db:"actor_id" json:"actorId"`
	// KeyID is the API key used, nil for a session token or an internal action.
	KeyID  *int   `db:"key_id" json:"keyId"`
	Action string `db:"action" json:"action"`
	Target string `db:"target" json:"target"`
	Detail string `db:"detail" json:"detail"`
	Remote string `db:"remote" json:"remote"`
}

// AuditEntry is what a caller submits to AuditRepo.Record.
type AuditEntry struct {
	ActorID *uint32
	KeyID   *int
	Action  string
	Target  string
	Detail  string
	Remote  string
}

// AuditRepo persists operator mutations so the audit trail survives log
// rotation.
type AuditRepo interface {
	Record(ctx context.Context, e AuditEntry) error
	// ListAudit returns the most recent entries first, newest first, with an
	// optional actor filter (0 means any).
	ListAudit(ctx context.Context, limit int, actorID uint32) ([]AuditRow, error)
}

// auditRepository is the PostgreSQL implementation of AuditRepo.
type auditRepository struct {
	db *sqlx.DB
}

// NewAuditRepository creates a new audit repository.
func NewAuditRepository(db *sqlx.DB) AuditRepo {
	return &auditRepository{db: db}
}

func (r *auditRepository) Record(ctx context.Context, e AuditEntry) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO admin_audit (actor_id, key_id, action, target, detail, remote)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		e.ActorID, e.KeyID, e.Action, e.Target, e.Detail, e.Remote)
	return err
}

func (r *auditRepository) ListAudit(ctx context.Context, limit int, actorID uint32) ([]AuditRow, error) {
	rows := []AuditRow{}
	err := r.db.SelectContext(ctx, &rows, `
		SELECT id, created_at, actor_id, key_id, action, target, detail, remote
		  FROM admin_audit
		 WHERE ($1::int = 0 OR actor_id = $1::int)
		 ORDER BY id DESC
		 LIMIT $2`, actorID, limit)
	return rows, err
}
