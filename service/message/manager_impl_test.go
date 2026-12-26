package message

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel/mock_channel"
	"github.com/traPtitech/traQ/utils/optional"
)

func setupM(ctrl *gomock.Controller) (Manager, *mock_channel.MockManager, *Repo, *mock_channel.MockTree) {
	cm := mock_channel.NewMockManager(ctrl)
	tree := mock_channel.NewMockTree(ctrl)
	cm.EXPECT().PublicChannelTree(gomock.Any()).Return(tree).AnyTimes()
	repo := NewMockRepo(ctrl)
	m, _ := NewMessageManager(repo, cm, zap.NewNop())
	return m, cm, repo, tree
}

func TestManager_Get(t *testing.T) {
	t.Parallel()

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, _, _, _ := setupM(ctrl)

		_, err := m.Get(context.TODO(), uuid.Nil)
		assert.EqualError(t, err, ErrNotFound.Error())
	})

	t.Run("found", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, _, repo, _ := setupM(ctrl)

		msg := &model.Message{
			ID:        uuid.NewV3(uuid.Nil, "m1"),
			UserID:    uuid.NewV3(uuid.Nil, "u1"),
			ChannelID: uuid.NewV3(uuid.Nil, "c1"),
			Text:      "test",
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
			Stamps:    []model.MessageStamp{},
			Pin:       nil,
		}
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), msg.ID).
			Return(msg, nil).
			Times(1)

		result, err := m.Get(context.TODO(), msg.ID)
		if assert.NoError(t, err) {
			assert.EqualValues(t, msg.ID, result.GetID())
			assert.EqualValues(t, msg.ChannelID, result.GetChannelID())
			assert.EqualValues(t, msg.UserID, result.GetUserID())
			assert.EqualValues(t, msg.Text, result.GetText())
			assert.EqualValues(t, msg.CreatedAt, result.GetCreatedAt())
			assert.EqualValues(t, msg.UpdatedAt, result.GetUpdatedAt())
			assert.EqualValues(t, msg.Pin, result.GetPin())
			assert.EqualValues(t, msg.Stamps, result.GetStamps())
		}

		// キャッシュからもう一度
		result, err = m.Get(context.TODO(), msg.ID)
		if assert.NoError(t, err) {
			assert.EqualValues(t, msg.ID, result.GetID())
			assert.EqualValues(t, msg.ChannelID, result.GetChannelID())
			assert.EqualValues(t, msg.UserID, result.GetUserID())
			assert.EqualValues(t, msg.Text, result.GetText())
			assert.EqualValues(t, msg.CreatedAt, result.GetCreatedAt())
			assert.EqualValues(t, msg.UpdatedAt, result.GetUpdatedAt())
			assert.EqualValues(t, msg.Pin, result.GetPin())
			assert.EqualValues(t, msg.Stamps, result.GetStamps())
		}
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, _, repo, _ := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(nil, repository.ErrNotFound).
			Times(1)

		_, err := m.Get(context.TODO(), id)
		assert.EqualError(t, err, ErrNotFound.Error())
	})
}

func TestManager_Create(t *testing.T) {
	t.Parallel()
	const content = "content"

	t.Run("channel archived", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, _, tree := setupM(ctrl)

		cid := uuid.NewV3(uuid.Nil, "c1")
		cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
		tree.EXPECT().IsArchivedChannel(cid).Return(true).Times(1)

		_, err := m.Create(context.TODO(), cid, uuid.NewV3(uuid.Nil, "u1"), content)
		assert.EqualError(t, err, ErrChannelArchived.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, tree := setupM(ctrl)

		cid := uuid.NewV3(uuid.Nil, "c1")
		uid := uuid.NewV3(uuid.Nil, "u1")
		cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
		tree.EXPECT().IsArchivedChannel(cid).Return(false).Times(1)
		repo.MockMessageRepository.
			EXPECT().
			CreateMessage(gomock.Any(), uid, cid, content).
			Return(&model.Message{ID: uuid.NewV3(uuid.Nil, "m1"), UserID: uid, ChannelID: cid, Text: content}, nil).
			Times(1)

		msg, err := m.Create(context.TODO(), cid, uid, content)
		if assert.NoError(t, err) {
			assert.EqualValues(t, cid, msg.GetChannelID())
			assert.EqualValues(t, uid, msg.GetUserID())
			assert.EqualValues(t, content, msg.GetText())
		}

		// キャッシュに取得
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), msg.GetID()).
			Return(msg.(*message).Model, nil).
			Times(1)
		result, err := m.Get(context.TODO(), msg.GetID())
		if assert.NoError(t, err) {
			assert.EqualValues(t, msg.GetID(), result.GetID())
			assert.EqualValues(t, cid, result.GetChannelID())
			assert.EqualValues(t, uid, result.GetUserID())
			assert.EqualValues(t, content, result.GetText())
		}

		// キャッシュからもう一度
		result, err = m.Get(context.TODO(), msg.GetID())
		if assert.NoError(t, err) {
			assert.EqualValues(t, msg.GetID(), result.GetID())
			assert.EqualValues(t, cid, result.GetChannelID())
			assert.EqualValues(t, uid, result.GetUserID())
			assert.EqualValues(t, content, result.GetText())
		}
	})
}

