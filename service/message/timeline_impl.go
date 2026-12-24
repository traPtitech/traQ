package message

import (
	"time"

	"github.com/traPtitech/traQ/model"
)

type timeline struct {
	query       TimelineQuery
	records     []*model.Message
	more        bool
	retrievedAt time.Time
}

func (t *timeline) Query() TimelineQuery {
	return t.query
}

func (t *timeline) Records() []*model.Message {
	return t.records
}

func (t *timeline) HasMore() bool {
	return t.more
}

func (t *timeline) RetrievedAt() time.Time {
	return t.retrievedAt
}
