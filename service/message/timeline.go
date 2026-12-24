package message

import (
	"time"

	"github.com/traPtitech/traQ/model"
)

type Timeline interface {
	Query() TimelineQuery
	Records() []*model.Message
	HasMore() bool
	RetrievedAt() time.Time
}