func fileEmbed(id uuid.UUID) string {
	return fmt.Sprintf(`!{"raw":"file","type":"file","id":"%s"}`, id.String())
}

func citationEmbed(id uuid.UUID) string {
	return fmt.Sprintf(`!{"raw":"message","type":"message","id":"%s"}`, id.String())
}

func TestManager_GetTimeline(t *testing.T) {
	t.Parallel()
	const content = "content"

	t.Run("without attachments and quotes", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, _, repo, _ := setupM(ctrl)

		cid := uuid.NewV3(uuid.Nil, "c1")
		uid := uuid.NewV3(uuid.Nil, "u1")
		mid := uuid.NewV3(uuid.Nil, "m1")

		msg := &model.Message{
			ID:        mid,
			ChannelID: cid,
			Text:      content,
		}

		q := repository.MessagesQuery{
			User:    uid,
			Channel: cid,
		}

		repo.MockMessageRepository.EXPECT().GetMessages(gomock.Any(), q).DoAndReturn(func(_ context.Context, mq repository.MessagesQuery) ([]*model.Message, bool, error) {
			assert.Equal(t, cid, mq.Channel)
			return []*model.Message{msg}, true, nil
		}).Times(1)

		tl, err := m.GetTimeline(context.TODO(), TimelineQuery{
			User:               uid,
			Channel:            cid,
			IncludeAttachments: false,
			IncludeQuotes:      false,
		}, uid)

		if assert.NoError(t, err) {
			assert.True(t, tl.HasMore())
			records := tl.Records()
			if assert.Len(t, records, 1) {
				assert.Equal(t, msg.ID, records[0].Model.Message.ID)
				assert.Equal(t, msg.Text, records[0].Model.Message.Text)
			}
		}
	})

	t.Run("attachments only", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, _, repo, _ := setupM(ctrl)

		cid := uuid.NewV3(uuid.Nil, "c1")
		uid := uuid.NewV3(uuid.Nil, "u1")
		mid := uuid.NewV3(uuid.Nil, "m1")
		fid := uuid.NewV3(uuid.Nil, "f1")

		fm := &model.FileMeta{
			ID: fid,
		}

		msg := &model.Message{
			ID:        mid,
			ChannelID: cid,
			Text:      fileEmbed(fid),
		}

		q1 := repository.MessagesQuery{
			User:    uid,
			Channel: cid,
		}

		q2 := repository.FilesQuery{
			IDIn: optional.From([]uuid.UUID{fid}),
			Type: model.FileTypeUserFile,
		}

		repo.MockMessageRepository.EXPECT().GetMessages(gomock.Any(), q1).DoAndReturn(func(_ context.Context, mq repository.MessagesQuery) ([]*model.Message, bool, error) {
			assert.Equal(t, cid, mq.Channel)
			return []*model.Message{msg}, true, nil
		}).Times(1)

		repo.MockFileRepository.EXPECT().IsFileAccessible(gomock.Any(), fid, uid).Return(true, nil).Times(1)

		repo.MockFileRepository.EXPECT().GetFileMetas(gomock.Any(), q2).Return([]*model.FileMeta{fm}, true, nil).Times(1)

		tl, err := m.GetTimeline(context.TODO(), TimelineQuery{
			User:               uid,
			Channel:            cid,
			IncludeAttachments: true,
			IncludeQuotes:      false,
		}, uid)

		if assert.NoError(t, err) {
			assert.True(t, tl.HasMore())
			records := tl.Records()
			if assert.Len(t, records, 1) {
				if assert.Len(t, records[0].Model.Attachments, 1) {
					assert.Equal(t, fm, records[0].Model.Attachments[0])
				}
			}
		}
	})

	t.Run("attachments not found", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, _, repo, _ := setupM(ctrl)

		cid := uuid.NewV3(uuid.Nil, "c1")
		uid := uuid.NewV3(uuid.Nil, "u1")
		mid := uuid.NewV3(uuid.Nil, "m1")
		fid := uuid.NewV3(uuid.Nil, "f1")

		msg := &model.Message{
			ID:        mid,
			ChannelID: cid,
			Text:      fileEmbed(fid),
		}

		q := repository.MessagesQuery{
			User:    uid,
			Channel: cid,
		}

		repo.MockMessageRepository.EXPECT().GetMessages(gomock.Any(), q).DoAndReturn(func(_ context.Context, mq repository.MessagesQuery) ([]*model.Message, bool, error) {
			assert.Equal(t, cid, mq.Channel)
			return []*model.Message{msg}, true, nil
		}).Times(1)

		repo.MockFileRepository.EXPECT().IsFileAccessible(gomock.Any(), fid, uid).Return(false, ErrNotFound).Times(1)

		tl, err := m.GetTimeline(context.TODO(), TimelineQuery{
			User:               uid,
			Channel:            cid,
			IncludeAttachments: true,
			IncludeQuotes:      false,
		}, uid)

		if assert.NoError(t, err) {
			assert.True(t, tl.HasMore())
			records := tl.Records()
			if assert.Len(t, records, 1) {
				assert.Len(t, records[0].Model.Attachments, 0)
			}
		}
	})

	t.Run("quotes only", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, _ := setupM(ctrl)

		cid := uuid.NewV3(uuid.Nil, "c1")
		qcid := uuid.NewV3(uuid.Nil, "c2")
		uid := uuid.NewV3(uuid.Nil, "u1")
		mid := uuid.NewV3(uuid.Nil, "m1")
		qid := uuid.NewV3(uuid.Nil, "m2")

		quote := &model.Message{
			ID:        qid,
			ChannelID: qcid,
			Text:      content,
		}

		qm := &QuotedMessage{
			Message: *quote,
		}

		msg := &model.Message{
			ID:        mid,
			ChannelID: cid,
			Text:      citationEmbed(qid),
		}

		q1 := repository.MessagesQuery{
			User:    uid,
			Channel: cid,
		}

		q2 := repository.MessagesQuery{
			IDIn: optional.From([]uuid.UUID{qid}),
			User: uid,
		}

		repo.MockMessageRepository.EXPECT().GetMessages(gomock.Any(), q1).DoAndReturn(func(_ context.Context, mq repository.MessagesQuery) ([]*model.Message, bool, error) {
			assert.Equal(t, cid, mq.Channel)
			return []*model.Message{msg}, true, nil
		}).Times(1)

		repo.MockMessageRepository.EXPECT().GetMessages(gomock.Any(), q2).Return([]*model.Message{quote}, true, nil).Times(1)

		cm.EXPECT().IsChannelAccessibleToUser(gomock.Any(), uid, qcid).Return(true, nil).Times(1)

		tl, err := m.GetTimeline(context.TODO(), TimelineQuery{
			User:               uid,
			Channel:            cid,
			IncludeAttachments: false,
			IncludeQuotes:      true,
		}, uid)

		if assert.NoError(t, err) {
			assert.True(t, tl.HasMore())
			records := tl.Records()
			if assert.Len(t, records, 1) {
				if assert.Len(t, records[0].Model.Quotes, 1) {
					assert.Equal(t, qm, records[0].Model.Quotes[0])
				}
			}
		}
	})

	t.Run("quotes not found", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, _, repo, _ := setupM(ctrl)

		cid := uuid.NewV3(uuid.Nil, "c1")
		uid := uuid.NewV3(uuid.Nil, "u1")
		mid := uuid.NewV3(uuid.Nil, "m1")
		qid := uuid.NewV3(uuid.Nil, "m2")

		msg := &model.Message{
			ID:        mid,
			ChannelID: cid,
			Text:      citationEmbed(qid),
		}

		q1 := repository.MessagesQuery{
			User:    uid,
			Channel: cid,
		}

		q2 := repository.MessagesQuery{
			IDIn: optional.From([]uuid.UUID{qid}),
			User: uid,
		}

		repo.MockMessageRepository.EXPECT().GetMessages(gomock.Any(), q1).DoAndReturn(func(_ context.Context, mq repository.MessagesQuery) ([]*model.Message, bool, error) {
			assert.Equal(t, cid, mq.Channel)
			return []*model.Message{msg}, true, nil
		}).Times(1)

		repo.MockMessageRepository.EXPECT().GetMessages(gomock.Any(), q2).Return([]*model.Message{}, true, nil).Times(1)

		tl, err := m.GetTimeline(context.TODO(), TimelineQuery{
			User:               uid,
			Channel:            cid,
			IncludeAttachments: false,
			IncludeQuotes:      true,
		}, uid)

		if assert.NoError(t, err) {
			assert.True(t, tl.HasMore())
			records := tl.Records()
			if assert.Len(t, records, 1) {
				assert.Len(t, records[0].Model.Quotes, 0)
			}
		}
	})

	t.Run("attachments and quotes", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, _ := setupM(ctrl)

		cid := uuid.NewV3(uuid.Nil, "c1")
		qcid := uuid.NewV3(uuid.Nil, "c2")
		uid := uuid.NewV3(uuid.Nil, "u1")
		mid := uuid.NewV3(uuid.Nil, "m1")
		qid := uuid.NewV3(uuid.Nil, "m2")
		fid := uuid.NewV3(uuid.Nil, "f1")

		fm := &model.FileMeta{
			ID: fid,
		}

		quote := &model.Message{
			ID:        qid,
			ChannelID: qcid,
			Text:      content,
		}

		qm := &QuotedMessage{
			Message:     *quote,
			Attachments: []*model.FileMeta{},
		}

		msg := &model.Message{
			ID:        mid,
			ChannelID: cid,
			Text:      fileEmbed(fid) + citationEmbed(qid),
		}

		q1 := repository.MessagesQuery{
			User:    uid,
			Channel: cid,
		}

		q2 := repository.MessagesQuery{
			IDIn: optional.From([]uuid.UUID{qid}),
			User: uid,
		}

		q3 := repository.FilesQuery{
			IDIn: optional.From([]uuid.UUID{fid}),
			Type: model.FileTypeUserFile,
		}

		repo.MockMessageRepository.EXPECT().GetMessages(gomock.Any(), q1).DoAndReturn(func(_ context.Context, mq repository.MessagesQuery) ([]*model.Message, bool, error) {
			assert.Equal(t, cid, mq.Channel)
			return []*model.Message{msg}, true, nil
		}).Times(1)

		repo.MockMessageRepository.EXPECT().GetMessages(gomock.Any(), q2).Return([]*model.Message{quote}, true, nil).Times(1)

		cm.EXPECT().IsChannelAccessibleToUser(gomock.Any(), uid, qcid).Return(true, nil).Times(1)

		repo.MockFileRepository.EXPECT().IsFileAccessible(gomock.Any(), fid, uid).Return(true, nil).Times(1)

		repo.MockFileRepository.EXPECT().GetFileMetas(gomock.Any(), q3).Return([]*model.FileMeta{fm}, true, nil).Times(1)

		tl, err := m.GetTimeline(context.TODO(), TimelineQuery{
			User:               uid,
			Channel:            cid,
			IncludeAttachments: true,
			IncludeQuotes:      true,
		}, uid)

		if assert.NoError(t, err) {
			assert.True(t, tl.HasMore())
			records := tl.Records()
			if assert.Len(t, records, 1) {
				if assert.Len(t, records[0].Model.Attachments, 1) {
					assert.Equal(t, fm, records[0].Model.Attachments[0])
				}
				if assert.Len(t, records[0].Model.Quotes, 1) {
					assert.Equal(t, qm, records[0].Model.Quotes[0])
				}
			}
		}
	})

	t.Run("attachments in quotes", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, _ := setupM(ctrl)

		cid := uuid.NewV3(uuid.Nil, "c1")
		qcid := uuid.NewV3(uuid.Nil, "c2")
		uid := uuid.NewV3(uuid.Nil, "u1")
		mid := uuid.NewV3(uuid.Nil, "m1")
		qid := uuid.NewV3(uuid.Nil, "m2")
		fid := uuid.NewV3(uuid.Nil, "f1")

		fm := &model.FileMeta{
			ID: fid,
		}

		quote := &model.Message{
			ID:        qid,
			ChannelID: qcid,
			Text:      fileEmbed(fid),
		}

		qm := &QuotedMessage{
			Message:     *quote,
			Attachments: []*model.FileMeta{fm},
		}

		msg := &model.Message{
			ID:        mid,
			ChannelID: cid,
			Text:      citationEmbed(qid),
		}

		q1 := repository.MessagesQuery{
			User:    uid,
			Channel: cid,
		}

		q2 := repository.MessagesQuery{
			IDIn: optional.From([]uuid.UUID{qid}),
			User: uid,
		}

		q3 := repository.FilesQuery{
			IDIn: optional.From([]uuid.UUID{fid}),
			Type: model.FileTypeUserFile,
		}

		repo.MockMessageRepository.EXPECT().GetMessages(gomock.Any(), q1).DoAndReturn(func(_ context.Context, mq repository.MessagesQuery) ([]*model.Message, bool, error) {
			assert.Equal(t, cid, mq.Channel)
			return []*model.Message{msg}, true, nil
		}).Times(1)

		repo.MockMessageRepository.EXPECT().GetMessages(gomock.Any(), q2).Return([]*model.Message{quote}, true, nil).Times(1)

		cm.EXPECT().IsChannelAccessibleToUser(gomock.Any(), uid, qcid).Return(true, nil).Times(1)

		repo.MockFileRepository.EXPECT().IsFileAccessible(gomock.Any(), fid, uid).Return(true, nil).Times(1)

		repo.MockFileRepository.EXPECT().GetFileMetas(gomock.Any(), q3).Return([]*model.FileMeta{fm}, true, nil).Times(1)

		tl, err := m.GetTimeline(context.TODO(), TimelineQuery{
			User:               uid,
			Channel:            cid,
			IncludeAttachments: true,
			IncludeQuotes:      true,
		}, uid)

		if assert.NoError(t, err) {
			assert.True(t, tl.HasMore())
			records := tl.Records()
			if assert.Len(t, records, 1) {
				if assert.Len(t, records[0].Model.Quotes, 1) {
					assert.Equal(t, qm, records[0].Model.Quotes[0])
				}
			}
		}
	})
}

