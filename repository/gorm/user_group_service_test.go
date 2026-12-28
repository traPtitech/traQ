package gorm

import (
	"context"
	"errors"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/service/usergroup"
)

func TestUserGroupServiceAddMembersWithinTransaction(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)
	existing := user.GetID()
	other := mustMakeUser(t, repo, rand, false).GetID()
	group := mustMakeUserGroup(t, repo, rand, existing)
	mustAddUserToGroup(t, repo, existing, group.ID)
	tx := NewTransactionManager(getDB(repo))
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(8, event.UserGroupMemberAdded, event.UserGroupMemberUpdated)
	groups := usergroup.NewService(repo, tx, h)
	ctx := t.Context()
	add := func(inner context.Context) error {
		members := []usergroup.Member{{UserID: other, Role: "new"}, {UserID: existing, Role: "updated"}}
		if err := groups.AddMembers(inner, group.ID, members); err != nil {
			return err
		}
		members[0].UserID = uuid.Nil
		inside, err := groups.GetByName(inner, group.Name)
		require.NoError(t, err)
		require.True(t, inside.IsMember(other))
		ids, err := groups.ListIDsByUser(inner, other)
		require.NoError(t, err)
		require.Equal(t, []uuid.UUID{group.ID}, ids)
		outside, err := groups.Get(ctx, group.ID)
		require.NoError(t, err)
		require.False(t, outside.IsMember(other))
		require.Empty(t, sub.Receiver)
		return nil
	}
	rollback := errors.New("rollback")
	err := tx.WithinTransaction(ctx, func(inner context.Context) error {
		if err := add(inner); err != nil {
			return err
		}
		return rollback
	})
	require.ErrorIs(t, err, rollback)
	require.Empty(t, sub.Receiver)
	got, err := groups.Get(ctx, group.ID)
	require.NoError(t, err)
	require.Len(t, got.Members, 1)
	require.Empty(t, got.Members[0].Role)

	require.NoError(t, tx.WithinTransaction(ctx, add))
	require.Len(t, sub.Receiver, 2)
	for _, want := range []event.Payload{
		event.UserGroupMemberAddedPayload{GroupID: group.ID, UserID: other},
		event.UserGroupMemberUpdatedPayload{GroupID: group.ID, UserID: existing},
	} {
		msg := <-sub.Receiver
		require.Equal(t, want.TopicName(), msg.Name)
		require.Equal(t, event.FieldsOf(want), msg.Fields)
	}
	got, err = groups.Get(ctx, group.ID)
	require.NoError(t, err)
	roles := map[uuid.UUID]string{}
	for _, m := range got.Members {
		roles[m.UserID] = m.Role
	}
	require.Equal(t, map[uuid.UUID]string{existing: "updated", other: "new"}, roles)
}

func TestUserGroupServiceCannotRemoveLastAdminWithOlderSnapshot(t *testing.T) {
	t.Parallel()
	repo, _, _, owner := setupWithUser(t, common3, false)
	other := mustMakeUser(t, repo, rand, false).GetID()
	group := mustMakeUserGroup(t, repo, rand, owner.GetID())
	tx := NewTransactionManager(getDB(repo))
	h := hub.New()
	defer h.Close()
	groups := usergroup.NewService(repo, tx, h)
	ctx := t.Context()
	require.NoError(t, groups.AddAdmin(ctx, group.ID, other))
	sub := h.Subscribe(4, event.UserGroupAdminRemoved)
	err := tx.WithinTransaction(ctx, func(inner context.Context) error {
		before, err := groups.Get(inner, group.ID)
		require.NoError(t, err)
		require.Len(t, before.Admins, 2)
		// 別の接続で先にもう一人の管理者を削除する。
		require.NoError(t, groups.RemoveAdmin(ctx, group.ID, other))
		return groups.RemoveAdmin(inner, group.ID, owner.GetID())
	})
	// innodb_snapshot_isolation が有効なら、更新済みのグループをロックした時点で
	// MariaDB が競合を返す。どちらの場合も最後の管理者は削除されない。
	if !errors.Is(err, usergroup.ErrLastAdmin) {
		var conflict *mysql.MySQLError
		require.ErrorAs(t, err, &conflict)
		require.Equal(t, uint16(1020), conflict.Number)
	}
	require.Len(t, sub.Receiver, 1)
	require.Equal(t, other, event.MustPayload[event.UserGroupAdminRemovedPayload]((<-sub.Receiver).Fields).UserID)
	got, err := groups.Get(ctx, group.ID)
	require.NoError(t, err)
	require.Equal(t, []uuid.UUID{owner.GetID()}, got.AdminIDArray())
}
