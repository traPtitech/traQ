package clip

import (
	"context"
	"errors"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
)

type Usecase struct {
	repo repository.ClipRepository
	tx   repository.TxManager
	hub  *hub.Hub
}

func NewUsecase(repo repository.ClipRepository, tx repository.TxManager, h *hub.Hub) *Usecase {
	return &Usecase{repo: repo, tx: tx, hub: h}
}

var (
	ErrNotFound       = errors.New("not found")
	ErrAlreadyExists  = errors.New("already exists")
	ErrInvalidMessage = errors.New("invalid messageId")
)

func convertError(err error) error {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, repository.ErrAlreadyExists):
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

func (s *Usecase) ListFolders(ctx context.Context, userID uuid.UUID) ([]*model.ClipFolder, error) {
	return s.repo.GetClipFoldersByUserID(ctx, userID)
}

func (s *Usecase) GetFolder(ctx context.Context, id uuid.UUID) (*model.ClipFolder, error) {
	f, err := s.repo.GetClipFolder(ctx, id)
	return f, convertError(err)
}

func (s *Usecase) ListMessages(ctx context.Context, id uuid.UUID, q MessageQuery) ([]*model.ClipFolderMessage, bool, error) {
	messages, more, err := s.repo.GetClipFolderMessages(ctx, id, repository.ClipFolderMessageQuery(q))
	return messages, more, convertError(err)
}

func (s *Usecase) ListMessageClips(ctx context.Context, userID, messageID uuid.UUID) ([]*model.ClipFolderMessage, error) {
	return s.repo.GetMessageClips(ctx, userID, messageID)
}

func (s *Usecase) CreateFolder(ctx context.Context, userID uuid.UUID, name, description string) (*model.ClipFolder, error) {
	var folder *model.ClipFolder
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		f, err := s.repo.CreateClipFolder(ctx, userID, name, description)
		if err != nil {
			return convertError(err)
		}
		folder = f
		snapshot := *f
		notification = event.ClipFolderCreatedPayload{UserID: f.OwnerID, ClipFolderID: f.ID, ClipFolder: &snapshot}
		return nil
	})
	if err != nil {
		return nil, err
	}
	event.Publish(s.hub, notification)
	return folder, nil
}

func (s *Usecase) UpdateFolder(ctx context.Context, id uuid.UUID, name, description optional.Of[string]) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		updated, reloaded, err := s.repo.UpdateClipFolder(ctx, id, name, description)
		if err != nil {
			return convertError(err)
		}
		notification = event.ClipFolderUpdatedPayload{UserID: updated.OwnerID, ClipFolderID: id, OldClipFolder: updated, ClipFolder: reloaded}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}

func (s *Usecase) DeleteFolder(ctx context.Context, id uuid.UUID) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		f, err := s.repo.DeleteClipFolder(ctx, id)
		if err != nil {
			return convertError(err)
		}
		notification = event.ClipFolderDeletedPayload{UserID: f.OwnerID, ClipFolderID: id, ClipFolder: f}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}

func (s *Usecase) AddMessage(ctx context.Context, folderID, messageID uuid.UUID) (*model.ClipFolderMessage, error) {
	var clip *model.ClipFolderMessage
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		c, owner, err := s.repo.AddClipFolderMessage(ctx, folderID, messageID)
		if repository.IsArgError(err) {
			return ErrInvalidMessage
		}
		if err != nil {
			return convertError(err)
		}
		clip = c
		// 呼び出し元が返却値を変更しても確定後の通知に反映させない。
		snapshot := *c
		snapshot.Message = *c.Message.Clone()
		notification = event.ClipFolderMessageAddedPayload{UserID: owner, ClipFolderID: folderID, ClipFolderMessageID: messageID, ClipFolderMessage: &snapshot}
		return nil
	})
	if err != nil {
		return nil, err
	}
	event.Publish(s.hub, notification)
	return clip, nil
}

func (s *Usecase) DeleteMessage(ctx context.Context, folderID, messageID uuid.UUID) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		c, owner, err := s.repo.DeleteClipFolderMessage(ctx, folderID, messageID)
		if err != nil {
			return convertError(err)
		}
		notification = event.ClipFolderMessageDeletedPayload{UserID: owner, ClipFolderID: folderID, ClipFolderMessageID: messageID, ClipFolderMessage: c}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}