func TestManager_CreateDM(t *testing.T) {
	t.Parallel()
	const content = "content"

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, _ := setupM(ctrl)

		cid := uuid.NewV3(uuid.Nil, "c1")
		from := uuid.NewV3(uuid.Nil, "u1")
		to := uuid.NewV3(uuid.Nil, "u2")
		cm.EXPECT().GetDMChannel(gomock.Any(), from, to).Return(&model.Channel{ID: cid}, nil).Times(1)
		repo.MockMessageRepository.
			EXPECT().
			CreateMessage(gomock.Any(), from, cid, content).
			Return(&model.Message{ID: uuid.NewV3(uuid.Nil, "m1"), UserID: from, ChannelID: cid, Text: content}, nil).
			Times(1)

		msg, err := m.CreateDM(context.TODO(), from, to, content)
		if assert.NoError(t, err) {
			assert.EqualValues(t, cid, msg.GetChannelID())
			assert.EqualValues(t, from, msg.GetUserID())
			assert.EqualValues(t, content, msg.GetText())
		}

		// キャッシュに取得
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), msg.GetID()).
			Return(msg.(*message).Model, nil).
			Times(1)
		result, err := m.Get(context.TODO(), msg.GetID())
		if assert.NoError(t, err) {
			assert.EqualValues(t, msg.GetID(), result.GetID())
			assert.EqualValues(t, cid, result.GetChannelID())
			assert.EqualValues(t, from, result.GetUserID())
			assert.EqualValues(t, content, result.GetText())
		}

		// キャッシュからもう一度
		result, err = m.Get(context.TODO(), msg.GetID())
		if assert.NoError(t, err) {
			assert.EqualValues(t, msg.GetID(), result.GetID())
			assert.EqualValues(t, cid, result.GetChannelID())
			assert.EqualValues(t, from, result.GetUserID())
			assert.EqualValues(t, content, result.GetText())
		}
	})
}

