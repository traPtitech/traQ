package event

import (
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/optional"
)

// ChannelCreatedPayload ChannelCreated のペイロード
type ChannelCreatedPayload struct {
	ChannelID uuid.UUID      `hub:"channel_id"`
	Channel   *model.Channel `hub:"channel"`
	Private   bool           `hub:"private"`
}

func (ChannelCreatedPayload) TopicName() string { return ChannelCreated }

// ThreadCreatedPayload ThreadCreated のペイロード
type ThreadCreatedPayload struct {
	ChannelID uuid.UUID     `hub:"channel_id"`
	Thread    *model.Thread `hub:"thread"` // Channel は設定済み
}

func (ThreadCreatedPayload) TopicName() string { return ThreadCreated }

// ThreadUpdatedPayload ThreadUpdated のペイロード
type ThreadUpdatedPayload struct {
	ChannelID uuid.UUID     `hub:"channel_id"`
	Thread    *model.Thread `hub:"thread"` // Channel は設定済み
}

func (ThreadUpdatedPayload) TopicName() string { return ThreadUpdated }

// ChannelUpdatedPayload ChannelUpdated のペイロード
type ChannelUpdatedPayload struct {
	ChannelID uuid.UUID `hub:"channel_id"`
	Private   bool      `hub:"private"`
}

func (ChannelUpdatedPayload) TopicName() string { return ChannelUpdated }

// ChannelTopicUpdatedPayload ChannelTopicUpdated のペイロード
type ChannelTopicUpdatedPayload struct {
	ChannelID uuid.UUID `hub:"channel_id"`
	Topic     string    `hub:"topic"`
	UpdaterID uuid.UUID `hub:"updater_id"`
}

func (ChannelTopicUpdatedPayload) TopicName() string { return ChannelTopicUpdated }

// ChannelDeletedPayload ChannelDeleted のペイロード
type ChannelDeletedPayload struct {
	ChannelID uuid.UUID `hub:"channel_id"`
	Private   bool      `hub:"private"`
}

func (ChannelDeletedPayload) TopicName() string { return ChannelDeleted }

type ReadBoundary struct {
	ID        uuid.UUID `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
}

// ChannelReadPayload ChannelRead のペイロード
type ChannelReadPayload struct {
	UserID          uuid.UUID                 `hub:"user_id"`
	ChannelID       uuid.UUID                 `hub:"channel_id"`
	Until           optional.Of[ReadBoundary] `hub:"until"`
	ReadMessagesNum int                       `hub:"read_messages_num"`
}

func (ChannelReadPayload) TopicName() string { return ChannelRead }

// ChannelStaredPayload ChannelStared のペイロード
type ChannelStaredPayload struct {
	UserID    uuid.UUID `hub:"user_id"`
	ChannelID uuid.UUID `hub:"channel_id"`
}

func (ChannelStaredPayload) TopicName() string { return ChannelStared }

// ChannelUnstaredPayload ChannelUnstared のペイロード
type ChannelUnstaredPayload struct {
	UserID    uuid.UUID `hub:"user_id"`
	ChannelID uuid.UUID `hub:"channel_id"`
}

func (ChannelUnstaredPayload) TopicName() string { return ChannelUnstared }

// ChannelSubscribersChangedPayload ChannelSubscribersChanged のペイロード
type ChannelSubscribersChangedPayload struct {
	ChannelID     uuid.UUID   `hub:"channel_id"`
	SubscriberIDs []uuid.UUID `hub:"subscriber_ids"`
}

func (ChannelSubscribersChangedPayload) TopicName() string { return ChannelSubscribersChanged }

// ThreadSubscribersChangedPayload ThreadSubscribersChanged のペイロード
type ThreadSubscribersChangedPayload ChannelSubscribersChangedPayload

func (ThreadSubscribersChangedPayload) TopicName() string { return ThreadSubscribersChanged }

// ThreadDefaultSubscribersChangedPayload ThreadDefaultSubscribersChanged のペイロード。ChannelID は親チャンネルの ID。
type ThreadDefaultSubscribersChangedPayload ChannelSubscribersChangedPayload

func (ThreadDefaultSubscribersChangedPayload) TopicName() string {
	return ThreadDefaultSubscribersChanged
}

var (
	_ Payload = ChannelCreatedPayload{}
	_ Payload = ThreadCreatedPayload{}
	_ Payload = ThreadUpdatedPayload{}
	_ Payload = ChannelUpdatedPayload{}
	_ Payload = ChannelTopicUpdatedPayload{}
	_ Payload = ChannelDeletedPayload{}
	_ Payload = ChannelReadPayload{}
	_ Payload = ChannelStaredPayload{}
	_ Payload = ChannelUnstaredPayload{}
	_ Payload = ChannelSubscribersChangedPayload{}
	_ Payload = ThreadSubscribersChangedPayload{}
	_ Payload = ThreadDefaultSubscribersChangedPayload{}
)
