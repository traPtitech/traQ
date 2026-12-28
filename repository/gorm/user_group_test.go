package gorm

import (
	"context"
	"sync"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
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
	if g, err := runInTx(t, repo, func(ctx context.Context) (*model.UserGroup, error) {
		return repo.CreateUserGroup(ctx, a, "", "", user.GetID(), file.ID)
	}); assert.NoError(t, err) {
		assert.NotNil(t, g)
	}

	t.Run("duplicate", func(t *testing.T) {
		t.Parallel()

		_, err := runInTx(t, repo, func(ctx context.Context) (*model.UserGroup, error) {
			return repo.CreateUserGroup(ctx, a, "", "", user.GetID(), file.ID)
		})
		assert.EqualError(t, err, repository.ErrAlreadyExists.Error())
	})
}

func TestRepositoryImpl_UpdateUserGroup(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)
	tx := NewTransactionManager(getDB(repo))

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.UpdateUserGroup(ctx, uuid.Nil, repository.UpdateUserGroupArgs{})
			return err
		}), repository.ErrNilID.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert, require := assertAndRequire(t)
		g := mustMakeUserGroup(t, repo, rand, user.GetID())

		a := random2.AlphaNumeric(20)
		if assert.NoError(tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.UpdateUserGroup(ctx, g.ID, repository.UpdateUserGroupArgs{
				Name:        optional.From(a),
				Description: optional.From(a),
				Type:        optional.From(a),
			})
			return err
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

		assert.NoError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.UpdateUserGroup(ctx, g.ID, repository.UpdateUserGroupArgs{})
			return err
		}))
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.UpdateUserGroup(ctx, uuid.Must(uuid.NewV4()), repository.UpdateUserGroupArgs{})
			return err
		}), repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.UpdateUserGroup(ctx, uuid.Must(uuid.NewV7()), repository.UpdateUserGroupArgs{})
			return err
		}), repository.ErrNotFound.Error())
	})

	t.Run("duplicate", func(t *testing.T) {
		t.Parallel()
		a := random2.AlphaNumeric(20)
		mustMakeUserGroup(t, repo, a, user.GetID())
		g := mustMakeUserGroup(t, repo, rand, user.GetID())

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.UpdateUserGroup(ctx, g.ID, repository.UpdateUserGroupArgs{Name: optional.From(a)})
			return err
		}), repository.ErrAlreadyExists.Error())
	})
}

func TestRepositoryImpl_UpdateUserGroupConcurrently(t *testing.T) {
	t.Parallel()
	repo, assert, require, user := setupWithUser(t, common3, false)
	tx := NewTransactionManager(getDB(repo))
	g := mustMakeUserGroup(t, repo, rand, user.GetID())
	args := []repository.UpdateUserGroupArgs{
		{Description: optional.From("updated")},
		{Type: optional.From("group")},
	}
	runConcurrently(len(args), func(i int) {
		assert.NoError(tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.UpdateUserGroup(ctx, g.ID, args[i])
			return err
		}))
	})
	group, err := repo.GetUserGroup(t.Context(), g.ID)
	require.NoError(err)
	assert.Equal("updated", group.Description)
	assert.Equal("group", group.Type)
}

func TestRepositoryImpl_DeleteUserGroup(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)
	tx := NewTransactionManager(getDB(repo))

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		assert.Error(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			return repo.DeleteUserGroup(ctx, uuid.Nil)
		}))
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			return repo.DeleteUserGroup(ctx, uuid.Must(uuid.NewV4()))
		}), repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			return repo.DeleteUserGroup(ctx, uuid.Must(uuid.NewV7()))
		}), repository.ErrNotFound.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		g := mustMakeUserGroup(t, repo, rand, user.GetID())

		assert.NoError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			return repo.DeleteUserGroup(ctx, g.ID)
		}))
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
	tx := NewTransactionManager(getDB(repo))

	g := mustMakeUserGroup(t, repo, rand, user.GetID())

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.AddUserToGroup(ctx, uuid.Nil, g.ID, "")
			return err
		}), repository.ErrNilID.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.AddUserToGroup(ctx, user.GetID(), g.ID, "")
			return err
		}))

		g, err := repo.GetUserGroup(context.TODO(), g.ID)
		require.NoError(t, err)
		assert.True(t, g.IsMember(user.GetID()))

		assert.NoError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.AddUserToGroup(ctx, user.GetID(), g.ID, "")
			return err
		}))
	})

	t.Run("success concurrently", func(t *testing.T) {
		t.Parallel()
		g := mustMakeUserGroup(t, repo, rand, user.GetID())

		wg := sync.WaitGroup{}
		for range 3 {
			wg.Add(1)
			go func(t *testing.T) {
				defer wg.Done()
				assert.NoError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
					_, err := repo.AddUserToGroup(ctx, user.GetID(), g.ID, "")
					return err
				}))
			}(t)
		}

		wg.Wait()
	})
}