func TestManager_Edit(t *testing.T) {
	t.Parallel()
	const newContent = "new message"

	t.Run("message not found", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, _, repo, _ := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(nil, repository.ErrNotFound).
			Times(1)

		err := m.Edit(context.TODO(), id, newContent)
		assert.EqualError(t, err, ErrNotFound.Error())
	})

	t.Run("channel archived", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, tree := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid}, nil).
			Times(1)
		cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
		tree.EXPECT().IsArchivedChannel(cid).Return(true).Times(1)

		err := m.Edit(context.TODO(), id, newContent)
		assert.EqualError(t, err, ErrChannelArchived.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, tree := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid}, nil).
			Times(1)
		cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
		tree.EXPECT().IsArchivedChannel(cid).Return(false).Times(1)
		repo.MockMessageRepository.
			EXPECT().
			UpdateMessage(gomock.Any(), id, newContent).
			Return(nil).
			Times(1)

		err := m.Edit(context.TODO(), id, newContent)
		assert.NoError(t, err)
	})
}

func TestManager_Delete(t *testing.T) {
	t.Parallel()

	t.Run("message not found", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, _, repo, _ := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(nil, repository.ErrNotFound).
			Times(1)

		err := m.Delete(context.TODO(), id)
		assert.EqualError(t, err, ErrNotFound.Error())
	})

	t.Run("channel archived", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, tree := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid}, nil).
			Times(1)
		cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
		tree.EXPECT().IsArchivedChannel(cid).Return(true).Times(1)

		err := m.Delete(context.TODO(), id)
		assert.EqualError(t, err, ErrChannelArchived.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, tree := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid}, nil).
			Times(1)
		cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
		tree.EXPECT().IsArchivedChannel(cid).Return(false).Times(1)
		repo.MockMessageRepository.
			EXPECT().
			DeleteMessage(gomock.Any(), id).
			Return(nil).
			Times(1)

		err := m.Delete(context.TODO(), id)
		assert.NoError(t, err)
	})
}

