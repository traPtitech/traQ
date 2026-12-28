package payload

import (
	"time"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/message"
)

// ThreadMessageUpdated THREAD_MESSAGE_UPDATEDイベントペイロード
type ThreadMessageUpdated struct {
	Base
	Thread  Thread  `json:"thread"`
	Message Message `json:"message"`
}

func MakeThreadMessageUpdated(et time.Time, thread Thread, m *model.Message, user model.UserInfo, parsed *message.ParseResult) *ThreadMessageUpdated {
	embedded, _ := message.ExtractEmbedding(m.Text)
	return &ThreadMessageUpdated{
		Base:    MakeBase(et),
		Thread:  thread,
		Message: MakeMessage(m, user, embedded, parsed.PlainText),
	}
}
