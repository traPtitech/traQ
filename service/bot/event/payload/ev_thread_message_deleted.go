package payload

import (
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
)

// ThreadMessageDeleted THREAD_MESSAGE_DELETEDイベントペイロード
type ThreadMessageDeleted struct {
	Base
	Thread  Thread `json:"thread"`
	Message struct {
		ID        uuid.UUID `json:"id"`
		ChannelID uuid.UUID `json:"channelId"`
	} `json:"message"`
}

func MakeThreadMessageDeleted(et time.Time, thread Thread, m *model.Message) *ThreadMessageDeleted {
	return &ThreadMessageDeleted{
		Base:   MakeBase(et),
		Thread: thread,
		Message: struct {
			ID        uuid.UUID `json:"id"`
			ChannelID uuid.UUID `json:"channelId"`
		}{
			ID:        m.ID,
			ChannelID: m.ChannelID,
		},
	}
}
