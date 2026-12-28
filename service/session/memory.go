package session

import (
	"context"
	"sync"

	"github.com/gofrs/uuid"
)

type memoryStore struct {
	sessions map[string]*session
	sync.RWMutex
}

func NewMemoryService() *Service {
	return &Service{&memoryStore{sessions: map[string]*session{}}}
}

func (ms *memoryStore) GetSessionByToken(_ context.Context, token string) (Session, error) {
	if len(token) == 0 {
		return nil, ErrSessionNotFound
	}

	ms.RLock()
	defer ms.RUnlock()
	s, ok := ms.sessions[token]
	if !ok {
		return nil, ErrSessionNotFound
	}
	return s, nil
}

func (ms *memoryStore) GetSessionsByUserID(_ context.Context, userID uuid.UUID) ([]Session, error) {
	if userID == uuid.Nil {
		return []Session{}, nil
	}

	ms.RLock()
	defer ms.RUnlock()
	result := make([]Session, 0)
	for _, s := range ms.sessions {
		if s.UserID() == userID && s.Refreshable() {
			result = append(result, s)
		}
	}
	return result, nil
}

func (ms *memoryStore) RevokeSessionByToken(_ context.Context, token string) error {
	ms.Lock()
	delete(ms.sessions, token)
	ms.Unlock()
	return nil
}

func (ms *memoryStore) RevokeSessionByRefID(_ context.Context, refID uuid.UUID) error {
	if refID == uuid.Nil {
		return nil
	}
	ms.Lock()
	defer ms.Unlock()
	for k, s := range ms.sessions {
		if s.RefID() == refID {
			delete(ms.sessions, k)
			return nil
		}
	}
	return nil
}

func (ms *memoryStore) RevokeSessionsByUserID(_ context.Context, userID uuid.UUID) error {
	if userID == uuid.Nil {
		return nil
	}
	ms.Lock()
	defer ms.Unlock()
	for k, s := range ms.sessions {
		if s.UserID() == userID {
			delete(ms.sessions, k)
		}
	}
	return nil
}

func (ms *memoryStore) IssueSession(_ context.Context, userID uuid.UUID, data map[string]interface{}) (Session, error) {
	if data == nil {
		data = map[string]interface{}{}
	}
	s := newSession(nil, issue(userID), data)
	ms.Lock()
	ms.sessions[s.Token()] = s
	ms.Unlock()
	return s, nil
}
