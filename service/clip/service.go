package clip

import (
	"context"
	"errors"
	"slices"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
)

type Service struct {
	repo repository.ClipRepository
	tx   repository.TransactionManager
	hub  *hub.Hub
}

func NewService(repo repository.ClipRepository, tx repository.TransactionManager, h *hub.Hub) *Service {
	return &Service{repo: repo, tx: tx, hub: h}
}

var (
	ErrNotFound       = errors.New("not found")
	ErrAlreadyExists  = errors.New("already exists")
	ErrInvalidMessage = errors.New("invalid messageId")
)

func convertError(err error) error {
	switch err {
	case repository.ErrNotFound:
		return ErrNotFound
	case repository.ErrAlreadyExists:
		return ErrAlreadyExists
	default:
		return err
	}
}

type MessageQuery struct {
	Limit  int
	Offset int
	Asc    bool
}

func (s *Service) ListFolders(ctx context.Context, userID uuid.UUID) ([]*model.ClipFolder, error) {
	return s.repo.GetClipFoldersByUserID(ctx, userID)
}

func (s *Service) GetFolder(ctx context.Context, id uuid.UUID) (*model.ClipFolder, error) {
	f, err := s.repo.GetClipFolder(ctx, id)
	return f, convertError(err)
}

func (s *Service) ListMessages(ctx context.Context, id uuid.UUID, q MessageQuery) ([]*model.ClipFolderMessage, bool, error) {
	messages, more, err := s.repo.GetClipFolderMessages(ctx, id, repository.ClipFolderMessageQuery(q))
	return messages, more, convertError(err)
}

func (s *Service) ListMessageClips(ctx context.Context, userID, messageID uuid.UUID) ([]*model.ClipFolderMessage, error) {
	return s.repo.GetMessageClips(ctx, userID, messageID)
}

func (s *Service) CreateFolder(ctx context.Context, userID uuid.UUID, name, description string) (*model.ClipFolder, error) {
	var folder *model.ClipFolder
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		f, err := s.repo.CreateClipFolder(ctx, userID, name, description)
		if err != nil {
			return convertError(err)
		}
		folder = f
		snapshot := *f
		payload := event.ClipFolderCreatedPayload{UserID: f.OwnerID, ClipFolderID: f.ID, ClipFolder: &snapshot}
		s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		return nil
	})
	if err != nil {
		return nil, err
	}
	return folder, nil
}

func (s *Service) UpdateFolder(ctx context.Context, id uuid.UUID, name, description optional.Of[string]) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		updated, reloaded, err := s.repo.UpdateClipFolder(ctx, id, name, description)
		if err != nil {
			return convertError(err)
		}
		payload := event.ClipFolderUpdatedPayload{UserID: updated.OwnerID, ClipFolderID: id, OldClipFolder: updated, ClipFolder: reloaded}
		s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		return nil
	})
}

func (s *Service) DeleteFolder(ctx context.Context, id uuid.UUID) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		f, err := s.repo.DeleteClipFolder(ctx, id)
		if err != nil {
			return convertError(err)
		}
		payload := event.ClipFolderDeletedPayload{UserID: f.OwnerID, ClipFolderID: id, ClipFolder: f}
		s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		return nil
	})
}

func (s *Service) AddMessage(ctx context.Context, folderID, messageID uuid.UUID) (*model.ClipFolderMessage, error) {
	var clip *model.ClipFolderMessage
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		c, owner, err := s.repo.AddClipFolderMessage(ctx, folderID, messageID)
		clip = c
		if repository.IsArgError(err) {
			return ErrInvalidMessage
		}
		if err != nil {
			return convertError(err)
		}
		// 呼び出し元が返却値を変更しても確定後の通知に反映させない。
		snapshot := *c
		snapshot.Message.Stamps = slices.Clone(c.Message.Stamps)
		if c.Message.Pin != nil {
			pin := *c.Message.Pin
			snapshot.Message.Pin = &pin
		}
		if c.Message.Thread != nil {
			thread := *c.Message.Thread
			snapshot.Message.Thread = &thread
		}
		payload := event.ClipFolderMessageAddedPayload{UserID: owner, ClipFolderID: folderID, ClipFolderMessageID: messageID, ClipFolderMessage: &snapshot}
		s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		return nil
	})
	return clip, err
}

func (s *Service) DeleteMessage(ctx context.Context, folderID, messageID uuid.UUID) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		c, owner, err := s.repo.DeleteClipFolderMessage(ctx, folderID, messageID)
		if err != nil {
			return convertError(err)
		}
		payload := event.ClipFolderMessageDeletedPayload{UserID: owner, ClipFolderID: folderID, ClipFolderMessageID: messageID, ClipFolderMessage: c}
		s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		return nil
	})
}
