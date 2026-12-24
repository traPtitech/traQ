package message

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
			Stamps:    []model.MessageStamp{{Count: 1}},
			Pin:       &model.Pin{UserID: uuid.NewV3(uuid.Nil, "u1")},
		}
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), msg.ID).
			Return(msg, nil).
			Times(1)

		result, err := m.Get(context.TODO(), msg.ID)
		require.NoError(t, err)
		assert.Equal(t, msg, result)

		// 呼び出し元で変更しても、キャッシュから取得する値は変わらない。
		result.Text = "edited"
		result.Stamps[0].Count++
		result.Pin.UserID = uuid.Nil

		cached, err := m.Get(context.TODO(), msg.ID)
		require.NoError(t, err)
		assert.Equal(t, "test", cached.Text)
		assert.Equal(t, 1, cached.Stamps[0].Count)
		assert.Equal(t, msg.UserID, cached.Pin.UserID)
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

func TestManager_ListResult(t *testing.T) {
	t.Parallel()
	m, _, repo, _ := setupM(gomock.NewController(t))
	channelID := uuid.NewV3(uuid.Nil, "channel")
	webhook := &model.WebhookBot{BotUserID: uuid.NewV3(uuid.Nil, "webhook")}
	messages := []*model.Message{{ChannelID: channelID, UserID: webhook.BotUserID}}
	opts := ListOptions{Limit: 1}

	repo.MockMessageRepository.EXPECT().
		GetMessages(gomock.Any(), repository.MessagesQuery{Channel: channelID, Limit: 1}).
		Return(messages, true, nil)
	result, err := m.ListByChannel(t.Context(), channelID, opts)
	require.NoError(t, err)
	assert.Equal(t, ListResult{Messages: messages, HasMore: true}, result)

	repo.MockMessageRepository.EXPECT().
		GetMessages(gomock.Any(), repository.MessagesQuery{User: webhook.BotUserID, Limit: 1}).
		Return(messages, false, nil)
	result, err = m.ListByWebhook(t.Context(), webhook, opts)
	require.NoError(t, err)
	assert.Equal(t, ListResult{Messages: messages, HasMore: false}, result)
}

func TestManager_ListRequiresScope(t *testing.T) {
	t.Parallel()
	m, _, _, _ := setupM(gomock.NewController(t))

	// repository では空の ID が絞り込みなしを意味するため、取得前に拒否する。
	_, err := m.ListByChannel(t.Context(), uuid.Nil, ListOptions{})
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = m.ListByWebhook(t.Context(), &model.WebhookBot{}, ListOptions{})
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = m.ListActivity(t.Context(), uuid.Nil, ActivityOptions{})
	assert.ErrorIs(t, err, ErrNotFound)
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
		created := &model.Message{ID: uuid.NewV3(uuid.Nil, "m1"), UserID: uid, ChannelID: cid, Text: content}
		repo.MockMessageRepository.
			EXPECT().
			CreateMessage(gomock.Any(), uid, cid, content).
			Return(created, nil).
			Times(1)

		msg, err := m.Create(t.Context(), cid, uid, content)
		require.NoError(t, err)
		assert.Equal(t, created, msg)
		assert.NotSame(t, created, msg, "作成イベントのメッセージと共有しない")

		// キャッシュに取得
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), msg.ID).
			Return(msg, nil).
			Times(1)
		result, err := m.Get(context.TODO(), msg.ID)
		if assert.NoError(t, err) {
			assert.EqualValues(t, msg.ID, result.ID)
			assert.EqualValues(t, cid, result.ChannelID)
			assert.EqualValues(t, uid, result.UserID)
			assert.EqualValues(t, content, result.Text)
		}

		// キャッシュからもう一度
		result, err = m.Get(context.TODO(), msg.ID)
		if assert.NoError(t, err) {
			assert.EqualValues(t, msg.ID, result.ID)
			assert.EqualValues(t, cid, result.ChannelID)
			assert.EqualValues(t, uid, result.UserID)
			assert.EqualValues(t, content, result.Text)
		}
	})
}

func fileEmbed(id uuid.UUID) string {
	return fmt.Sprintf(`!{"raw":"file","type":"file","id":"%s"}`, id.String())
}

func citationEmbed(id uuid.UUID) string {
	return fmt.Sprintf(`!{"raw":"message","type":"message","id":"%s"}`, id.String())
}

