package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/testutils"
)

type testRepository struct {
	Repository
	record                        *model.SessionRecord
	readErr, deleteErr, createErr error
}

func (r *testRepository) GetByToken(_ context.Context, token string) (*model.SessionRecord, error) {
	if r.readErr != nil {
		return nil, r.readErr
	}
	if r.record == nil || r.record.Token != token {
		return nil, repository.ErrNotFound
	}
	return r.record, nil
}

func (r *testRepository) DeleteByToken(_ context.Context, token string) error {
	if r.deleteErr != nil {
		return r.deleteErr
	}
	if r.record != nil && r.record.Token == token {
		r.record = nil
	}
	return nil
}

func (r *testRepository) Create(_ context.Context, record *model.SessionRecord) error {
	if r.createErr != nil {
		return r.createErr
	}
	r.record = record
	return nil
}

func (r *testRepository) UpdateData(_ context.Context, token string, data []byte) error {
	if r.record.Token != token {
		return repository.ErrNotFound
	}
	r.record.Data = data
	return nil
}

func TestSessionDataAndRevocation(t *testing.T) {
	ctx := t.Context()
	repo := &testRepository{}
	s := NewService(repo, &testutils.TransactionManager{})
	issued, err := s.IssueSession(ctx, uuid.Must(uuid.NewV7()), map[string]any{"old": true})
	require.NoError(t, err)
	require.Len(t, issued.Token(), 50)
	require.NoError(t, issued.Set(ctx, "key", map[string]any{"nested": "value"}))
	require.NoError(t, issued.Delete(ctx, "old"))

	cached, err := s.GetSessionByToken(ctx, issued.Token())
	require.NoError(t, err)
	require.Equal(t, issued.RefID(), cached.RefID())
	value, err := cached.Get(ctx, "key")
	require.NoError(t, err)
	require.Equal(t, map[string]any{"nested": "value"}, value)
	value, err = cached.Get(ctx, "old")
	require.NoError(t, err)
	require.Nil(t, value)

	repo.deleteErr = errors.New("delete failed")
	require.ErrorIs(t, s.RevokeSessionByToken(ctx, issued.Token()), repo.deleteErr)
	current, err := s.GetSessionByToken(ctx, issued.Token())
	require.NoError(t, err)
	require.Same(t, cached, current)
	repo.deleteErr = nil
	require.NoError(t, s.RevokeSessionByToken(ctx, issued.Token()))
	_, err = s.GetSessionByToken(ctx, issued.Token())
	require.ErrorIs(t, err, ErrSessionNotFound)
}

func TestResumeSessionErrors(t *testing.T) {
	ctx := t.Context()
	repo := &testRepository{record: issue(uuid.Nil)}
	repo.record.Created = time.Now().Add(-15 * 24 * time.Hour)
	repo.record.SetData(map[string]any{})
	token := repo.record.Token
	s := NewService(repo, &testutils.TransactionManager{})
	repo.readErr = errors.New("read failed")
	_, _, err := s.ResumeSession(ctx, token)
	require.ErrorIs(t, err, repo.readErr)
	require.NotNil(t, repo.record)

	repo.readErr = nil
	repo.deleteErr = errors.New("delete failed")
	_, _, err = s.ResumeSession(ctx, token)
	require.ErrorIs(t, err, repo.deleteErr)
	require.Equal(t, token, repo.record.Token)

	repo.deleteErr = nil
	repo.createErr = errors.New("create failed")
	current, renewed, err := s.ResumeSession(ctx, token)
	require.ErrorIs(t, err, repo.createErr)
	require.Nil(t, current)
	require.False(t, renewed)
	require.Nil(t, repo.record)
	_, err = s.GetSessionByToken(ctx, token)
	require.ErrorIs(t, err, ErrSessionNotFound)
}
func (r *testRepository) GetByTokenForUpdate(ctx context.Context, token string) (*model.SessionRecord, error) {
	record, err := r.GetByToken(ctx, token)
	if err != nil {
		return nil, err
	}
	snapshot := *record
	return &snapshot, nil
}
