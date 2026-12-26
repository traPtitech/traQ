package gorm

import (
	"context"
	"sync"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
	random2 "github.com/traPtitech/traQ/utils/random"
)

func TestRepositoryImpl_CreateUserGroup(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)
	file := mustMakeDummyFile(t, repo, false)

	// Success
	a := random2.AlphaNumeric(20)
	if g, err := repo.CreateUserGroup(context.TODO(), a, "", "", user.GetID(), file.ID); assert.NoError(t, err) {
		assert.NotNil(t, g)
	}

	t.Run("duplicate", func(t *testing.T) {
		t.Parallel()

		_, err := repo.CreateUserGroup(context.TODO(), a, "", "", user.GetID(), file.ID)
		assert.EqualError(t, err, repository.ErrAlreadyExists.Error())
	})
}

func TestRepositoryImpl_UpdateUserGroup(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, repo.UpdateUserGroup(context.TODO(), uuid.Nil, repository.UpdateUserGroupArgs{}), repository.ErrNilID.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert, require := assertAndRequire(t)
		g := mustMakeUserGroup(t, repo, rand, user.GetID())

		a := random2.AlphaNumeric(20)
		if assert.NoError(repo.UpdateUserGroup(context.TODO(), g.ID, repository.UpdateUserGroupArgs{
			Name:        optional.From(a),
			Description: optional.From(a),
			Type:        optional.From(a),
		})) {
			g, err := repo.GetUserGroup(context.TODO(), g.ID)
			require.NoError(err)
			assert.Equal(a, g.Name)
			assert.Equal(a, g.Description)
			assert.Equal(a, g.Type)
		}
	})

	t.Run("no change", func(t *testing.T) {
		t.Parallel()
		g := mustMakeUserGroup(t, repo, rand, user.GetID())

		assert.NoError(t, repo.UpdateUserGroup(context.TODO(), g.ID, repository.UpdateUserGroupArgs{}))
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, repo.UpdateUserGroup(context.TODO(), uuid.Must(uuid.NewV4()), repository.UpdateUserGroupArgs{}), repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, repo.UpdateUserGroup(context.TODO(), uuid.Must(uuid.NewV7()), repository.UpdateUserGroupArgs{}), repository.ErrNotFound.Error())
	})

	t.Run("duplicate", func(t *testing.T) {
		t.Parallel()
		a := random2.AlphaNumeric(20)
		mustMakeUserGroup(t, repo, a, user.GetID())
		g := mustMakeUserGroup(t, repo, rand, user.GetID())

		assert.EqualError(t, repo.UpdateUserGroup(context.TODO(), g.ID, repository.UpdateUserGroupArgs{Name: optional.From(a)}), repository.ErrAlreadyExists.Error())
	})
}

func TestRepositoryImpl_UpdateUserGroupConcurrently(t *testing.T) {
	t.Parallel()
	repo, assert, require, user := setupWithUser(t, common3, false)
	g := mustMakeUserGroup(t, repo, rand, user.GetID())
	args := []repository.UpdateUserGroupArgs{
		{Description: optional.From("updated")},
		{Type: optional.From("group")},
	}
	runConcurrently(len(args), func(i int) {
		assert.NoError(repo.UpdateUserGroup(t.Context(), g.ID, args[i]))
	})
	group, err := repo.GetUserGroup(t.Context(), g.ID)
	require.NoError(err)
	assert.Equal("updated", group.Description)
	assert.Equal("group", group.Type)
}

func TestRepositoryImpl_DeleteUserGroup(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		assert.Error(t, repo.DeleteUserGroup(context.TODO(), uuid.Nil))
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, repo.DeleteUserGroup(context.TODO(), uuid.Must(uuid.NewV4())), repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, repo.DeleteUserGroup(context.TODO(), uuid.Must(uuid.NewV7())), repository.ErrNotFound.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		g := mustMakeUserGroup(t, repo, rand, user.GetID())

		assert.NoError(t, repo.DeleteUserGroup(context.TODO(), g.ID))
	})
}

func TestRepositoryImpl_GetUserGroup(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetUserGroup(context.TODO(), uuid.Nil)
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetUserGroup(context.TODO(), uuid.Must(uuid.NewV4()))
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetUserGroup(context.TODO(), uuid.Must(uuid.NewV7()))
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("found", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		g := mustMakeUserGroup(t, repo, rand, user.GetID())

		a, err := repo.GetUserGroup(context.TODO(), g.ID)
		if assert.NoError(err) {
			assert.Equal(g.ID, a.ID)
			assert.Equal(g.Name, a.Name)
			assert.Equal(g.Description, a.Description)
		}
	})
}

