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

func (s *Usecase) Create(ctx context.Context, args CreateArgs) (model.UserInfo, error) {
	var created *model.User
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		u, err := s.repo.CreateUser(ctx, repository.CreateUserArgs(args))
		if err != nil {
			return userError(err)
		}
		created = u

		snapshot := *u
		if u.Profile != nil {
			profile := *u.Profile
			snapshot.Profile = &profile
		}
		notification = event.UserCreatedPayload{UserID: u.ID, User: &snapshot}
		return nil
	})
	if err != nil {
		return nil, err
	}
	event.Publish(s.hub, notification)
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

func (s *Usecase) Update(ctx context.Context, id uuid.UUID, args UpdateArgs) error {
	var events []event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		u, err := s.repo.UpdateUser(ctx, id, repository.UpdateUserArgs(args))
		if err != nil {
			return userError(err)
		}
		if args.Password.Valid || (args.UserState.Valid && args.UserState.V == model.UserAccountStatusDeactivated) {
			if err := s.repo.DeleteSessionsByUserID(ctx, id); err != nil {
				return err
			}
		}
		count := args.fieldCount()
		if count == 0 {
			return nil
		}

		if count == 1 {
			switch {
			case args.Password.Valid, args.LastOnline.Valid:
				return nil
			case args.IconFileID.Valid:
				events = append(events, event.UserIconUpdatedPayload{UserID: id, FileID: args.IconFileID.V})
				return nil
			}
		}
		if args.UserState.Valid && args.UserState.V == model.UserAccountStatusActive {
			events = append(events, event.UserActivatedPayload{User: u})
		}
		events = append(events, event.UserUpdatedPayload{UserID: id})
		return nil
	})
	if err == nil {
		for _, payload := range events {
			event.Publish(s.hub, payload)
		}
	}
	return err
}

type LinkAccountArgs struct {
	ProviderName string
	ExternalID   string
	Extra        model.JSON
}

func (s *Usecase) LinkAccount(ctx context.Context, id uuid.UUID, args LinkAccountArgs) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		return userError(s.repo.LinkExternalUserAccount(ctx, id, repository.LinkExternalUserAccountArgs(args)))
	})
}

func (s *Usecase) UnlinkAccount(ctx context.Context, id uuid.UUID, provider string) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		return userError(s.repo.UnlinkExternalUserAccount(ctx, id, provider))
	})
}
