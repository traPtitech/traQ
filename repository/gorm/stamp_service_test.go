package gorm

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/stamp"
	"github.com/traPtitech/traQ/utils/optional"
	random2 "github.com/traPtitech/traQ/utils/random"
)

func TestStampService_UpdateStampEvent(t *testing.T) {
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
			r := stamp.NewService(repo, NewTransactionManager(getDB(repo)), h)
			sub := h.Subscribe(1, event.StampUpdated)

			err := r.Update(context.TODO(), s.ID, tt.args)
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

func TestStampService_DeleteStampEvent(t *testing.T) {
	t.Parallel()
	repo, assert, require := setup(t, common2)
	s := mustMakeStamp(t, repo, rand, uuid.Nil)
	h := hub.New()
	t.Cleanup(h.Close)
	r := stamp.NewService(repo, NewTransactionManager(getDB(repo)), h)
	sub := h.Subscribe(1, event.StampDeleted)

	require.NoError(r.Delete(context.TODO(), s.ID))
	select {
	case ev := <-sub.Receiver:
		assert.Equal(s.ID, ev.Fields["stamp_id"])
	default:
		t.Fatal("stamp deletion event was not published")
	}

	_, err := r.Get(context.TODO(), s.ID)
	assert.ErrorIs(err, stamp.ErrNotFound)

	// 削除済みのスタンプを再度削除してもイベントは発行されない。
	assert.ErrorIs(r.Delete(context.TODO(), s.ID), stamp.ErrNotFound)
	select {
	case ev := <-sub.Receiver:
		t.Fatalf("unexpected event: %v", ev)
	default:
	}
}

func TestStampServiceWithinTransaction(t *testing.T) {
	repo, _, require := setup(t, common2)
	ctx := t.Context()
	fid := mustMakeDummyFile(t, repo, false).ID
	name := "stamp_" + random2.AlphaNumeric(20)
	args := stamp.CreateArgs{Name: name, FileID: fid}
	id := uuid.Must(uuid.NewV7())
	_, err := repo.CreateStamp(ctx, repository.CreateStampArgs(args))
	require.ErrorIs(err, repository.ErrTransactionRequired)
	_, err = repo.UpdateStamp(ctx, id, repository.UpdateStampArgs{})
	require.ErrorIs(err, repository.ErrTransactionRequired)
	require.ErrorIs(repo.DeleteStamp(ctx, id), repository.ErrTransactionRequired)
	tx := NewTransactionManager(getDB(repo))
	h := hub.New()
	defer h.Close()
	svc := stamp.NewService(repo, tx, h)
	sub := h.Subscribe(8, event.StampCreated, event.StampUpdated, event.StampDeleted)
	// 一覧キャッシュを温め、TX 内の変更が外に出ないことを確認する。
	before, err := svc.List(ctx, stamp.All)
	require.NoError(err)
	rollback := errors.New("rollback")
	err = tx.WithinTransaction(ctx, func(inner context.Context) error {
		created, err := svc.Create(inner, args)
		require.NoError(err)
		id = created.ID
		found, err := svc.GetByName(inner, name)
		require.NoError(err)
		require.Equal(id, found.ID)
		ok, err := svc.Exists(inner, id)
		require.NoError(err)
		require.True(ok)
		require.NoError(repo.ExistStamps(inner, []uuid.UUID{id, id}))
		require.Error(repo.ExistStamps(ctx, []uuid.UUID{id}))
		list, err := svc.List(inner, stamp.All)
		require.NoError(err)
		require.Len(list.Value(), len(before.Value())+1)
		outside, err := svc.List(ctx, stamp.All)
		require.NoError(err)
		require.Same(before, outside)
		return rollback
	})
	require.ErrorIs(err, rollback)
	require.Empty(sub.Receiver)
	unchanged, err := svc.List(ctx, stamp.All)
	require.NoError(err)
	require.Same(before, unchanged)
	_, err = svc.Get(ctx, id)
	require.ErrorIs(err, stamp.ErrNotFound)

	created, err := svc.Create(ctx, args)
	require.NoError(err)
	id = created.ID
	cached, err := svc.Get(ctx, id)
	require.NoError(err)
	require.Equal(name, cached.Name)
	list, err := svc.List(ctx, stamp.All)
	require.NoError(err)
	require.Len(list.Value(), len(before.Value())+1)
	require.NoError(svc.Update(ctx, id, stamp.UpdateArgs{Name: optional.From(name)}))
	unchanged, err = svc.List(ctx, stamp.All)
	require.NoError(err)
	require.Same(list, unchanged)
	require.Len(sub.Receiver, 1)
	ev := <-sub.Receiver
	require.Equal(event.StampCreated, ev.Name)
	require.Equal(id, ev.Fields["stamp_id"])
	newName := "stamp_" + random2.AlphaNumeric(20)
	err = tx.WithinTransaction(ctx, func(inner context.Context) error {
		require.NoError(svc.Update(inner, id, stamp.UpdateArgs{Name: optional.From(newName)}))
		inside, err := svc.Get(inner, id)
		require.NoError(err)
		require.Equal(newName, inside.Name)
		require.NoError(svc.Delete(inner, id))
		_, err = svc.Get(inner, id)
		require.ErrorIs(err, stamp.ErrNotFound)
		require.Error(repo.ExistStamps(inner, []uuid.UUID{id}))
		outside, err := svc.Get(ctx, id)
		require.NoError(err)
		require.Same(cached, outside)
		require.Empty(sub.Receiver)
		return nil
	})
	require.NoError(err)
	require.Len(sub.Receiver, 2)
	require.Equal(event.StampUpdated, (<-sub.Receiver).Name)
	require.Equal(event.StampDeleted, (<-sub.Receiver).Name)
	_, err = svc.Get(ctx, id)
	require.ErrorIs(err, stamp.ErrNotFound)
	after, err := svc.List(ctx, stamp.All)
	require.NoError(err)
	require.Len(after.Value(), len(before.Value()))
}
