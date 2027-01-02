package gorm

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/stamp"
	"github.com/traPtitech/traQ/utils/optional"
	random2 "github.com/traPtitech/traQ/utils/random"
)

func TestRepositoryImpl_CreateStamp(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common2, false)

	fid := mustMakeDummyFile(t, repo, false).ID

	t.Run("nil file id", func(t *testing.T) {
		t.Parallel()

		_, err := createStampInTx(t, repo, repository.CreateStampArgs{Name: "stamp_" + random2.AlphaNumeric(20), FileID: uuid.Nil, CreatorID: user.GetID()})
		assert.Error(t, err)
	})

	t.Run("invalid name", func(t *testing.T) {
		t.Parallel()

		_, err := createStampInTx(t, repo, repository.CreateStampArgs{Name: "あ", FileID: fid, CreatorID: user.GetID()})
		assert.Error(t, err)
	})

	t.Run("file not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		_, err := createStampInTx(t, repo, repository.CreateStampArgs{Name: "stamp_" + random2.AlphaNumeric(20), FileID: uuid.Must(uuid.NewV4()), CreatorID: user.GetID()})
		assert.Error(t, err)
	})

	t.Run("file not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		_, err := createStampInTx(t, repo, repository.CreateStampArgs{Name: "stamp_" + random2.AlphaNumeric(20), FileID: uuid.Must(uuid.NewV7()), CreatorID: user.GetID()})
		assert.Error(t, err)
	})

	t.Run("duplicate name", func(t *testing.T) {
		t.Parallel()
		s := mustMakeStamp(t, repo, rand, uuid.Nil)

		_, err := createStampInTx(t, repo, repository.CreateStampArgs{Name: s.Name, FileID: fid, CreatorID: user.GetID()})
		assert.Error(t, err)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		name := "stamp_" + random2.AlphaNumeric(20)
		s, err := createStampInTx(t, repo, repository.CreateStampArgs{Name: name, FileID: fid, CreatorID: user.GetID()})
		if assert.NoError(err) {
			assert.NotEmpty(s.ID)
			assert.Equal(name, s.Name)
			assert.Equal(fid, s.FileID)
			assert.Equal(user.GetID(), s.CreatorID)
			assert.NotEmpty(s.CreatedAt)
			assert.NotEmpty(s.UpdatedAt)
			assert.False(s.DeletedAt.Valid)
		}
	})
}

func TestRepositoryImpl_UpdateStamp(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common2)

	s := mustMakeStamp(t, repo, rand, uuid.Nil)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, updateStampInTx(t, repo, uuid.Nil, repository.UpdateStampArgs{}), repository.ErrNilID.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, updateStampInTx(t, repo, uuid.Must(uuid.NewV4()), repository.UpdateStampArgs{}), repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, updateStampInTx(t, repo, uuid.Must(uuid.NewV7()), repository.UpdateStampArgs{}), repository.ErrNotFound.Error())
	})

	t.Run("no change", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, updateStampInTx(t, repo, s.ID, repository.UpdateStampArgs{}))
	})

	t.Run("invalid name", func(t *testing.T) {
		t.Parallel()

		assert.Error(t, updateStampInTx(t, repo, s.ID, repository.UpdateStampArgs{Name: optional.From("あ")}))
	})

	t.Run("duplicate name", func(t *testing.T) {
		t.Parallel()
		s2 := mustMakeStamp(t, repo, rand, uuid.Nil)

		assert.Error(t, updateStampInTx(t, repo, s.ID, repository.UpdateStampArgs{Name: optional.From(s2.Name)}))
	})

	t.Run("nil file id", func(t *testing.T) {
		t.Parallel()

		assert.Error(t, updateStampInTx(t, repo, s.ID, repository.UpdateStampArgs{FileID: optional.From(uuid.Nil)}))
	})

	t.Run("file not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		assert.Error(t, updateStampInTx(t, repo, s.ID, repository.UpdateStampArgs{FileID: optional.From(uuid.Must(uuid.NewV4()))}))
	})

	t.Run("file not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		assert.Error(t, updateStampInTx(t, repo, s.ID, repository.UpdateStampArgs{FileID: optional.From(uuid.Must(uuid.NewV7()))}))
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert, require := assertAndRequire(t)

		s := mustMakeStamp(t, repo, rand, uuid.Nil)
		newFile := mustMakeDummyFile(t, repo, false).ID
		newName := "stamp_" + random2.AlphaNumeric(20)

		if assert.NoError(updateStampInTx(t, repo, s.ID, repository.UpdateStampArgs{
			Name:      optional.From(newName),
			FileID:    optional.From(newFile),
			CreatorID: optional.From(uuid.Nil),
		})) {
			a, err := repo.GetStamp(context.TODO(), s.ID)
			require.NoError(err)
			assert.Equal(newFile, a.FileID)
			assert.Equal(newName, a.Name)
		}
	})
}