func TestRepositoryImpl_GetUserGroupMemberIDs(t *testing.T) {
	t.Parallel()
	repo, _, _, user1 := setupWithUser(t, common3, false)
	user2 := mustMakeUser(t, repo, rand, false)
	group1 := mustMakeUserGroup(t, repo, rand, user1.GetID())
	group2 := mustMakeUserGroup(t, repo, rand, user1.GetID())
	emptyGroup := mustMakeUserGroup(t, repo, rand, user1.GetID())
	mustAddUserToGroup(t, repo, user1.GetID(), group1.ID)
	mustAddUserToGroup(t, repo, user2.GetID(), group1.ID)
	mustAddUserToGroup(t, repo, user2.GetID(), group2.ID)

	t.Run("mixed IDs and empty group", func(t *testing.T) {
		t.Parallel()
		unknownID := uuid.Must(uuid.NewV4())
		members, err := repo.GetUserGroupMemberIDs(context.Background(), []uuid.UUID{
			group1.ID, group2.ID, emptyGroup.ID, group1.ID, user1.GetID(), unknownID, uuid.Nil,
		})
		require.NoError(t, err)
		assert.Len(t, members, 3)
		assert.ElementsMatch(t, []uuid.UUID{user1.GetID(), user2.GetID()}, members[group1.ID])
		assert.Equal(t, []uuid.UUID{user2.GetID()}, members[group2.ID])
		require.Contains(t, members, emptyGroup.ID)
		assert.Empty(t, members[emptyGroup.ID])
	})

	t.Run("empty input", func(t *testing.T) {
		t.Parallel()
		members, err := repo.GetUserGroupMemberIDs(context.Background(), nil)
		require.NoError(t, err)
		assert.Empty(t, members)
	})

	t.Run("no matching groups", func(t *testing.T) {
		t.Parallel()
		members, err := repo.GetUserGroupMemberIDs(context.Background(), []uuid.UUID{user1.GetID(), uuid.Must(uuid.NewV4())})
		require.NoError(t, err)
		assert.Empty(t, members)
	})

	t.Run("cancelled context", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := repo.GetUserGroupMemberIDs(ctx, []uuid.UUID{group1.ID})
		assert.ErrorIs(t, err, context.Canceled)
	})
}

func TestRepositoryImpl_GetUserGroupByName(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)

	t.Run("empty", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetUserGroupByName(context.TODO(), "")
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetUserGroupByName(context.TODO(), random2.AlphaNumeric(20))
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("found", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		g := mustMakeUserGroup(t, repo, rand, user.GetID())

		a, err := repo.GetUserGroupByName(context.TODO(), g.Name)
		if assert.NoError(err) {
			assert.Equal(g.ID, a.ID)
			assert.Equal(g.Name, a.Name)
			assert.Equal(g.Description, a.Description)
		}
	})
}

func TestRepositoryImpl_GetUserBelongingGroups(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)

	user2 := mustMakeUser(t, repo, rand, false)
	g1 := mustMakeUserGroup(t, repo, rand, user.GetID())
	g2 := mustMakeUserGroup(t, repo, rand, user.GetID())
	mustMakeUserGroup(t, repo, rand, user.GetID())

	mustAddUserToGroup(t, repo, user.GetID(), g1.ID)
	mustAddUserToGroup(t, repo, user.GetID(), g2.ID)
	mustAddUserToGroup(t, repo, user2.GetID(), g1.ID)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		gs, err := repo.GetUserBelongingGroupIDs(context.TODO(), uuid.Nil)
		if assert.NoError(t, err) {
			assert.Empty(t, gs)
		}
	})

	t.Run("success1", func(t *testing.T) {
		t.Parallel()

		gs, err := repo.GetUserBelongingGroupIDs(context.TODO(), user.GetID())
		if assert.NoError(t, err) {
			assert.ElementsMatch(t, gs, []uuid.UUID{g1.ID, g2.ID})
		}
	})

	t.Run("success2", func(t *testing.T) {
		t.Parallel()

		gs, err := repo.GetUserBelongingGroupIDs(context.TODO(), user2.GetID())
		if assert.NoError(t, err) {
			assert.ElementsMatch(t, gs, []uuid.UUID{g1.ID})
		}
	})
}

func TestRepositoryImpl_GetAllUserGroups(t *testing.T) {
	t.Parallel()
	repo, assert, _, user := setupWithUser(t, ex1, false)

	mustMakeUserGroup(t, repo, rand, user.GetID())
	mustMakeUserGroup(t, repo, rand, user.GetID())
	mustMakeUserGroup(t, repo, rand, user.GetID())

	gs, err := repo.GetAllUserGroups(context.TODO())
	if assert.NoError(err) {
		assert.Len(gs, 3)
	}
}

func TestRepositoryImpl_AddUserToGroup(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)

	g := mustMakeUserGroup(t, repo, rand, user.GetID())

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, repo.AddUserToGroup(context.TODO(), uuid.Nil, g.ID, ""), repository.ErrNilID.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, repo.AddUserToGroup(context.TODO(), user.GetID(), g.ID, ""))

		g, err := repo.GetUserGroup(context.TODO(), g.ID)
		require.NoError(t, err)
		assert.True(t, g.IsMember(user.GetID()))

		assert.NoError(t, repo.AddUserToGroup(context.TODO(), user.GetID(), g.ID, ""))
	})

	t.Run("success concurrently", func(t *testing.T) {
		t.Parallel()
		g := mustMakeUserGroup(t, repo, rand, user.GetID())

		wg := sync.WaitGroup{}
		for range 3 {
			wg.Add(1)
			go func(t *testing.T) {
				defer wg.Done()
				assert.NoError(t, repo.AddUserToGroup(context.TODO(), user.GetID(), g.ID, ""))
			}(t)
		}

		wg.Wait()
	})
}

