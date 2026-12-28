package usergroup

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/testutils"
	"github.com/traPtitech/traQ/utils/optional"
)

func TestGroupEvents(t *testing.T) {
	t.Parallel()
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(32, event.UserGroupCreated, event.UserGroupUpdated, event.UserGroupDeleted, event.UserGroupMemberAdded, event.UserGroupMemberUpdated, event.UserGroupMemberRemoved, event.UserGroupAdminAdded, event.UserGroupAdminRemoved)
	tx := &testutils.TransactionManager{}
	groups := NewService(testutils.NewTestRepository(), tx, h)
	owner := uuid.Must(uuid.NewV7())
	other := uuid.Must(uuid.NewV7())
	var id uuid.UUID
	err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		g, err := groups.Create(ctx, "group", "", "", owner, uuid.Nil)
		require.NoError(t, err)
		id = g.ID
		g.Name = "changed"
		g.Admins[0].UserID = other
		require.NoError(t, groups.Update(ctx, id, UpdateArgs{}))
		require.NoError(t, groups.Update(ctx, id, UpdateArgs{Name: optional.From("renamed")}))
		require.NoError(t, groups.AddMember(ctx, id, other, ""))
		require.NoError(t, groups.AddMember(ctx, id, other, ""))
		require.NoError(t, groups.RemoveMember(ctx, id, other))
		require.NoError(t, groups.RemoveMember(ctx, id, other))
		require.ErrorIs(t, groups.RemoveAdmin(ctx, id, owner), ErrLastAdmin)
		require.NoError(t, groups.AddAdmin(ctx, id, other))
		require.NoError(t, groups.AddAdmin(ctx, id, other))
		require.NoError(t, groups.RemoveAdmin(ctx, id, other))
		require.NoError(t, groups.RemoveAdmin(ctx, id, other))
		require.NoError(t, groups.AddMembers(ctx, id, []Member{{UserID: owner}, {UserID: owner}}))
		require.NoError(t, groups.RemoveAllMembers(ctx, id))
		require.NoError(t, groups.RemoveAllMembers(ctx, id))
		require.NoError(t, groups.Delete(ctx, id))
		require.Empty(t, sub.Receiver)
		return nil
	})
	require.NoError(t, err)
	want := []event.Payload{
		event.UserGroupUpdatedPayload{GroupID: id},
		event.UserGroupMemberAddedPayload{GroupID: id, UserID: other},
		event.UserGroupMemberUpdatedPayload{GroupID: id, UserID: other},
		event.UserGroupMemberRemovedPayload{GroupID: id, UserID: other},
		event.UserGroupAdminAddedPayload{GroupID: id, UserID: other},
		event.UserGroupAdminRemovedPayload{GroupID: id, UserID: other},
		event.UserGroupMemberAddedPayload{GroupID: id, UserID: owner},
		event.UserGroupMemberAddedPayload{GroupID: id, UserID: owner},
		event.UserGroupMemberRemovedPayload{GroupID: id, UserID: owner},
		event.UserGroupDeletedPayload{GroupID: id},
	}
	require.Len(t, sub.Receiver, 1+len(want))
	msg := <-sub.Receiver
	require.Equal(t, event.UserGroupCreated, msg.Name)
	created := event.MustPayload[event.UserGroupCreatedPayload](msg.Fields)
	require.Equal(t, id, created.GroupID)
	require.Equal(t, "group", created.Group.Name)
	require.Equal(t, []uuid.UUID{owner}, created.Group.AdminIDArray())
	for _, payload := range want {
		msg := <-sub.Receiver
		require.Equal(t, payload.TopicName(), msg.Name)
		require.Equal(t, event.FieldsOf(payload), msg.Fields)
	}
}

func TestAddMembersCommitFailure(t *testing.T) {
	t.Parallel()
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(4, event.UserGroupMemberAdded, event.UserGroupMemberUpdated)
	tx := &testutils.TransactionManager{}
	groups := NewService(testutils.NewTestRepository(), tx, h)
	ctx := t.Context()
	owner := uuid.Must(uuid.NewV7())
	g, err := groups.Create(ctx, "group", "", "", owner, uuid.Nil)
	require.NoError(t, err)
	tx.CommitErr = errors.New("commit failed")
	require.ErrorIs(t, groups.AddMembers(ctx, g.ID, []Member{{UserID: owner}}), tx.CommitErr)
	require.Empty(t, sub.Receiver)
}