func TestRepositoryImpl_GetStamp(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common2)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetStamp(context.TODO(), uuid.Nil)
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetStamp(context.TODO(), uuid.Must(uuid.NewV4()))
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetStamp(context.TODO(), uuid.Must(uuid.NewV7()))
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		a := mustMakeStamp(t, repo, rand, uuid.Nil)

		s, err := repo.GetStamp(context.TODO(), a.ID)
		if assert.NoError(err) {
			assert.Equal(a.ID, s.ID)
			assert.Equal(a.Name, s.Name)
			assert.Equal(a.FileID, s.FileID)
			assert.Equal(a.CreatorID, s.CreatorID)
		}
	})
}

func TestRepositoryImpl_DeleteStamp(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common2)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, deleteStampInTx(t, repo, uuid.Nil), repository.ErrNilID.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, deleteStampInTx(t, repo, uuid.Must(uuid.NewV4())), repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		assert.EqualError(t, deleteStampInTx(t, repo, uuid.Must(uuid.NewV7())), repository.ErrNotFound.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		s := mustMakeStamp(t, repo, rand, uuid.Nil)
		if assert.NoError(deleteStampInTx(t, repo, s.ID)) {
			_, err := repo.GetStamp(context.TODO(), s.ID)
			assert.EqualError(err, repository.ErrNotFound.Error())
		}
	})
}

func TestRepositoryImpl_GetAllStampsWithThumbnail(t *testing.T) {
	t.Parallel()
	repo, assert, require := setup(t, ex1)

	n := 10

	for range 10 {
		mustMakeStamp(t, repo, rand, uuid.Nil)
	}
	for range 10 {
		stamp := mustMakeStamp(t, repo, rand, uuid.Nil)
		err := deleteFileMeta(t, repo, stamp.FileID)
		require.NoError(err)
	}

	t.Run("without thumbnail", func(t *testing.T) {
		t.Parallel()
		stamps, err := repo.GetAllStampsWithThumbnail(context.TODO(), repository.StampTypeAll)
		if !assert.NoError(err) {
			t.FailNow()
		}
		assert.Len(stamps.Value(), n*2)
		cnt := 0
		for _, s := range stamps.Value() {
			if !s.HasThumbnail {
				cnt++
			}
		}
		assert.Equal(n, cnt)
	})
	t.Run("with thumbnail", func(t *testing.T) {
		t.Parallel()
		stamps, err := repo.GetAllStampsWithThumbnail(context.TODO(), repository.StampTypeAll)
		if !assert.NoError(err) {
			t.FailNow()
		}
		assert.Len(stamps.Value(), n*2)
		cnt := 0
		for _, s := range stamps.Value() {
			if s.HasThumbnail {
				cnt++
			}
		}
		assert.Equal(n, cnt)
	})
}

