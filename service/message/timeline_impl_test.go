package message

import (
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/jsonutil"
	"github.com/traPtitech/traQ/utils/optional"
)

func TestTimelineMessage_MarshalJSON(t *testing.T) {
	t.Parallel()

	type quoteObjectWithPreload struct {
		ID          uuid.UUID   `json:"id"`
		UserID      uuid.UUID   `json:"userId"`
		ChannelID   uuid.UUID   `json:"channelId"`
		Content     string      `json:"content"`
		CreatedAt   time.Time   `json:"createdAt"`
		UpdatedAt   time.Time   `json:"updatedAt"`
		Attachments []*FileInfo `json:"attachments"`
	}
	type object struct {
		ID          uuid.UUID                 `json:"id"`
		UserID      uuid.UUID                 `json:"userId"`
		ChannelID   uuid.UUID                 `json:"channelId"`
		Content     string                    `json:"content"`
		CreatedAt   time.Time                 `json:"createdAt"`
		UpdatedAt   time.Time                 `json:"updatedAt"`
		Pinned      bool                      `json:"pinned"`
		Stamps      []model.MessageStamp      `json:"stamps"`
		ThreadID    optional.Of[uuid.UUID]    `json:"threadId"` // TODO
		Attachments []*FileInfo               `json:"attachments"`
		Quotes      []*quoteObjectWithPreload `json:"quotes"`
	}

	t.Run("attachments", func(t *testing.T) {
		t.Parallel()

		mid := uuid.NewV3(uuid.Nil, "m1")
		uid := uuid.NewV3(uuid.Nil, "u1")
		fuid := uuid.NewV3(uuid.Nil, "u2")
		cid := uuid.NewV3(uuid.Nil, "c1")
		fid := uuid.NewV3(uuid.Nil, "f1")
		ct1 := time.Now()
		time.Sleep(time.Second)
		ct2 := time.Now()

		fm := &model.FileMeta{
			ID:        fid,
			CreatorID: optional.From(fuid),
		}

		m := model.Message{
			ID:        mid,
			UserID:    uid,
			ChannelID: cid,
			Text:      fileEmbed(fid),
			CreatedAt: ct1,
			UpdatedAt: ct2,
			Stamps:    []model.MessageStamp{},
			Pin:       nil,
		}

		dm := &DetailedMessage{
			Message:     m,
			Attachments: []*model.FileMeta{fm},
			Quotes:      []*QuotedMessage{},
		}

		tm := timelineMessage{
			Model:     dm,
			preloaded: true,
		}

		fi := &FileInfo{
			ID:         fid,
			UploaderID: optional.From(fuid),
			Thumbnails: []FileInfoThumbnail{},
		}

		raw := object{
			ID:          mid,
			UserID:      uid,
			ChannelID:   cid,
			Content:     fileEmbed(fid),
			CreatedAt:   ct1,
			UpdatedAt:   ct2,
			Pinned:      false,
			Stamps:      []model.MessageStamp{},
			Attachments: []*FileInfo{fi},
			Quotes:      []*quoteObjectWithPreload{},
		}

		exp, err := jsonutil.Marshal(raw)

		if assert.NoError(t, err) {
			res, err := tm.MarshalJSON()

			if assert.NoError(t, err) {
				assert.Equal(t, exp, res)
			}
		}
	})

	t.Run("quotes", func(t *testing.T) {
		t.Parallel()

		cid := uuid.NewV3(uuid.Nil, "c1")
		qcid := uuid.NewV3(uuid.Nil, "c2")
		uid := uuid.NewV3(uuid.Nil, "u1")
		quid := uuid.NewV3(uuid.Nil, "u2")
		mid := uuid.NewV3(uuid.Nil, "m1")
		qid := uuid.NewV3(uuid.Nil, "m2")
		ct1 := time.Now()
		time.Sleep(time.Second)
		ct2 := time.Now()
		time.Sleep(time.Second)
		ct3 := time.Now()
		time.Sleep(time.Second)
		ct4 := time.Now()

		quote := &model.Message{
			ID:        qid,
			UserID:    quid,
			ChannelID: qcid,
			Text:      "test",
			CreatedAt: ct1,
			UpdatedAt: ct2,
		}

		qm := &QuotedMessage{
			Message:     *quote,
			Attachments: []*model.FileMeta{},
		}

		m := model.Message{
			ID:        mid,
			UserID:    uid,
			ChannelID: cid,
			Text:      citationEmbed(qid),
			CreatedAt: ct3,
			UpdatedAt: ct4,
			Stamps:    []model.MessageStamp{},
			Pin:       nil,
		}

		dm := &DetailedMessage{
			Message:     m,
			Attachments: []*model.FileMeta{},
			Quotes:      []*QuotedMessage{qm},
		}

		tm := timelineMessage{
			Model:     dm,
			preloaded: true,
		}

		qowp := &quoteObjectWithPreload{
			ID:          qid,
			UserID:      quid,
			ChannelID:   qcid,
			Content:     "test",
			CreatedAt:   ct1,
			UpdatedAt:   ct2,
			Attachments: []*FileInfo{},
		}

		raw := object{
			ID:          mid,
			UserID:      uid,
			ChannelID:   cid,
			Content:     citationEmbed(qid),
			CreatedAt:   ct3,
			UpdatedAt:   ct4,
			Pinned:      false,
			Stamps:      []model.MessageStamp{},
			ThreadID:    optional.Of[uuid.UUID]{},
			Attachments: []*FileInfo{},
			Quotes:      []*quoteObjectWithPreload{qowp},
		}

		exp, err := jsonutil.Marshal(raw)

		if assert.NoError(t, err) {
			res, err := tm.MarshalJSON()

			if assert.NoError(t, err) {
				assert.Equal(t, exp, res)
			}
		}
	})

	t.Run("both", func(t *testing.T) {
		t.Parallel()

		cid := uuid.NewV3(uuid.Nil, "c1")
		qcid := uuid.NewV3(uuid.Nil, "c2")
		fid := uuid.NewV3(uuid.Nil, "f1")
		qfid := uuid.NewV3(uuid.Nil, "f2")
		uid := uuid.NewV3(uuid.Nil, "u1")
		fuid := uuid.NewV3(uuid.Nil, "u2")
		quid := uuid.NewV3(uuid.Nil, "u3")
		qfuid := uuid.NewV3(uuid.Nil, "u4")
		mid := uuid.NewV3(uuid.Nil, "m1")
		qid := uuid.NewV3(uuid.Nil, "m2")
		ct1 := time.Now()
		time.Sleep(time.Second)
		ct2 := time.Now()
		time.Sleep(time.Second)
		ct3 := time.Now()
		time.Sleep(time.Second)
		ct4 := time.Now()

		qfm := &model.FileMeta{
			ID:        qfid,
			CreatorID: optional.From(qfuid),
		}

		quote := &model.Message{
			ID:        qid,
			UserID:    quid,
			ChannelID: qcid,
			Text:      fileEmbed(qfid),
			CreatedAt: ct1,
			UpdatedAt: ct2,
		}

		qm := &QuotedMessage{
			Message:     *quote,
			Attachments: []*model.FileMeta{qfm},
		}

		fm := &model.FileMeta{
			ID:        fid,
			CreatorID: optional.From(fuid),
		}

		m := model.Message{
			ID:        mid,
			UserID:    uid,
			ChannelID: cid,
			Text:      fileEmbed(fid) + citationEmbed(qid),
			CreatedAt: ct3,
			UpdatedAt: ct4,
			Stamps:    []model.MessageStamp{},
			Pin:       nil,
		}

		dm := &DetailedMessage{
			Message:     m,
			Attachments: []*model.FileMeta{fm},
			Quotes:      []*QuotedMessage{qm},
		}

		tm := timelineMessage{
			Model:     dm,
			preloaded: true,
		}

		qfi := &FileInfo{
			ID:         qfid,
			UploaderID: optional.From(qfuid),
			Thumbnails: []FileInfoThumbnail{},
		}

		qowp := &quoteObjectWithPreload{
			ID:          qid,
			UserID:      quid,
			ChannelID:   qcid,
			Content:     fileEmbed(qfid),
			CreatedAt:   ct1,
			UpdatedAt:   ct2,
			Attachments: []*FileInfo{qfi},
		}

		fi := &FileInfo{
			ID:         fid,
			UploaderID: optional.From(fuid),
			Thumbnails: []FileInfoThumbnail{},
		}

		raw := object{
			ID:          mid,
			UserID:      uid,
			ChannelID:   cid,
			Content:     fileEmbed(fid) + citationEmbed(qid),
			CreatedAt:   ct3,
			UpdatedAt:   ct4,
			Pinned:      false,
			Stamps:      []model.MessageStamp{},
			ThreadID:    optional.Of[uuid.UUID]{},
			Attachments: []*FileInfo{fi},
			Quotes:      []*quoteObjectWithPreload{qowp},
		}

		exp, err := jsonutil.Marshal(raw)

		if assert.NoError(t, err) {
			res, err := tm.MarshalJSON()

			if assert.NoError(t, err) {
				assert.Equal(t, exp, res)
			}
		}
	})
}
