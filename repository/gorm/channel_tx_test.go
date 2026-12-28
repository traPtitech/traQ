package gorm

import (
	"context"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/repository"
)

func changeChannelSubscriptionInTx(ctx context.Context, r repository.Repository, id uuid.UUID, args repository.ChangeChannelSubscriptionArgs) (on, off []uuid.UUID, err error) {
	err = NewTransactionManager(getDB(r)).WithinTransaction(ctx, func(ctx context.Context) error {
		on, off, err = r.ChangeChannelSubscription(ctx, id, args)
		return err
	})
	return
}

func changeThreadSubscriptionInTx(ctx context.Context, r repository.Repository, id uuid.UUID, args repository.ChangeChannelSubscriptionArgs) (on, off []uuid.UUID, err error) {
	err = NewTransactionManager(getDB(r)).WithinTransaction(ctx, func(ctx context.Context) error {
		on, off, _, err = r.ChangeThreadSubscription(ctx, id, args)
		return err
	})
	return
}

func setThreadSubscriptionInTx(ctx context.Context, r repository.Repository, userID, id uuid.UUID, level int) error {
	return NewTransactionManager(getDB(r)).WithinTransaction(ctx, func(ctx context.Context) error {
		_, err := r.SetThreadSubscription(ctx, userID, id, level)
		return err
	})
}

func setThreadSubscriptionDefaultInTx(ctx context.Context, r repository.Repository, userID, id uuid.UUID, level int) error {
	return NewTransactionManager(getDB(r)).WithinTransaction(ctx, func(ctx context.Context) error {
		_, err := r.SetThreadSubscriptionDefault(ctx, userID, id, level)
		return err
	})
}
