package message

import (
	"errors"
	"sync"
	"time"

	"github.com/gofrs/uuid"
)

const (
	nonceTTL  = 5 * time.Minute
	maxNonces = 10_000
)

var (
	ErrDuplicateNonce = errors.New("this nonce is duplicated")
	ErrNonceCapacity  = errors.New("too many pending messages with nonce")
)

type nonceKey struct {
	userID uuid.UUID
	nonce  string
}

type completedNonce struct {
	key       nonceKey
	expiresAt time.Time
}

// NonceManager は処理中と投稿済みの nonce を送信者ごとに管理する。
type NonceManager struct {
	mu        sync.Mutex
	used      map[nonceKey]struct{}
	completed []completedNonce // 投稿完了順。処理中の nonce は期限切れや追い出しの対象外。
}

func NewNonceManager() *NonceManager {
	return &NonceManager{used: make(map[nonceKey]struct{})}
}

// Do は nonce を予約してから投稿し、失敗した場合は予約を取り消す。
func (m *NonceManager) Do(userID uuid.UUID, nonce string, post func() error) error {
	if nonce == "" {
		return post()
	}

	key := nonceKey{userID, nonce}
	if err := m.reserve(key); err != nil {
		return err
	}

	success := false
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if success {
			m.completed = append(m.completed, completedNonce{key, time.Now().Add(nonceTTL)})
		} else {
			delete(m.used, key)
		}
	}()

	err := post()
	success = err == nil
	return err
}

func (m *NonceManager) reserve(key nonceKey) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	for len(m.completed) > 0 && !now.Before(m.completed[0].expiresAt) {
		m.removeOldest()
	}
	if _, ok := m.used[key]; ok {
		return ErrDuplicateNonce
	}
	if len(m.used) >= maxNonces {
		if len(m.completed) == 0 {
			return ErrNonceCapacity
		}
		m.removeOldest()
	}
	m.used[key] = struct{}{}
	return nil
}

func (m *NonceManager) removeOldest() {
	delete(m.used, m.completed[0].key)
	m.completed[0] = completedNonce{}
	m.completed = m.completed[1:]
}