func TestRepositoryImpl_StampExists(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common2)

	s := mustMakeStamp(t, repo, rand, uuid.Nil)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		ok, err := repo.StampExists(context.TODO(), uuid.Nil)
		if assert.NoError(t, err) {
			assert.False(t, ok)
		}
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		ok, err := repo.StampExists(context.TODO(), uuid.Must(uuid.NewV4()))
		if assert.NoError(t, err) {
			assert.False(t, ok)
		}
	})
	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		ok, err := repo.StampExists(context.TODO(), uuid.Must(uuid.NewV7()))
		if assert.NoError(t, err) {
			assert.False(t, ok)
		}
	})

	t.Run("found", func(t *testing.T) {
		t.Parallel()

		ok, err := repo.StampExists(context.TODO(), s.ID)
		if assert.NoError(t, err) {
			assert.True(t, ok)
		}
	})
}

func TestRepositoryImpl_ExistStamps(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common2)

	stampIDs := make([]uuid.UUID, 0, 10)

	for range 10 {
		s := mustMakeStamp(t, repo, rand, uuid.Nil)
		stampIDs = append(stampIDs, s.ID)
	}

	t.Run("argument err(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		stampIDsCopy := make([]uuid.UUID, len(stampIDs), cap(stampIDs))
		_ = copy(stampIDsCopy, stampIDs)
		if assert.True(len(stampIDsCopy) > 0) {
			stampIDsCopy[0] = uuid.Must(uuid.NewV4())
		}
		assert.Error(repo.ExistStamps(context.TODO(), stampIDsCopy))
	})
	t.Run("argument err(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		stampIDsCopy := make([]uuid.UUID, len(stampIDs), cap(stampIDs))
		_ = copy(stampIDsCopy, stampIDs)
		if assert.True(len(stampIDsCopy) > 0) {
			stampIDsCopy[0] = uuid.Must(uuid.NewV7())
		}
		assert.Error(repo.ExistStamps(context.TODO(), stampIDsCopy))
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.NoError(repo.ExistStamps(context.TODO(), stampIDs))
	})
}

func TestRepositoryImpl_GetUserStampHistory(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common2, false)
	user1 := mustMakeUser(t, repo, rand, false)

	message := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	stamp1 := mustMakeStamp(t, repo, rand, uuid.Nil)
	stamp2 := mustMakeStamp(t, repo, rand, uuid.Nil)
	stamp3 := mustMakeStamp(t, repo, rand, uuid.Nil)
	mustAddMessageStamp(t, repo, message.ID, stamp1.ID, user.GetID())
	mustAddMessageStamp(t, repo, message.ID, stamp3.ID, user.GetID())
	mustAddMessageStamp(t, repo, message.ID, stamp2.ID, user.GetID())
	mustAddMessageStamp(t, repo, message.ID, stamp2.ID, user1.GetID())
	mustAddMessageStamp(t, repo, message.ID, stamp3.ID, user1.GetID())

	t.Run("Nil id", func(t *testing.T) {
		t.Parallel()
		ms, err := repo.GetUserStampHistory(context.TODO(), uuid.Nil, 0)
		if assert.NoError(t, err) {
			assert.Empty(t, ms)
		}
	})

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		ms, err := repo.GetUserStampHistory(context.TODO(), user.GetID(), -1)
		if assert.NoError(t, err) && assert.Len(t, ms, 3) {
			assert.Equal(t, ms[0].StampID, stamp2.ID)
			assert.Equal(t, ms[1].StampID, stamp3.ID)
			assert.Equal(t, ms[2].StampID, stamp1.ID)
		}
	})

	t.Run("Success (Limit 1)", func(t *testing.T) {
		t.Parallel()
		ms, err := repo.GetUserStampHistory(context.TODO(), user.GetID(), 1)
		if assert.NoError(t, err) && assert.Len(t, ms, 1) {
			assert.Equal(t, ms[0].StampID, stamp2.ID)
		}
	})
}

