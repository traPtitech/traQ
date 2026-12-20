package message

import (
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/jsonutil"
	"github.com/traPtitech/traQ/utils/optional"
)

type timeline struct {
	query       TimelineQuery
	records     []*DetailedMessage
	more        bool
	preloaded   bool
	retrievedAt time.Time
	man         Manager
}

// FileInfoOldThumbnail deprecated
type FileInfoOldThumbnail struct {
	Mime   string `json:"mime"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

type FileInfoThumbnail struct {
	Type   string `json:"type"`
	Mime   string `json:"mime"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

type FileInfo struct {
	ID              uuid.UUID              `json:"id"`
	Name            string                 `json:"name"`
	Mime            string                 `json:"mime"`
	Size            int64                  `json:"size"`
	MD5             string                 `json:"md5"`
	IsAnimatedImage bool                   `json:"isAnimatedImage"`
	CreatedAt       time.Time              `json:"createdAt"`
	Thumbnail       *FileInfoOldThumbnail  `json:"thumbnail"` // deprecated
	ChannelID       optional.Of[uuid.UUID] `json:"channelId"`
	UploaderID      optional.Of[uuid.UUID] `json:"uploaderId"`
	Thumbnails      []FileInfoThumbnail    `json:"thumbnails"`
}

func (t *timeline) Query() TimelineQuery {
	return t.query
}

func (t *timeline) Records() []*timelineMessage {
	arr := make([]*timelineMessage, len(t.records))
	for i, record := range t.records {
		arr[i] = &timelineMessage{Model: record, preloaded: t.preloaded}
	}
	return arr
}

func (t *timeline) HasMore() bool {
	return t.more
}

func (t *timeline) RetrievedAt() time.Time {
	return t.retrievedAt
}

type timelineMessage struct {
	Model     *DetailedMessage
	preloaded bool
}

func (m *timelineMessage) GetID() uuid.UUID {
	return m.Model.Message.ID
}

func (m *timelineMessage) GetUserID() uuid.UUID {
	return m.Model.Message.UserID
}

func (m *timelineMessage) GetChannelID() uuid.UUID {
	return m.Model.Message.ChannelID
}

func (m *timelineMessage) GetText() string {
	return m.Model.Message.Text
}

func (m *timelineMessage) GetCreatedAt() time.Time {
	return m.Model.Message.CreatedAt
}

func (m *timelineMessage) GetUpdatedAt() time.Time {
	return m.Model.Message.UpdatedAt
}

func (m *timelineMessage) GetStamps() []model.MessageStamp {
	return m.Model.Message.Stamps
}

func (m *timelineMessage) GetPin() *model.Pin {
	return m.Model.Message.Pin
}

func (m *timelineMessage) GetAttachments() []*model.FileMeta {
	return m.Model.Attachments
}

func (m *timelineMessage) GetQuotes() []*QuotedMessage {
	return m.Model.Quotes
}

func (m *timelineMessage) MarshalJSON() ([]byte, error) {
	type object struct {
		ID        uuid.UUID `json:"id"`
		UserID    uuid.UUID `json:"userId"`
		ChannelID uuid.UUID `json:"channelId"`
		Content   string    `json:"content"`
		CreatedAt time.Time `json:"createdAt"`
		UpdatedAt time.Time `json:"updatedAt"`
	}
	type quoteObjectWithPreload struct {
		object
		Attachments []*FileInfo `json:"attachments"`
	}
	type objectWithPreload struct {
		object
		Pinned      bool                      `json:"pinned"`
		Stamps      []model.MessageStamp      `json:"stamps"`
		ThreadID    optional.Of[uuid.UUID]    `json:"threadId"` // TODO
		Attachments []*FileInfo               `json:"attachments"`
		Quotes      []*quoteObjectWithPreload `json:"quotes"`
	}
	var v interface{}
	if m.preloaded {
		quotes := make([]*quoteObjectWithPreload, len(m.Model.Quotes))
		for i, q := range m.Model.Quotes {
			tmp := q.Attachments
			fairuinfo := make([]*FileInfo, len(tmp))
			for i, tempu := range tmp {
				samuneiru := make([]FileInfoThumbnail, len(tempu.Thumbnails))
				for j, tn := range tempu.Thumbnails {
					samuneiru[j] = FileInfoThumbnail{
						Type:   tn.Type.String(),
						Mime:   tn.Mime,
						Width:  tn.Width,
						Height: tn.Height,
					}
				}
				fairuinfo[i] = &FileInfo{
					ID:              tempu.ID,
					Name:            tempu.Name,
					Mime:            tempu.Mime,
					Size:            tempu.Size,
					MD5:             tempu.Hash,
					IsAnimatedImage: tempu.IsAnimatedImage,
					CreatedAt:       tempu.CreatedAt,
					ChannelID:       tempu.ChannelID,
					UploaderID:      tempu.CreatorID,
					Thumbnails:      samuneiru,
				}
			}
			quotes[i] = &quoteObjectWithPreload{
				object: object{
					ID:        q.Message.ID,
					UserID:    q.Message.UserID,
					ChannelID: q.Message.ChannelID,
					Content:   q.Message.Text,
					CreatedAt: q.Message.CreatedAt,
					UpdatedAt: q.Message.UpdatedAt,
				},
				Attachments: fairuinfo,
			}
		}
		tmp := m.Model.Attachments
		fairuinfo := make([]*FileInfo, len(tmp))
		for i, tempu := range tmp {
			samuneiru := make([]FileInfoThumbnail, len(tempu.Thumbnails))
			for j, tn := range tempu.Thumbnails {
				samuneiru[j] = FileInfoThumbnail{
					Type:   tn.Type.String(),
					Mime:   tn.Mime,
					Width:  tn.Width,
					Height: tn.Height,
				}
			}
			fairuinfo[i] = &FileInfo{
				ID:              tempu.ID,
				Name:            tempu.Name,
				Mime:            tempu.Mime,
				Size:            tempu.Size,
				MD5:             tempu.Hash,
				IsAnimatedImage: tempu.IsAnimatedImage,
				CreatedAt:       tempu.CreatedAt,
				ChannelID:       tempu.ChannelID,
				UploaderID:      tempu.CreatorID,
				Thumbnails:      samuneiru,
			}
		}
		v = &objectWithPreload{
			object: object{
				ID:        m.Model.Message.ID,
				UserID:    m.Model.Message.UserID,
				ChannelID: m.Model.Message.ChannelID,
				Content:   m.Model.Message.Text,
				CreatedAt: m.Model.Message.CreatedAt,
				UpdatedAt: m.Model.Message.UpdatedAt,
			},
			Pinned:      m.Model.Message.Pin != nil,
			Stamps:      m.Model.Message.Stamps,
			Attachments: fairuinfo,
			Quotes:      quotes,
		}
	} else {
		v = &object{
			ID:        m.Model.Message.ID,
			UserID:    m.Model.Message.UserID,
			ChannelID: m.Model.Message.ChannelID,
			Content:   m.Model.Message.Text,
			CreatedAt: m.Model.Message.CreatedAt,
			UpdatedAt: m.Model.Message.UpdatedAt,
		}
	}
	return jsonutil.Marshal(v)
}
