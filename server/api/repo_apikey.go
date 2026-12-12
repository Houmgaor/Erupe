package api

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
)

// APIKeyRow is the operator-facing view of a api_keys row. It never carries
// the token itself: only the hash (never shown) and the short prefix.
type APIKeyRow struct {
	ID         int        `db:"id" json:"id"`
	UserID     uint32     `db:"user_id" json:"userId"`
	Name       string     `db:"name" json:"name"`
	Prefix     string     `db:"prefix" json:"prefix"`
	Scopes     string     `db:"scopes" json:"scopes"`
	CreatedAt  time.Time  `db:"created_at" json:"createdAt"`
	LastUsedAt *time.Time `db:"last_used_at" json:"lastUsedAt"`
	ExpiresAt  *time.Time `db:"expires_at" json:"expiresAt"`
}

// APIKeyOwner is the part of a key's authentication result the request needs:
// who owns it, which key it is (for the audit trail), and what it may do.
type APIKeyOwner struct {
	KeyID   int
	UserID  uint32
	Scopes  []string
	Expires *time.Time
}

// APIKeyRepo is the data access for scoped operator API keys (#53 phase 2.1).
type APIKeyRepo interface {
	// CreateAPIKey stores a key and returns the created row.
	CreateAPIKey(ctx context.Context, userID uint32, name, tokenHash, prefix, scopes string, expires *time.Time) (APIKeyRow, error)
	ListAPIKeys(ctx context.Context, userID uint32) ([]APIKeyRow, error)
	// DeleteAPIKey removes a key owned by userID. It reports false when no
	// such key belongs to that user, so a caller cannot delete another
	// operator's key by guessing an id.
	DeleteAPIKey(ctx context.Context, userID uint32, keyID int) (bool, error)
	// GetAPIKeyByHash resolves a key for authentication. It returns the key
	// even when it is expired, so the caller can refuse it with a precise
	// message; sql.ErrNoRows when the hash is unknown.
	GetAPIKeyByHash(ctx context.Context, tokenHash string) (APIKeyOwner, error)
	// TouchAPIKey records that a key was used. Best effort.
	TouchAPIKey(ctx context.Context, keyID int) error
}

// apiKeyRepository is the PostgreSQL implementation of APIKeyRepo.
type apiKeyRepository struct {
	db *sqlx.DB
}

// NewAPIKeyRepository creates a new API key repository.
func NewAPIKeyRepository(db *sqlx.DB) APIKeyRepo {
	return &apiKeyRepository{db: db}
}

func (r *apiKeyRepository) CreateAPIKey(ctx context.Context, userID uint32, name, tokenHash, prefix, scopes string, expires *time.Time) (APIKeyRow, error) {
	var row APIKeyRow
	err := r.db.GetContext(ctx, &row, `
		INSERT INTO api_keys (user_id, name, token_hash, prefix, scopes, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, user_id, name, prefix, scopes, created_at, last_used_at, expires_at`,
		userID, name, tokenHash, prefix, scopes, expires)
	return row, err
}

func (r *apiKeyRepository) ListAPIKeys(ctx context.Context, userID uint32) ([]APIKeyRow, error) {
	rows := []APIKeyRow{}
	err := r.db.SelectContext(ctx, &rows, `
		SELECT id, user_id, name, prefix, scopes, created_at, last_used_at, expires_at
		  FROM api_keys
		 WHERE user_id = $1
		 ORDER BY id`, userID)
	return rows, err
}

func (r *apiKeyRepository) DeleteAPIKey(ctx context.Context, userID uint32, keyID int) (bool, error) {
	res, err := r.db.ExecContext(ctx, `DELETE FROM api_keys WHERE id = $1 AND user_id = $2`, keyID, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r *apiKeyRepository) GetAPIKeyByHash(ctx context.Context, tokenHash string) (APIKeyOwner, error) {
	var row struct {
		ID        int        `db:"id"`
		UserID    uint32     `db:"user_id"`
		Scopes    string     `db:"scopes"`
		ExpiresAt *time.Time `db:"expires_at"`
	}
	err := r.db.GetContext(ctx, &row, `
		SELECT id, user_id, scopes, expires_at FROM api_keys WHERE token_hash = $1`, tokenHash)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return APIKeyOwner{}, sql.ErrNoRows
		}
		return APIKeyOwner{}, err
	}
	return APIKeyOwner{KeyID: row.ID, UserID: row.UserID, Scopes: parseScopes(row.Scopes), Expires: row.ExpiresAt}, nil
}

func (r *apiKeyRepository) TouchAPIKey(ctx context.Context, keyID int) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE api_keys SET last_used_at = now() WHERE id = $1`, keyID)
	return err
}