func TestRepositoryImpl_GetUserStampRecommendations(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common2, false)

	message1 := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	message2 := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	stamp1 := mustMakeStamp(t, repo, rand, uuid.Nil)
	stamp2 := mustMakeStamp(t, repo, rand, uuid.Nil)
	stamp3 := mustMakeStamp(t, repo, rand, uuid.Nil)
	mustAddMessageStamp(t, repo, message1.ID, stamp3.ID, user.GetID())
	mustAddMessageStamp(t, repo, message1.ID, stamp2.ID, user.GetID())
	mustAddMessageStamp(t, repo, message1.ID, stamp1.ID, user.GetID())
	mustAddMessageStamp(t, repo, message2.ID, stamp1.ID, user.GetID())

	repoImpl := repo.(*Repository)
	repoImpl.db.Model(&model.MessageStamp{}).
		Where(
			"message_id = ? AND stamp_id = ? AND user_id = ?",
			message1.ID, stamp3.ID, user.GetID()).
		Update("updated_at", time.Now().AddDate(0, 0, -1))

	t.Run("Nil id", func(t *testing.T) {
		t.Parallel()
		ms, err := repo.GetUserStampRecommendations(context.TODO(), uuid.Nil, 0)
		if assert.NoError(t, err) {
			assert.Empty(t, ms)
		}
	})

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		ms, err := repo.GetUserStampRecommendations(context.TODO(), user.GetID(), -1)
		if assert.NoError(t, err) && assert.Len(t, ms, 3) {
			assert.Equal(t, stamp1.ID, ms[0].StampID)
			assert.Equal(t, stamp2.ID, ms[1].StampID)
			assert.Equal(t, stamp3.ID, ms[2].StampID)
		}
	})

	t.Run("Success (Limit 1)", func(t *testing.T) {
		t.Parallel()
		ms, err := repo.GetUserStampRecommendations(context.TODO(), user.GetID(), 1)
		if assert.NoError(t, err) && assert.Len(t, ms, 1) {
			assert.Equal(t, stamp1.ID, ms[0].StampID)
		}
	})
}

func TestGormRepository_GetStampStats(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetStampStats(context.TODO(), uuid.Nil)
		assert.Error(t, err)
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetStampStats(context.TODO(), uuid.Must(uuid.NewV4()))
		assert.ErrorIs(t, err, repository.ErrNotFound)
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetStampStats(context.TODO(), uuid.Must(uuid.NewV7()))
		assert.ErrorIs(t, err, repository.ErrNotFound)
	})

	t.Run("no message stamps", func(t *testing.T) {
		t.Parallel()

		user := mustMakeUser(t, repo, rand, false)
		stamp := mustMakeStamp(t, repo, rand, user.GetID())

		stats, err := repo.GetStampStats(context.TODO(), stamp.ID)
		if assert.NoError(t, err) {
			assert.EqualValues(t, 0, stats.Count)
			assert.EqualValues(t, 0, stats.TotalCount)
		}
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		channel := mustMakeChannel(t, repo, rand)
		user := mustMakeUser(t, repo, rand, false)
		stamp := mustMakeStamp(t, repo, rand, user.GetID())

		messages := make([]*model.Message, 15)

		for i := range 15 {
			messages[i] = mustMakeMessage(t, repo, user.GetID(), channel.ID)
		}

		for i := range 15 {
			for range 3 {
				mustAddMessageStamp(t, repo, messages[i].ID, stamp.ID, user.GetID())
			}
		}

		stats, err := repo.GetStampStats(context.TODO(), stamp.ID)
		if assert.NoError(t, err) {
			assert.EqualValues(t, 15, stats.Count)
			assert.EqualValues(t, 45, stats.TotalCount)
		}
	})

}

func createStampInTx(t *testing.T, repo repository.Repository, args repository.CreateStampArgs) (*model.Stamp, error) {
	t.Helper()
	var result *model.Stamp
	tx := NewTxManager(getDB(repo))
	err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		var err error
		result, err = repo.CreateStamp(ctx, args)

		return err
	})
	return result, err
}

func updateStampInTx(t *testing.T, repo repository.Repository, id uuid.UUID, args repository.UpdateStampArgs) error {
	t.Helper()
	tx := NewTxManager(getDB(repo))
	return tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		_, err := repo.UpdateStamp(ctx, id, args)

		return err
	})
}

func deleteStampInTx(t *testing.T, repo repository.Repository, id uuid.UUID) error {
	t.Helper()
	tx := NewTxManager(getDB(repo))
	return tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		if err := repo.DeleteStamp(ctx, id); err != nil {
			return err
		}

		return nil
	})
}

