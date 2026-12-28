package user

import (
	"context"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
)

type CreateArgs struct {
	Name          string
	DisplayName   string
	Role          string
	IconFileID    uuid.UUID
	Password      string
	ExternalLogin *model.ExternalProviderUser
}

func (s *Service) Create(ctx context.Context, args CreateArgs) (model.UserInfo, error) {
	var created *model.User
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		u, err := s.repo.CreateUser(ctx, repository.CreateUserArgs(args))
		if err != nil {
			return userError(err)
		}
		created = u
		// 外側の TX が確定するまでに呼び出し元が戻り値を変更しても、作成時の値を発行する。
		snapshot := *u
		if u.Profile != nil {
			profile := *u.Profile
			snapshot.Profile = &profile
		}
		payload := event.UserCreatedPayload{UserID: u.ID, User: &snapshot}
		s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

type UpdateArgs struct {
	DisplayName optional.Of[string]
	TwitterID   optional.Of[string]
	Role        optional.Of[string]
	UserState   optional.Of[model.UserAccountStatus]
	Bio         optional.Of[string]
	IconFileID  optional.Of[uuid.UUID]
	LastOnline  optional.Of[time.Time]
	HomeChannel optional.Of[uuid.UUID]
	Password    optional.Of[string]
}

// 同じ値を指定した場合も更新として扱い、パスワードとソルトは合わせて一項目とする。
func (a UpdateArgs) fieldCount() int {
	n := 0
	for _, valid := range []bool{
		a.DisplayName.Valid, a.TwitterID.Valid, a.Role.Valid, a.UserState.Valid,
		a.Bio.Valid, a.IconFileID.Valid, a.LastOnline.Valid, a.HomeChannel.Valid, a.Password.Valid,
	} {
		if valid {
			n++
		}
	}
	return n
}

func (s *Service) Update(ctx context.Context, id uuid.UUID, args UpdateArgs) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		u, err := s.repo.UpdateUser(ctx, id, repository.UpdateUserArgs(args))
		if err != nil {
			return userError(err)
		}
		count := args.fieldCount()
		if count == 0 {
			return nil
		}

		s.tx.AfterCommit(ctx, func() { s.repo.InvalidateUserCache(id) })
		if count == 1 {
			switch {
			case args.Password.Valid, args.LastOnline.Valid:
				return nil
			case args.IconFileID.Valid:
				payload := event.UserIconUpdatedPayload{UserID: id, FileID: args.IconFileID.V}
				s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
				return nil
			}
		}
		if args.UserState.Valid && args.UserState.V == model.UserAccountStatusActive {
			payload := event.UserActivatedPayload{User: u}
			s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		}
		payload := event.UserUpdatedPayload{UserID: id}
		s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		return nil
	})
}

type LinkAccountArgs struct {
	ProviderName string
	ExternalID   string
	Extra        model.JSON
}

func (s *Service) LinkAccount(ctx context.Context, id uuid.UUID, args LinkAccountArgs) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		return userError(s.repo.LinkExternalUserAccount(ctx, id, repository.LinkExternalUserAccountArgs(args)))
	})
}

func (s *Service) UnlinkAccount(ctx context.Context, id uuid.UUID, provider string) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		return userError(s.repo.UnlinkExternalUserAccount(ctx, id, provider))
	})
}