func TestRepositoryImpl_RemoveUserFromGroup(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)
	tx := NewTransactionManager(getDB(repo))

	g := mustMakeUserGroup(t, repo, rand, user.GetID())
	mustAddUserToGroup(t, repo, user.GetID(), g.ID)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.RemoveUserFromGroup(ctx, uuid.Nil, g.ID)
			return err
		}), repository.ErrNilID.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.RemoveUserFromGroup(ctx, user.GetID(), g.ID)
			return err
		}))

		g, err := repo.GetUserGroup(context.TODO(), g.ID)
		require.NoError(t, err)
		assert.False(t, g.IsMember(user.GetID()))

		assert.NoError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.RemoveUserFromGroup(ctx, user.GetID(), g.ID)
			return err
		}))
	})
}

func TestRepositoryImpl_RemoveUsersFromGroupConcurrently(t *testing.T) {
	t.Parallel()
	repo, assert, require, user := setupWithUser(t, common3, false)
	tx := NewTransactionManager(getDB(repo))
	g := mustMakeUserGroup(t, repo, rand, user.GetID())
	mustAddUserToGroup(t, repo, user.GetID(), g.ID)

	runConcurrently(2, func(_ int) {
		assert.NoError(tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.RemoveUsersFromGroup(ctx, g.ID)
			return err
		}))
	})

	group, err := repo.GetUserGroup(t.Context(), g.ID)
	require.NoError(err)
	assert.Empty(group.Members)
}

func TestRepositoryImpl_AddUserToGroupAdmin(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)
	tx := NewTransactionManager(getDB(repo))
	user2 := mustMakeUser(t, repo, rand, false)

	g := mustMakeUserGroup(t, repo, rand, user.GetID())

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.AddUserToGroupAdmin(ctx, uuid.Nil, g.ID)
			return err
		}), repository.ErrNilID.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.AddUserToGroupAdmin(ctx, user2.GetID(), uuid.Must(uuid.NewV4()))
			return err
		}), repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.AddUserToGroupAdmin(ctx, user2.GetID(), uuid.Must(uuid.NewV7()))
			return err
		}), repository.ErrNotFound.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.AddUserToGroupAdmin(ctx, user2.GetID(), g.ID)
			return err
		}))

		g, err := repo.GetUserGroup(context.TODO(), g.ID)
		require.NoError(t, err)
		assert.True(t, g.IsAdmin(user.GetID()))
		assert.True(t, g.IsAdmin(user2.GetID()))

		assert.NoError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.AddUserToGroupAdmin(ctx, user2.GetID(), g.ID)
			return err
		}))
	})
}

func TestRepositoryImpl_RemoveUserFromGroupAdminConcurrently(t *testing.T) {
	t.Parallel()
	repo, assert, require, user := setupWithUser(t, common3, false)
	tx := NewTransactionManager(getDB(repo))
	group := mustMakeUserGroup(t, repo, rand, user.GetID())
	admins := []uuid.UUID{user.GetID(), mustMakeUser(t, repo, rand, false).GetID()}
	require.NoError(tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		_, err := repo.AddUserToGroupAdmin(ctx, admins[1], group.ID)
		return err
	}))

	errs := make([]error, len(admins))
	runConcurrently(len(admins), func(i int) {
		errs[i] = tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.RemoveUserFromGroupAdmin(ctx, admins[i], group.ID)
			return err
		})
	})

	assert.ElementsMatch([]error{nil, repository.ErrForbidden}, errs)
	updated, err := repo.GetUserGroup(t.Context(), group.ID)
	require.NoError(err)
	assert.Len(updated.Admins, 1)
}

