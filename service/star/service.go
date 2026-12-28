package star

import (
	"context"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/repository"
)

type Service struct {
	repo repository.StarRepository
	tx   repository.TransactionManager
	hub  *hub.Hub
}

func NewService(repo repository.StarRepository, tx repository.TransactionManager, h *hub.Hub) *Service {
	return &Service{repo: repo, tx: tx, hub: h}
}

func (s *Service) List(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	return s.repo.GetStaredChannels(ctx, userID)
}

func (s *Service) Add(ctx context.Context, userID, channelID uuid.UUID) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := s.repo.AddStar(ctx, userID, channelID); err != nil {
			return err
		}
		// 登録済みの場合も通知する。
		payload := event.ChannelStaredPayload{UserID: userID, ChannelID: channelID}
		s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		return nil
	})
}

func (s *Service) Remove(ctx context.Context, userID, channelID uuid.UUID) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		removed, err := s.repo.RemoveStar(ctx, userID, channelID)
		if err != nil {
			return err
		}
		if removed {
			payload := event.ChannelUnstaredPayload{UserID: userID, ChannelID: channelID}
			s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		}
		return nil
	})
}