func TestManager_ResolveDetails(t *testing.T) {
	t.Parallel()

	uid := uuid.NewV3(uuid.Nil, "viewer")
	file := &model.FileMeta{ID: uuid.NewV3(uuid.Nil, "file")}
	quote := &model.Message{
		ID:        uuid.NewV3(uuid.Nil, "quote"),
		ChannelID: uuid.NewV3(uuid.Nil, "channel"),
		Text:      fileEmbed(file.ID) + citationEmbed(uuid.NewV3(uuid.Nil, "nested")),
	}
	msg := &model.Message{Text: fileEmbed(file.ID) + citationEmbed(quote.ID)}
	quoteQuery := repository.MessagesQuery{IDIn: optional.From([]uuid.UUID{quote.ID}), DisablePreload: true}
	fileQuery := repository.FilesQuery{IDIn: optional.From([]uuid.UUID{file.ID}), Type: model.FileTypeUserFile}

	for _, tc := range []struct {
		name string
		opts DetailOptions
	}{
		{"neither", DetailOptions{}},
		{"attachments only", DetailOptions{IncludeAttachments: true}},
		{"quotes only", DetailOptions{IncludeQuotes: true}},
		{"both", DetailOptions{IncludeAttachments: true, IncludeQuotes: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, cm, repo, _ := setupM(gomock.NewController(t))
			var files []*model.FileMeta
			var quotes []*QuotedMessage
			if tc.opts.IncludeAttachments {
				files = []*model.FileMeta{file}
				repo.MockFileRepository.EXPECT().IsFileAccessible(gomock.Any(), file.ID, uid).Return(true, nil)
				repo.MockFileRepository.EXPECT().GetFileMetas(gomock.Any(), fileQuery).Return(files, false, nil)
			}
			if tc.opts.IncludeQuotes {
				quotes = []*QuotedMessage{{Message: quote, Attachments: files}}
				repo.MockMessageRepository.EXPECT().GetMessages(gomock.Any(), quoteQuery).Return([]*model.Message{quote}, false, nil)
				cm.EXPECT().IsChannelAccessibleToUser(gomock.Any(), uid, quote.ChannelID).Return(true, nil)
			}
			// 本文と引用が同じ添付を参照しても、権限確認と取得は一度だけ行う。
			got, err := m.ResolveDetails(t.Context(), uid, []*model.Message{msg}, tc.opts)
			require.NoError(t, err)
			assert.Equal(t, []*DetailedMessage{{Message: msg, Attachments: files, Quotes: quotes}}, got)
		})
	}

	opts := DetailOptions{IncludeAttachments: true, IncludeQuotes: true}
	t.Run("no references", func(t *testing.T) {
		t.Parallel()
		m, _, _, _ := setupM(gomock.NewController(t))
		plain := &model.Message{Text: "plain"}
		got, err := m.ResolveDetails(t.Context(), uid, []*model.Message{plain}, opts)
		require.NoError(t, err)
		assert.Equal(t, []*DetailedMessage{{Message: plain}}, got)
	})

	t.Run("omit inaccessible references and files in hidden quotes", func(t *testing.T) {
		t.Parallel()
		m, cm, repo, _ := setupM(gomock.NewController(t))
		hidden := *quote
		hidden.Text = fileEmbed(uuid.NewV3(uuid.Nil, "hidden file"))
		repo.MockMessageRepository.EXPECT().GetMessages(gomock.Any(), quoteQuery).Return([]*model.Message{&hidden}, false, nil)
		cm.EXPECT().IsChannelAccessibleToUser(gomock.Any(), uid, hidden.ChannelID).Return(false, nil)
		repo.MockFileRepository.EXPECT().IsFileAccessible(gomock.Any(), file.ID, uid).Return(false, ErrNotFound)
		got, err := m.ResolveDetails(t.Context(), uid, []*model.Message{msg}, opts)
		require.NoError(t, err)
		assert.Equal(t, []*DetailedMessage{{Message: msg}}, got)
	})

	t.Run("preserve order and duplicates, skip missing quotes", func(t *testing.T) {
		t.Parallel()
		m, cm, repo, _ := setupM(gomock.NewController(t))
		missing := uuid.NewV3(uuid.Nil, "missing")
		first := &model.Message{Text: citationEmbed(missing) + citationEmbed(quote.ID) + citationEmbed(quote.ID)}
		q := repository.MessagesQuery{IDIn: optional.From(uniqueIDs([]uuid.UUID{quote.ID, missing})), DisablePreload: true}
		repo.MockMessageRepository.EXPECT().GetMessages(gomock.Any(), q).Return([]*model.Message{quote}, false, nil)
		cm.EXPECT().IsChannelAccessibleToUser(gomock.Any(), uid, quote.ChannelID).Return(true, nil)
		repo.MockFileRepository.EXPECT().IsFileAccessible(gomock.Any(), file.ID, uid).Return(true, nil)
		repo.MockFileRepository.EXPECT().GetFileMetas(gomock.Any(), fileQuery).Return([]*model.FileMeta{file}, false, nil)
		got, err := m.ResolveDetails(t.Context(), uid, []*model.Message{first, msg}, opts)
		require.NoError(t, err)
		files := []*model.FileMeta{file}
		qm := &QuotedMessage{Message: quote, Attachments: files}
		assert.Equal(t, []*DetailedMessage{
			{Message: first, Quotes: []*QuotedMessage{qm, qm}},
			{Message: msg, Attachments: files, Quotes: []*QuotedMessage{qm}},
		}, got)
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
			assert.EqualValues(t, cid, msg.ChannelID)
			assert.EqualValues(t, from, msg.UserID)
			assert.EqualValues(t, content, msg.Text)
		}

		// キャッシュに取得
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), msg.ID).
			Return(msg, nil).
			Times(1)
		result, err := m.Get(context.TODO(), msg.ID)
		if assert.NoError(t, err) {
			assert.EqualValues(t, msg.ID, result.ID)
			assert.EqualValues(t, cid, result.ChannelID)
			assert.EqualValues(t, from, result.UserID)
			assert.EqualValues(t, content, result.Text)
		}

		// キャッシュからもう一度
		result, err = m.Get(context.TODO(), msg.ID)
		if assert.NoError(t, err) {
			assert.EqualValues(t, msg.ID, result.ID)
			assert.EqualValues(t, cid, result.ChannelID)
			assert.EqualValues(t, from, result.UserID)
			assert.EqualValues(t, content, result.Text)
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
				}, msg.Stamps)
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
				}, msg.Stamps)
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
