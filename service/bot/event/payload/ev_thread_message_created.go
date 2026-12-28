package payload

import (
	"time"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/message"
)

// ThreadMessageCreated THREAD_MESSAGE_CREATEDイベントペイロード
type ThreadMessageCreated struct {
	Base
	Thread  Thread  `json:"thread"`
	Message Message `json:"message"`
}

func MakeThreadMessageCreated(et time.Time, thread Thread, m *model.Message, user model.UserInfo, parsed *message.ParseResult) *ThreadMessageCreated {
	embedded, _ := message.ExtractEmbedding(m.Text)
	return &ThreadMessageCreated{
		Base:    MakeBase(et),
		Thread:  thread,
		Message: MakeMessage(m, user, embedded, parsed.PlainText),
	}
}
