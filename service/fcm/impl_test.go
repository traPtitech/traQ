package fcm

import (
	"context"
	"testing"

	"firebase.google.com/go/v4/messaging"
	"github.com/gofrs/uuid"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/counter"
	"github.com/traPtitech/traQ/utils/set"
)

type deviceRepository struct {
	repository.Repository
	tokens map[uuid.UUID][]string
}

func (r deviceRepository) GetDeviceTokens(context.Context, set.UUID) (map[uuid.UUID][]string, error) {
	return r.tokens, nil
}

type unreadCounter struct{ counter.UnreadMessageCounter }

func (unreadCounter) Get(uuid.UUID) int { return 3 }

func TestSendRecipientAndChannelIDs(t *testing.T) {
	payload := &Payload{ChannelID: uuid.Must(uuid.NewV4()).String(), Tag: "group"}
	first, second := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
	tokens := map[uuid.UUID][]string{first: {"a", "b"}, second: {"c"}}
	recipients := map[string]string{"a": first.String(), "b": first.String(), "c": second.String()}
	c := &clientImpl{
		repo:          deviceRepository{tokens: tokens},
		logger:        zap.NewNop(),
		unreadCounter: unreadCounter{},
		queue:         make(chan []*messaging.Message, 1),
	}

	for _, withUnread := range []bool{true, false} {
		if err := c.send(set.UUIDSetFromArray([]uuid.UUID{first, second}), payload, withUnread); err != nil {
			t.Fatal(err)
		}

		messages := <-c.queue
		if len(messages) != len(recipients) {
			t.Fatalf("got %d messages", len(messages))
		}

		for _, message := range messages {
			if got := message.Data["recipientId"]; got != recipients[message.Token] {
				t.Errorf("token %s has recipient %s", message.Token, got)
			}

			if got := message.Data["channelId"]; got != payload.ChannelID {
				t.Errorf("channelId = %q, want %q", got, payload.ChannelID)
			}

			if message.Data["tag"] != payload.Tag || message.APNS.Payload.Aps.ThreadID != payload.Tag {
				t.Error("notification tag or APNs thread ID changed")
			}

			badge := message.APNS.Payload.Aps.Badge
			if withUnread {
				if message.Data["unread"] != "3" || badge == nil || *badge != 3 {
					t.Error("missing unread count")
				}
			} else if _, ok := message.Data["unread"]; ok || badge != nil {
				t.Error("unexpected unread count")
			}
		}
	}
}