func TestManager_AddStamps(t *testing.T) {
	t.Parallel()

	t.Run("message not found", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, _, repo, _ := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(nil, repository.ErrNotFound).
			Times(1)

		_, err := m.AddStamps(context.TODO(), id, uuid.NewV3(uuid.Nil, "s1"), uuid.NewV3(uuid.Nil, "u1"), 1)
		assert.EqualError(t, err, ErrNotFound.Error())
	})

	t.Run("channel archived", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, tree := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid}, nil).
			Times(1)
		cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
		tree.EXPECT().IsArchivedChannel(cid).Return(true).Times(1)

		_, err := m.AddStamps(context.TODO(), id, uuid.NewV3(uuid.Nil, "s1"), uuid.NewV3(uuid.Nil, "u1"), 1)
		assert.EqualError(t, err, ErrChannelArchived.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, tree := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		sid := uuid.NewV3(uuid.Nil, "s1")
		sid2 := uuid.NewV3(uuid.Nil, "s2")
		uid := uuid.NewV3(uuid.Nil, "u1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, Stamps: []model.MessageStamp{{
				MessageID: id,
				StampID:   sid2,
				UserID:    uid,
				Count:     10,
			}}}, nil).
			Times(1)
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, Stamps: []model.MessageStamp{
				{
					MessageID: id,
					StampID:   sid,
					UserID:    uid,
					Count:     1,
				},
				{
					MessageID: id,
					StampID:   sid2,
					UserID:    uid,
					Count:     10,
				},
			}}, nil).
			Times(1)
		cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
		tree.EXPECT().IsArchivedChannel(cid).Return(false).Times(1)
		repo.MockMessageRepository.
			EXPECT().
			AddStampToMessage(gomock.Any(), id, sid, uid, 1).
			Return(&model.MessageStamp{
				MessageID: id,
				StampID:   sid,
				UserID:    uid,
				Count:     1,
			}, nil).
			Times(1)

		_, err := m.AddStamps(context.TODO(), id, sid, uid, 1)
		if assert.NoError(t, err) {
			msg, err := m.Get(context.TODO(), id)
			if assert.NoError(t, err) {
				assert.ElementsMatch(t, []model.MessageStamp{
					{
						MessageID: id,
						StampID:   sid,
						UserID:    uid,
						Count:     1,
					},
					{
						MessageID: id,
						StampID:   sid2,
						UserID:    uid,
						Count:     10,
					},
				}, msg.GetStamps())
			}
		}
	})
}

