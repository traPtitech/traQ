package message

import (
	"time"
)

type Timeline interface {
	Query() TimelineQuery
	Records() []*timelineMessage
	HasMore() bool
	RetrievedAt() time.Time
}
