package star

import (
	"context"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/repository"
)

type Usecase struct {
	repo repository.StarRepository
	tx   repository.TxManager
	hub  *hub.Hub
}

func NewUsecase(repo repository.StarRepository, tx repository.TxManager, h *hub.Hub) *Usecase {
	return &Usecase{repo: repo, tx: tx, hub: h}
}

func (s *Usecase) List(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	return s.repo.GetStaredChannels(ctx, userID)
}

func (s *Usecase) Add(ctx context.Context, userID, channelID uuid.UUID) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := s.repo.AddStar(ctx, userID, channelID); err != nil {
			return err
		}
		// 登録済みの場合も通知する。
		notification = event.ChannelStaredPayload{UserID: userID, ChannelID: channelID}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}

func (s *Usecase) Remove(ctx context.Context, userID, channelID uuid.UUID) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		removed, err := s.repo.RemoveStar(ctx, userID, channelID)
		if err != nil {
			return err
		}
		if removed {
			notification = event.ChannelUnstaredPayload{UserID: userID, ChannelID: channelID}
		}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}