func TestManager_RemoveStamps(t *testing.T) {
	t.Parallel()

	t.Run("message not found", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, _, repo, _ := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(nil, repository.ErrNotFound).
			Times(1)

		err := m.RemoveStamps(context.TODO(), id, uuid.NewV3(uuid.Nil, "s1"), uuid.NewV3(uuid.Nil, "u1"), nil)
		assert.EqualError(t, err, ErrNotFound.Error())
	})

	t.Run("channel archived", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, tree := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid}, nil).
			Times(1)
		cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
		tree.EXPECT().IsArchivedChannel(cid).Return(true).Times(1)

		err := m.RemoveStamps(context.TODO(), id, uuid.NewV3(uuid.Nil, "s1"), uuid.NewV3(uuid.Nil, "u1"), nil)
		assert.EqualError(t, err, ErrChannelArchived.Error())
	})

	t.Run("omitted user IDs removes only the requester's stamp", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, tree := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		sid := uuid.NewV3(uuid.Nil, "s1")
		sid2 := uuid.NewV3(uuid.Nil, "s2")
		uid := uuid.NewV3(uuid.Nil, "u1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, Stamps: []model.MessageStamp{
				{
					MessageID: id,
					StampID:   sid,
					UserID:    uid,
					Count:     1,
				},
				{
					MessageID: id,
					StampID:   sid2,
					UserID:    uid,
					Count:     10,
				},
			}}, nil).
			Times(1)
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, Stamps: []model.MessageStamp{
				{
					MessageID: id,
					StampID:   sid2,
					UserID:    uid,
					Count:     10,
				},
			}}, nil).
			Times(1)
		cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
		tree.EXPECT().IsArchivedChannel(cid).Return(false).Times(1)
		repo.MockMessageRepository.
			EXPECT().
			RemoveStampsFromMessage(gomock.Any(), id, sid, []uuid.UUID{uid}).
			Return(nil).
			Times(1)

		err := m.RemoveStamps(context.TODO(), id, sid, uid, nil)
		if assert.NoError(t, err) {
			msg, err := m.Get(context.TODO(), id)
			if assert.NoError(t, err) {
				assert.ElementsMatch(t, []model.MessageStamp{
					{
						MessageID: id,
						StampID:   sid2,
						UserID:    uid,
						Count:     10,
					},
				}, msg.GetStamps())
			}
		}
	})

	for _, tc := range []struct {
		name       string
		ownMessage bool
		duplicate  bool
	}{
		{name: "own message", ownMessage: true},
		{name: "another user's message"},
		{name: "duplicate requester IDs", duplicate: true},
	} {
		t.Run("explicit requester ID on "+tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			cm := mock_channel.NewMockManager(ctrl)
			tree := mock_channel.NewMockTree(ctrl)
			repo := NewMockRepo(ctrl)
			m, err := NewMessageManager(repo, cm, zap.NewNop())
			assert.NoError(t, err)
			ctx := context.Background()

			id := uuid.NewV3(uuid.Nil, "m1")
			cid := uuid.NewV3(uuid.Nil, "c1")
			sid := uuid.NewV3(uuid.Nil, "s1")
			uid := uuid.NewV3(uuid.Nil, "u1")
			ownerID := uuid.NewV3(uuid.Nil, "u2")
			if tc.ownMessage {
				ownerID = uid
			}
			userIDs := []uuid.UUID{uid}
			if tc.duplicate {
				userIDs = append(userIDs, uid)
			}
			repo.MockMessageRepository.EXPECT().GetMessageByID(gomock.Any(), id).
				Return(&model.Message{ID: id, ChannelID: cid, UserID: ownerID}, nil)
			cm.EXPECT().IsPublicChannel(ctx, cid).Return(true)
			cm.EXPECT().PublicChannelTree(ctx).Return(tree)
			tree.EXPECT().IsArchivedChannel(cid).Return(false)
			repo.MockMessageRepository.EXPECT().RemoveStampsFromMessage(ctx, id, sid, userIDs).Return(nil)

			assert.NoError(t, m.RemoveStamps(ctx, id, sid, uid, userIDs))
		})
	}

	for _, mixed := range []bool{false, true} {
		name := "other user IDs are forbidden for a non-bot"
		if mixed {
			name = "mixed requester and other user IDs are forbidden for a non-bot"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			m, cm, repo, tree := setupM(ctrl)

			id := uuid.NewV3(uuid.Nil, "m1")
			cid := uuid.NewV3(uuid.Nil, "c1")
			sid := uuid.NewV3(uuid.Nil, "s1")
			uid := uuid.NewV3(uuid.Nil, "u1")
			repo.MockMessageRepository.
				EXPECT().
				GetMessageByID(gomock.Any(), id).
				Return(&model.Message{ID: id, ChannelID: cid, UserID: uid}, nil).
				Times(1)
			cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
			tree.EXPECT().IsArchivedChannel(cid).Return(false).Times(1)
			repo.MockUserRepository.
				EXPECT().
				GetUser(gomock.Any(), uid, false).
				Return(&model.User{Bot: false}, nil).
				Times(1)

			userIDs := []uuid.UUID{uuid.NewV3(uuid.Nil, "u2")}
			if mixed {
				userIDs = append([]uuid.UUID{uid}, userIDs...)
			}
			err := m.RemoveStamps(context.TODO(), id, sid, uid, userIDs)
			assert.ErrorIs(t, err, ErrForbiddenRemoveStamp)
		})
	}

	t.Run("a bot cannot target users on another user's message", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, tree := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		sid := uuid.NewV3(uuid.Nil, "s1")
		msgOwnerID := uuid.NewV3(uuid.Nil, "u2")
		uid := uuid.NewV3(uuid.Nil, "u1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, UserID: msgOwnerID}, nil).
			Times(1)
		cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
		tree.EXPECT().IsArchivedChannel(cid).Return(false).Times(1)
		repo.MockUserRepository.
			EXPECT().
			GetUser(gomock.Any(), uid, false).
			Return(&model.User{Bot: true}, nil).
			Times(1)

		err := m.RemoveStamps(context.TODO(), id, sid, uid, []uuid.UUID{msgOwnerID})
		assert.ErrorIs(t, err, ErrForbiddenRemoveStamp)
	})

	t.Run("a bot can remove the exact target users' stamps from its own message", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, tree := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		sid := uuid.NewV3(uuid.Nil, "s1")
		uid := uuid.NewV3(uuid.Nil, "u1")
		target1 := uuid.NewV3(uuid.Nil, "u2")
		target2 := uuid.NewV3(uuid.Nil, "u3")
		userIDs := []uuid.UUID{target1, target2}
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, UserID: uid}, nil).
			Times(1)
		cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
		tree.EXPECT().IsArchivedChannel(cid).Return(false).Times(1)
		repo.MockUserRepository.
			EXPECT().
			GetUser(gomock.Any(), uid, false).
			Return(&model.User{Bot: true}, nil).
			Times(1)
		repo.MockMessageRepository.
			EXPECT().
			RemoveStampsFromMessage(gomock.Any(), id, sid, userIDs).
			Return(nil).
			Times(1)

		err := m.RemoveStamps(context.TODO(), id, sid, uid, userIDs)
		assert.NoError(t, err)
	})

	t.Run("GetUser error is propagated for explicit user IDs", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, tree := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		sid := uuid.NewV3(uuid.Nil, "s1")
		msgOwnerID := uuid.NewV3(uuid.Nil, "u2")
		uid := uuid.NewV3(uuid.Nil, "u1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, UserID: msgOwnerID}, nil).
			Times(1)
		cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
		tree.EXPECT().IsArchivedChannel(cid).Return(false).Times(1)
		repo.MockUserRepository.
			EXPECT().
			GetUser(gomock.Any(), uid, false).
			Return(nil, repository.ErrNotFound).
			Times(1)

		err := m.RemoveStamps(context.TODO(), id, sid, uid, []uuid.UUID{msgOwnerID})
		assert.ErrorContains(t, err, "failed to GetUser")
	})

	t.Run("repository error is propagated", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, cm, repo, tree := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		sid := uuid.NewV3(uuid.Nil, "s1")
		uid := uuid.NewV3(uuid.Nil, "u1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, UserID: uid}, nil).
			Times(1)
		cm.EXPECT().IsPublicChannel(gomock.Any(), cid).Return(true).Times(1)
		tree.EXPECT().IsArchivedChannel(cid).Return(false).Times(1)
		repo.MockMessageRepository.
			EXPECT().
			RemoveStampsFromMessage(gomock.Any(), id, sid, []uuid.UUID{uid}).
			Return(assert.AnError).
			Times(1)

		err := m.RemoveStamps(context.TODO(), id, sid, uid, nil)
		assert.ErrorContains(t, err, "failed to RemoveStampsFromMessage")
	})
}