func TestStampUsecase_UpdateStampEvent(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common2)
	newFileID := mustMakeDummyFile(t, repo, false).ID
	creatorID := mustMakeUser(t, repo, rand, false).GetID()
	newCreatorID := mustMakeUser(t, repo, rand, false).GetID()

	for _, tt := range []struct {
		name      string
		args      stamp.UpdateArgs
		wantEvent bool
		wantError bool
	}{
		{name: "name", args: stamp.UpdateArgs{Name: optional.From("stamp_" + random2.AlphaNumeric(20))}, wantEvent: true},
		{name: "file", args: stamp.UpdateArgs{FileID: optional.From(newFileID)}, wantEvent: true},
		{name: "creator", args: stamp.UpdateArgs{CreatorID: optional.From(newCreatorID)}, wantEvent: true},
		{name: "system stamp", args: stamp.UpdateArgs{CreatorID: optional.From(uuid.Nil)}, wantEvent: true},
		{name: "no change"},
		{name: "invalid name", args: stamp.UpdateArgs{Name: optional.From("あ")}, wantError: true},
		{name: "invalid file", args: stamp.UpdateArgs{
			Name:   optional.From("stamp_" + random2.AlphaNumeric(20)),
			FileID: optional.From(uuid.Nil),
		}, wantError: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert, require := assertAndRequire(t)
			s := mustMakeStamp(t, repo, rand, creatorID)
			h := hub.New()
			t.Cleanup(h.Close)
			r := stamp.NewUsecase(repo, NewTxManager(getDB(repo)), h)
			sub := h.Subscribe(1, event.StampUpdated)

			err := r.Update(t.Context(), s.ID, tt.args)
			if tt.wantError {
				require.Error(err)
			} else {
				require.NoError(err)
			}
			if !tt.wantEvent {
				select {
				case ev := <-sub.Receiver:
					t.Fatalf("unexpected event: %v", ev)
				default:
				}
				return
			}

			select {
			case ev := <-sub.Receiver:
				assert.Equal(s.ID, ev.Fields["stamp_id"])
				updatedStamp, ok := ev.Fields["stamp"].(*model.Stamp)
				require.True(ok, "event must contain the updated stamp")
				assert.Equal(s.ID, updatedStamp.ID)
				wantName, wantFileID, wantCreatorID := s.Name, s.FileID, s.CreatorID
				if tt.args.Name.Valid {
					wantName = tt.args.Name.V
				}
				if tt.args.FileID.Valid {
					wantFileID = tt.args.FileID.V
				}
				if tt.args.CreatorID.Valid {
					wantCreatorID = tt.args.CreatorID.V
				}
				assert.Equal(wantName, updatedStamp.Name)
				assert.Equal(wantFileID, updatedStamp.FileID)
				assert.Equal(wantCreatorID, updatedStamp.CreatorID)
			default:
				t.Fatal("stamp update event was not published")
			}
		})
	}
}

func TestStampUsecase_DeleteStampEvent(t *testing.T) {
	t.Parallel()
	repo, assert, require := setup(t, common2)
	s := mustMakeStamp(t, repo, rand, uuid.Nil)
	h := hub.New()
	t.Cleanup(h.Close)
	r := stamp.NewUsecase(repo, NewTxManager(getDB(repo)), h)
	sub := h.Subscribe(1, event.StampDeleted)

	require.NoError(r.Delete(t.Context(), s.ID))
	select {
	case ev := <-sub.Receiver:
		assert.Equal(s.ID, ev.Fields["stamp_id"])
	default:
		t.Fatal("stamp deletion event was not published")
	}

	_, err := r.Get(t.Context(), s.ID)
	assert.ErrorIs(err, stamp.ErrNotFound)

	// 削除済みのスタンプを再度削除してもイベントは発行されない。
	assert.ErrorIs(r.Delete(t.Context(), s.ID), stamp.ErrNotFound)
	select {
	case ev := <-sub.Receiver:
		t.Fatalf("unexpected event: %v", ev)
	default:
	}
}
