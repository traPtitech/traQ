package usergroup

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

var (
	ErrNotFound      = errors.New("user group not found")
	ErrAlreadyExists = errors.New("user group already exists")
	ErrLastAdmin     = errors.New("cannot remove the last group admin")
)

type Usecase struct {
	repo repository.UserGroupRepository
	tx   repository.TxManager
	hub  *hub.Hub
}

func NewUsecase(repo repository.UserGroupRepository, tx repository.TxManager, h *hub.Hub) *Usecase {
	return &Usecase{repo: repo, tx: tx, hub: h}
}

func groupError(err error) error {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, repository.ErrAlreadyExists):
		return ErrAlreadyExists
	case errors.Is(err, repository.ErrForbidden):
		return ErrLastAdmin
	default:
		return err
	}
}

func (s *Usecase) List(ctx context.Context) ([]*model.UserGroup, error) {
	return s.repo.GetAllUserGroups(ctx)
}

func (s *Usecase) ListWithoutIcon(ctx context.Context) ([]*model.UserGroup, error) {
	return s.repo.GetUserGroupsWithoutIcon(ctx)
}

func (s *Usecase) Get(ctx context.Context, id uuid.UUID) (*model.UserGroup, error) {
	g, err := s.repo.GetUserGroup(ctx, id)
	return g, groupError(err)
}

func (s *Usecase) GetByName(ctx context.Context, name string) (*model.UserGroup, error) {
	g, err := s.repo.GetUserGroupByName(ctx, name)
	return g, groupError(err)
}

func (s *Usecase) ListIDsByUser(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	return s.repo.GetUserBelongingGroupIDs(ctx, userID)
}

func (s *Usecase) Create(ctx context.Context, name, description, groupType string, adminID, iconID uuid.UUID) (*model.UserGroup, error) {
	var group *model.UserGroup
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		g, err := s.repo.CreateUserGroup(ctx, name, description, groupType, adminID, iconID)
		if err != nil {
			return groupError(err)
		}
		group = g

		created := *g
		created.Admins = []*model.UserGroupAdmin{{GroupID: g.ID, UserID: adminID}}
		notification = event.UserGroupCreatedPayload{GroupID: g.ID, Group: &created}
		return nil
	})
	if err != nil {
		return nil, err
	}
	event.Publish(s.hub, notification)
	return group, nil
}

type UpdateArgs struct {
	Name        optional.Of[string]
	Description optional.Of[string]
	Type        optional.Of[string]
	Icon        optional.Of[uuid.UUID]
}

func (s *Usecase) Update(ctx context.Context, id uuid.UUID, args UpdateArgs) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		updated, err := s.repo.UpdateUserGroup(ctx, id, repository.UpdateUserGroupArgs(args))
		if err != nil {
			return groupError(err)
		}
		if updated {
			notification = event.UserGroupUpdatedPayload{GroupID: id}
		}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}

func (s *Usecase) Delete(ctx context.Context, id uuid.UUID) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := s.repo.DeleteUserGroup(ctx, id); err != nil {
			return groupError(err)
		}
		notification = event.UserGroupDeletedPayload{GroupID: id}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}

func memberChanged(groupID, userID uuid.UUID, added bool) event.Payload {
	if added {
		return event.UserGroupMemberAddedPayload{GroupID: groupID, UserID: userID}
	}
	return event.UserGroupMemberUpdatedPayload{GroupID: groupID, UserID: userID}
}

func (s *Usecase) AddMember(ctx context.Context, groupID, userID uuid.UUID, role string) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		added, err := s.repo.AddUserToGroup(ctx, userID, groupID, role)
		if err != nil {
			return groupError(err)
		}
		notification = memberChanged(groupID, userID, added)
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}

type Member struct {
	UserID uuid.UUID
	Role   string
}

func (s *Usecase) AddMembers(ctx context.Context, groupID uuid.UUID, members []Member) error {
	users := make([]model.UserGroupMember, len(members))
	for i, m := range members {
		users[i] = model.UserGroupMember{GroupID: groupID, UserID: m.UserID, Role: m.Role}
	}
	var events []event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		before, err := s.repo.AddUsersToGroup(ctx, users, groupID)
		if err != nil {
			return groupError(err)
		}
		// 同一ユーザーの指定が複数あっても、全件を一括更新前の所属状態で判定する。
		for _, user := range users {
			events = append(events, memberChanged(groupID, user.UserID, !before.IsMember(user.UserID)))
		}
		return nil
	})
	if err == nil {
		for _, payload := range events {
			event.Publish(s.hub, payload)
		}
	}
	return err
}

func (s *Usecase) RemoveMember(ctx context.Context, groupID, userID uuid.UUID) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		removed, err := s.repo.RemoveUserFromGroup(ctx, userID, groupID)
		if err != nil {
			return groupError(err)
		}
		if removed {
			notification = event.UserGroupMemberRemovedPayload{GroupID: groupID, UserID: userID}
		}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}

func (s *Usecase) RemoveAllMembers(ctx context.Context, groupID uuid.UUID) error {
	var events []event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		removed, err := s.repo.RemoveUsersFromGroup(ctx, groupID)
		if err != nil {
			return groupError(err)
		}
		for _, m := range removed {
			events = append(events, event.UserGroupMemberRemovedPayload{GroupID: groupID, UserID: m.UserID})
		}
		return nil
	})
	if err == nil {
		for _, payload := range events {
			event.Publish(s.hub, payload)
		}
	}
	return err
}

func (s *Usecase) AddAdmin(ctx context.Context, groupID, userID uuid.UUID) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		added, err := s.repo.AddUserToGroupAdmin(ctx, userID, groupID)
		if err != nil {
			return groupError(err)
		}
		if added {
			notification = event.UserGroupAdminAddedPayload{GroupID: groupID, UserID: userID}
		}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}

func (s *Usecase) RemoveAdmin(ctx context.Context, groupID, userID uuid.UUID) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		removed, err := s.repo.RemoveUserFromGroupAdmin(ctx, userID, groupID)
		if err != nil {
			return groupError(err)
		}
		if removed {
			notification = event.UserGroupAdminRemovedPayload{GroupID: groupID, UserID: userID}
		}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}