func TestRepositoryImpl_RemoveUserFromGroup(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)

	g := mustMakeUserGroup(t, repo, rand, user.GetID())
	mustAddUserToGroup(t, repo, user.GetID(), g.ID)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, repo.RemoveUserFromGroup(context.TODO(), uuid.Nil, g.ID), repository.ErrNilID.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, repo.RemoveUserFromGroup(context.TODO(), user.GetID(), g.ID))

		g, err := repo.GetUserGroup(context.TODO(), g.ID)
		require.NoError(t, err)
		assert.False(t, g.IsMember(user.GetID()))

		assert.NoError(t, repo.RemoveUserFromGroup(context.TODO(), user.GetID(), g.ID))
	})
}

func TestRepositoryImpl_RemoveUsersFromGroupConcurrently(t *testing.T) {
	t.Parallel()
	repo, assert, require, user := setupWithUser(t, common3, false)
	g := mustMakeUserGroup(t, repo, rand, user.GetID())
	mustAddUserToGroup(t, repo, user.GetID(), g.ID)

	runConcurrently(2, func(_ int) {
		assert.NoError(repo.RemoveUsersFromGroup(t.Context(), g.ID))
	})

	group, err := repo.GetUserGroup(t.Context(), g.ID)
	require.NoError(err)
	assert.Empty(group.Members)
}

func TestRepositoryImpl_AddUserToGroupAdmin(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)
	user2 := mustMakeUser(t, repo, rand, false)

	g := mustMakeUserGroup(t, repo, rand, user.GetID())

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, repo.AddUserToGroupAdmin(context.TODO(), uuid.Nil, g.ID), repository.ErrNilID.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, repo.AddUserToGroupAdmin(context.TODO(), user2.GetID(), uuid.Must(uuid.NewV4())), repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, repo.AddUserToGroupAdmin(context.TODO(), user2.GetID(), uuid.Must(uuid.NewV7())), repository.ErrNotFound.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, repo.AddUserToGroupAdmin(context.TODO(), user2.GetID(), g.ID))

		g, err := repo.GetUserGroup(context.TODO(), g.ID)
		require.NoError(t, err)
		assert.True(t, g.IsAdmin(user.GetID()))
		assert.True(t, g.IsAdmin(user2.GetID()))

		assert.NoError(t, repo.AddUserToGroupAdmin(context.TODO(), user2.GetID(), g.ID))
	})
}

func TestRepositoryImpl_RemoveUserFromGroupAdminConcurrently(t *testing.T) {
	t.Parallel()
	repo, assert, require, user := setupWithUser(t, common3, false)
	group := mustMakeUserGroup(t, repo, rand, user.GetID())
	admins := []uuid.UUID{user.GetID(), mustMakeUser(t, repo, rand, false).GetID()}
	require.NoError(repo.AddUserToGroupAdmin(t.Context(), admins[1], group.ID))

	errs := make([]error, len(admins))
	runConcurrently(len(admins), func(i int) {
		errs[i] = repo.RemoveUserFromGroupAdmin(t.Context(), admins[i], group.ID)
	})

	assert.ElementsMatch([]error{nil, repository.ErrForbidden}, errs)
	updated, err := repo.GetUserGroup(t.Context(), group.ID)
	require.NoError(err)
	assert.Len(updated.Admins, 1)
}

func TestRepositoryImpl_RemoveUserFromGroupAdmin(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)
	user2 := mustMakeUser(t, repo, rand, false)

	g := mustMakeUserGroup(t, repo, rand, user.GetID())
	require.NoError(t, repo.AddUserToGroupAdmin(context.TODO(), user2.GetID(), g.ID))

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, repo.RemoveUserFromGroupAdmin(context.TODO(), uuid.Nil, g.ID), repository.ErrNilID.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, repo.RemoveUserFromGroupAdmin(context.TODO(), user2.GetID(), uuid.Must(uuid.NewV4())), repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, repo.RemoveUserFromGroupAdmin(context.TODO(), user2.GetID(), uuid.Must(uuid.NewV7())), repository.ErrNotFound.Error())
	})

	t.Run("cannot remove last admin", func(t *testing.T) {
		t.Parallel()
		g2 := mustMakeUserGroup(t, repo, rand, user.GetID())

		assert.EqualError(t, repo.RemoveUserFromGroupAdmin(context.TODO(), user.GetID(), g2.ID), repository.ErrForbidden.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, repo.RemoveUserFromGroupAdmin(context.TODO(), user2.GetID(), g.ID))

		g, err := repo.GetUserGroup(context.TODO(), g.ID)
		require.NoError(t, err)
		assert.True(t, g.IsAdmin(user.GetID()))
		assert.False(t, g.IsAdmin(user2.GetID()))

		assert.NoError(t, repo.RemoveUserFromGroupAdmin(context.TODO(), user2.GetID(), g.ID))
	})
}