func TestRepositoryImpl_RemoveUserFromGroupAdmin(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)
	tx := NewTransactionManager(getDB(repo))
	user2 := mustMakeUser(t, repo, rand, false)

	g := mustMakeUserGroup(t, repo, rand, user.GetID())
	require.NoError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		_, err := repo.AddUserToGroupAdmin(ctx, user2.GetID(), g.ID)
		return err
	}))

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.RemoveUserFromGroupAdmin(ctx, uuid.Nil, g.ID)
			return err
		}), repository.ErrNilID.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.RemoveUserFromGroupAdmin(ctx, user2.GetID(), uuid.Must(uuid.NewV4()))
			return err
		}), repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.RemoveUserFromGroupAdmin(ctx, user2.GetID(), uuid.Must(uuid.NewV7()))
			return err
		}), repository.ErrNotFound.Error())
	})

	t.Run("cannot remove last admin", func(t *testing.T) {
		t.Parallel()
		g2 := mustMakeUserGroup(t, repo, rand, user.GetID())

		assert.EqualError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.RemoveUserFromGroupAdmin(ctx, user.GetID(), g2.ID)
			return err
		}), repository.ErrForbidden.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.RemoveUserFromGroupAdmin(ctx, user2.GetID(), g.ID)
			return err
		}))

		g, err := repo.GetUserGroup(context.TODO(), g.ID)
		require.NoError(t, err)
		assert.True(t, g.IsAdmin(user.GetID()))
		assert.False(t, g.IsAdmin(user2.GetID()))

		assert.NoError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.RemoveUserFromGroupAdmin(ctx, user2.GetID(), g.ID)
			return err
		}))
	})
}

func TestRepositoryImpl_UserGroupRequiresTransaction(t *testing.T) {
	t.Parallel()
	repo, _, require, user := setupWithUser(t, common3, false)
	ctx := t.Context()
	id := user.GetID()
	other := mustMakeUser(t, repo, rand, false).GetID()
	group := mustMakeUserGroup(t, repo, rand, id)
	mustAddUserToGroup(t, repo, id, group.ID)
	name := random2.AlphaNumeric(20)
	_, err := repo.CreateUserGroup(ctx, name, "", "", id, group.Icon)
	require.ErrorIs(err, repository.ErrTransactionRequired)
	_, err = repo.GetUserGroupByName(ctx, name)
	require.ErrorIs(err, repository.ErrNotFound)
	_, err = repo.UpdateUserGroup(ctx, group.ID, repository.UpdateUserGroupArgs{Name: optional.From(name)})
	require.ErrorIs(err, repository.ErrTransactionRequired)
	_, err = repo.AddUserToGroup(ctx, other, group.ID, "")
	require.ErrorIs(err, repository.ErrTransactionRequired)
	_, err = repo.AddUsersToGroup(ctx, []model.UserGroupMember{{GroupID: group.ID, UserID: other}}, group.ID)
	require.ErrorIs(err, repository.ErrTransactionRequired)
	_, err = repo.RemoveUserFromGroup(ctx, id, group.ID)
	require.ErrorIs(err, repository.ErrTransactionRequired)
	_, err = repo.RemoveUsersFromGroup(ctx, group.ID)
	require.ErrorIs(err, repository.ErrTransactionRequired)
	_, err = repo.AddUserToGroupAdmin(ctx, other, group.ID)
	require.ErrorIs(err, repository.ErrTransactionRequired)
	_, err = repo.RemoveUserFromGroupAdmin(ctx, id, group.ID)
	require.ErrorIs(err, repository.ErrTransactionRequired)
	require.ErrorIs(repo.DeleteUserGroup(ctx, group.ID), repository.ErrTransactionRequired)
	got, err := repo.GetUserGroup(ctx, group.ID)
	require.NoError(err)
	require.Equal(group.Name, got.Name)
	require.Equal([]uuid.UUID{id}, got.AdminIDArray())
	require.Len(got.Members, 1)
	require.True(got.IsMember(id))
}

func TestRepositoryImpl_GetUserGroupsWithoutIcon(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)
	g := mustMakeUserGroup(t, repo, rand, user.GetID())
	tx := NewTransactionManager(getDB(repo))
	err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		db, err := repo.(*Repository).RequireTx(ctx)
		if err != nil {
			return err
		}
		// 旧データと同じく icon が NULL のグループを用意する。
		if err := db.Model(&model.UserGroup{ID: g.ID}).UpdateColumn("icon", nil).Error; err != nil {
			return err
		}
		groups, err := repo.GetUserGroupsWithoutIcon(ctx)
		require.NoError(t, err)
		require.Len(t, groups, 1)
		require.Equal(t, g.ID, groups[0].ID)
		require.Equal(t, g.Name, groups[0].Name)
		_, err = repo.UpdateUserGroup(ctx, g.ID, repository.UpdateUserGroupArgs{Icon: optional.From(g.Icon)})
		if err != nil {
			return err
		}
		groups, err = repo.GetUserGroupsWithoutIcon(ctx)
		require.NoError(t, err)
		require.Empty(t, groups)
		return nil
	})
	require.NoError(t, err)
}
