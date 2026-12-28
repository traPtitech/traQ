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

type Service struct {
	repo repository.UserGroupRepository
	tx   repository.TransactionManager
	hub  *hub.Hub
}

func NewService(repo repository.UserGroupRepository, tx repository.TransactionManager, h *hub.Hub) *Service {
	return &Service{repo: repo, tx: tx, hub: h}
}

func groupError(err error) error {
	switch err {
	case repository.ErrNotFound:
		return ErrNotFound
	case repository.ErrAlreadyExists:
		return ErrAlreadyExists
	case repository.ErrForbidden:
		return ErrLastAdmin
	default:
		return err
	}
}

func (s *Service) publishAfterCommit(ctx context.Context, payload event.Payload) {
	s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
}

func (s *Service) List(ctx context.Context) ([]*model.UserGroup, error) {
	return s.repo.GetAllUserGroups(ctx)
}

func (s *Service) ListWithoutIcon(ctx context.Context) ([]*model.UserGroup, error) {
	return s.repo.GetUserGroupsWithoutIcon(ctx)
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (*model.UserGroup, error) {
	g, err := s.repo.GetUserGroup(ctx, id)
	return g, groupError(err)
}

func (s *Service) GetByName(ctx context.Context, name string) (*model.UserGroup, error) {
	g, err := s.repo.GetUserGroupByName(ctx, name)
	return g, groupError(err)
}

func (s *Service) ListIDsByUser(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	return s.repo.GetUserBelongingGroupIDs(ctx, userID)
}

func (s *Service) Create(ctx context.Context, name, description, groupType string, adminID, iconID uuid.UUID) (*model.UserGroup, error) {
	var group *model.UserGroup
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		g, err := s.repo.CreateUserGroup(ctx, name, description, groupType, adminID, iconID)
		if err != nil {
			return groupError(err)
		}
		group = g
		// 外側のコミットまでに呼び出し元が戻り値を変更しても、作成時の状態を通知する。
		created := *g
		created.Admins = []*model.UserGroupAdmin{{GroupID: g.ID, UserID: adminID}}
		s.publishAfterCommit(ctx, event.UserGroupCreatedPayload{GroupID: g.ID, Group: &created})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return group, nil
}

type UpdateArgs struct {
	Name        optional.Of[string]
	Description optional.Of[string]
	Type        optional.Of[string]
	Icon        optional.Of[uuid.UUID]
}

func (s *Service) Update(ctx context.Context, id uuid.UUID, args UpdateArgs) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		updated, err := s.repo.UpdateUserGroup(ctx, id, repository.UpdateUserGroupArgs(args))
		if err != nil {
			return groupError(err)
		}
		if updated {
			s.publishAfterCommit(ctx, event.UserGroupUpdatedPayload{GroupID: id})
		}
		return nil
	})
}

func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := s.repo.DeleteUserGroup(ctx, id); err != nil {
			return groupError(err)
		}
		s.publishAfterCommit(ctx, event.UserGroupDeletedPayload{GroupID: id})
		return nil
	})
}

func (s *Service) memberChanged(ctx context.Context, groupID, userID uuid.UUID, added bool) {
	if added {
		s.publishAfterCommit(ctx, event.UserGroupMemberAddedPayload{GroupID: groupID, UserID: userID})
	} else {
		s.publishAfterCommit(ctx, event.UserGroupMemberUpdatedPayload{GroupID: groupID, UserID: userID})
	}
}

func (s *Service) AddMember(ctx context.Context, groupID, userID uuid.UUID, role string) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		added, err := s.repo.AddUserToGroup(ctx, userID, groupID, role)
		if err != nil {
			return groupError(err)
		}
		s.memberChanged(ctx, groupID, userID, added)
		return nil
	})
}

type Member struct {
	UserID uuid.UUID
	Role   string
}

func (s *Service) AddMembers(ctx context.Context, groupID uuid.UUID, members []Member) error {
	users := make([]model.UserGroupMember, len(members))
	for i, m := range members {
		users[i] = model.UserGroupMember{GroupID: groupID, UserID: m.UserID, Role: m.Role}
	}
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		before, err := s.repo.AddUsersToGroup(ctx, users, groupID)
		if err != nil {
			return groupError(err)
		}
		// 同一ユーザーの指定が複数あっても、全件を一括更新前の所属状態で判定する。
		for _, user := range users {
			s.memberChanged(ctx, groupID, user.UserID, !before.IsMember(user.UserID))
		}
		return nil
	})
}

func (s *Service) RemoveMember(ctx context.Context, groupID, userID uuid.UUID) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		removed, err := s.repo.RemoveUserFromGroup(ctx, userID, groupID)
		if err != nil {
			return groupError(err)
		}
		if removed {
			s.publishAfterCommit(ctx, event.UserGroupMemberRemovedPayload{GroupID: groupID, UserID: userID})
		}
		return nil
	})
}

func (s *Service) RemoveAllMembers(ctx context.Context, groupID uuid.UUID) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		removed, err := s.repo.RemoveUsersFromGroup(ctx, groupID)
		if err != nil {
			return groupError(err)
		}
		for _, m := range removed {
			s.publishAfterCommit(ctx, event.UserGroupMemberRemovedPayload{GroupID: groupID, UserID: m.UserID})
		}
		return nil
	})
}

func (s *Service) AddAdmin(ctx context.Context, groupID, userID uuid.UUID) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		added, err := s.repo.AddUserToGroupAdmin(ctx, userID, groupID)
		if err != nil {
			return groupError(err)
		}
		if added {
			s.publishAfterCommit(ctx, event.UserGroupAdminAddedPayload{GroupID: groupID, UserID: userID})
		}
		return nil
	})
}

func (s *Service) RemoveAdmin(ctx context.Context, groupID, userID uuid.UUID) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		removed, err := s.repo.RemoveUserFromGroupAdmin(ctx, userID, groupID)
		if err != nil {
			return groupError(err)
		}
		if removed {
			s.publishAfterCommit(ctx, event.UserGroupAdminRemovedPayload{GroupID: groupID, UserID: userID})
		}
		return nil
	})
}
