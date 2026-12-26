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
		aid := uuid.NewV3(uuid.Nil, "u2")
		cid := uuid.NewV3(uuid.Nil, "c1")
		fid := uuid.NewV3(uuid.Nil, "f1")
		ct := time.Now()

		fm := &model.FileMeta{
			ID:        fid,
			CreatorID: optional.From(aid),
		}

		m := model.Message{
			ID:        mid,
			UserID:    uid,
			ChannelID: cid,
			Text:      fileEmbed(fid),
			CreatedAt: ct,
			UpdatedAt: ct,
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
			UploaderID: optional.From(aid),
			Thumbnails: []FileInfoThumbnail{},
		}

		raw := object{
			ID:          mid,
			UserID:      uid,
			ChannelID:   cid,
			Content:     fileEmbed(fid),
			CreatedAt:   ct,
			UpdatedAt:   ct,
			Pinned:      false,
			Stamps:      []model.MessageStamp{},
			Attachments: []*FileInfo{fi},
			Quotes:      []*quoteObjectWithPreload{},
		}

		exp, _ := jsonutil.Marshal(raw)

		res, err := tm.MarshalJSON()

		if assert.NoError(t, err) {
			assert.Equal(t, exp, res)
		}
	})
}
