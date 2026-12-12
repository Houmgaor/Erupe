package api

import (
	"context"
	"database/sql"
	"sort"
	"sync"
	"time"
)

// mockAPIKeyRepo is an in-memory APIKeyRepo.
type mockAPIKeyRepo struct {
	mu     sync.Mutex
	keys   map[int]APIKeyRow
	hashes map[string]int // token hash -> key id
	nextID int
	// touches records the ids passed to TouchAPIKey.
	touches  []int
	failWith error
}

func newMockAPIKeyRepo() *mockAPIKeyRepo {
	return &mockAPIKeyRepo{keys: map[int]APIKeyRow{}, hashes: map[string]int{}, nextID: 1}
}

func (m *mockAPIKeyRepo) CreateAPIKey(_ context.Context, userID uint32, name, tokenHash, prefix, scopes string, expires *time.Time) (APIKeyRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failWith != nil {
		return APIKeyRow{}, m.failWith
	}
	row := APIKeyRow{
		ID:        m.nextID,
		UserID:    userID,
		Name:      name,
		Prefix:    prefix,
		Scopes:    scopes,
		CreatedAt: time.Now(),
		ExpiresAt: expires,
	}
	m.nextID++
	m.keys[row.ID] = row
	m.hashes[tokenHash] = row.ID
	return row, nil
}

func (m *mockAPIKeyRepo) ListAPIKeys(_ context.Context, userID uint32) ([]APIKeyRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failWith != nil {
		return nil, m.failWith
	}
	out := []APIKeyRow{}
	for _, k := range m.keys {
		if k.UserID == userID {
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *mockAPIKeyRepo) DeleteAPIKey(_ context.Context, userID uint32, keyID int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failWith != nil {
		return false, m.failWith
	}
	k, ok := m.keys[keyID]
	if !ok || k.UserID != userID {
		return false, nil
	}
	delete(m.keys, keyID)
	for h, id := range m.hashes {
		if id == keyID {
			delete(m.hashes, h)
		}
	}
	return true, nil
}

func (m *mockAPIKeyRepo) GetAPIKeyByHash(_ context.Context, tokenHash string) (APIKeyOwner, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failWith != nil {
		return APIKeyOwner{}, m.failWith
	}
	id, ok := m.hashes[tokenHash]
	if !ok {
		return APIKeyOwner{}, sql.ErrNoRows
	}
	row := m.keys[id]
	return APIKeyOwner{KeyID: row.ID, UserID: row.UserID, Scopes: parseScopes(row.Scopes), Expires: row.ExpiresAt}, nil
}

func (m *mockAPIKeyRepo) TouchAPIKey(_ context.Context, keyID int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.touches = append(m.touches, keyID)
	if row, ok := m.keys[keyID]; ok {
		now := time.Now()
		row.LastUsedAt = &now
		m.keys[keyID] = row
	}
	return nil
}

// mockAuditRepo is an in-memory AuditRepo.
type mockAuditRepo struct {
	mu      sync.Mutex
	entries []AuditRow
	nextID  int64
}

func (m *mockAuditRepo) Record(_ context.Context, e AuditEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	m.entries = append(m.entries, AuditRow{
		ID:        m.nextID,
		CreatedAt: time.Now(),
		ActorID:   e.ActorID,
		KeyID:     e.KeyID,
		Action:    e.Action,
		Target:    e.Target,
		Detail:    e.Detail,
		Remote:    e.Remote,
	})
	return nil
}

func (m *mockAuditRepo) ListAudit(_ context.Context, limit int, actorID uint32) ([]AuditRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []AuditRow{}
	for i := len(m.entries) - 1; i >= 0; i-- {
		e := m.entries[i]
		if actorID != 0 && (e.ActorID == nil || *e.ActorID != actorID) {
			continue
		}
		out = append(out, e)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}
