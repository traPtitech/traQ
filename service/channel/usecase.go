//go:generate mockgen -source=$GOFILE -destination=mock_$GOPACKAGE/mock_$GOFILE
package channel

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/optional"
)

var (
	ErrChannelNotFound       = errors.New("channel not found")
	ErrChannelNameConflicts  = errors.New("channel name conflicts")
	ErrInvalidChannelName    = errors.New("invalid channel name")
	ErrInvalidChannelPath    = errors.New("invalid channel path")
	ErrInvalidChannelType    = errors.New("invalid channel type")
	ErrInvalidParentChannel  = errors.New("invalid parent channel")
	ErrTooDeepChannel        = errors.New("too deep channel")
	ErrChannelArchived       = errors.New("channel archived")
	ErrForcedNotification    = errors.New("forced notification channel")
	ErrInvalidChannel        = errors.New("invalid channel")
	ErrChannelThreadParent   = errors.New("parent channel is a thread channel")
	ErrParentMessageNotFound = errors.New("parent message not found")
	ErrInvalidThreadSort     = errors.New("invalid thread sort order")
	ErrThreadConflicts       = errors.New("thread conflict")
)

// UpdateChannelArgs はチャンネルの更新内容。
type UpdateChannelArgs struct {
	UpdaterID          uuid.UUID
	Name               optional.Of[string]
	Topic              optional.Of[string]
	Visibility         optional.Of[bool]
	ForcedNotification optional.Of[bool]
	Parent             optional.Of[uuid.UUID]
}

// UpdateThreadArgs はスレッドの更新内容。
type UpdateThreadArgs struct {
	UpdaterID  uuid.UUID
	Name       optional.Of[string]
	Visibility optional.Of[bool]
}

// ThreadChannelsQuery は親チャンネル直下のスレッドの取得条件。
type ThreadChannelsQuery struct {
	ParentID        uuid.UUID
	IncludeArchived bool
	Limit           int
	Offset          int
	Sort            ThreadChannelSort
}

// ThreadChannelSort スレッドのソート順
type ThreadChannelSort uint8

const (
	ThreadChannelSortCreatedAtDesc ThreadChannelSort = iota + 1
	ThreadChannelSortCreatedAtAsc
)

type EventsQuery struct {
	Channel   uuid.UUID
	Since     optional.Of[time.Time]
	Until     optional.Of[time.Time]
	Inclusive bool
	Limit     int
	Offset    int
	Asc       bool
}

// ReadChannelQuery は Until のメッセージを既読範囲に含める。
type ReadChannelQuery struct {
	ChannelID uuid.UUID
	UserID    uuid.UUID
	Until     optional.Of[uuid.UUID]
}

// Resolver provides shared channel lookups for background services.
type Resolver interface {
	GetChannel(ctx context.Context, id uuid.UUID) (*model.Channel, error)
	GetChannelPathFromID(ctx context.Context, id uuid.UUID) string
	GetChannelFromPath(ctx context.Context, path string) (*model.Channel, error)
	GetDMChannelMembers(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error)
}

type Usecase interface {
	Resolver
	CreatePublicChannel(ctx context.Context, name string, parent, creatorID uuid.UUID) (*model.Channel, error)
	UpdateChannel(ctx context.Context, id uuid.UUID, args UpdateChannelArgs) error
	GetChannelEvents(ctx context.Context, query EventsQuery) ([]*model.ChannelEvent, bool, error)
	ReadChannel(ctx context.Context, query ReadChannelQuery) error
	GetUserUnreadChannels(ctx context.Context, userID uuid.UUID) ([]*model.UserUnreadChannel, error)
	GetChannelStats(ctx context.Context, channelID uuid.UUID, excludeDeletedMessages bool) (*model.ChannelStats, error)
	PublicChannelsJSON(ctx context.Context, includeArchivedThreads bool) json.RawMessage
	GetChannelSubscriptions(ctx context.Context, userID uuid.UUID) ([]*model.UserSubscribeChannel, error)
	GetThreadSubscriptionDefaults(ctx context.Context, userID uuid.UUID) ([]*model.UserThreadSubscriptionDefault, error)
	GetThreadSubscriptions(ctx context.Context, userID uuid.UUID) ([]*model.UserThreadSubscription, error)
	GetThreadSubscription(ctx context.Context, userID, channelID uuid.UUID) (*model.UserThreadSubscription, error)
	SetThreadSubscription(ctx context.Context, userID, channelID uuid.UUID, level model.ChannelSubscribeLevel) error
	SetThreadSubscriptionDefault(ctx context.Context, userID, channelID uuid.UUID, level model.ChannelSubscribeLevel) error

	GetChannelSubscribers(ctx context.Context, channelID uuid.UUID) ([]uuid.UUID, error)
	SetChannelSubscribers(ctx context.Context, channelID uuid.UUID, on []uuid.UUID, updaterID uuid.UUID) error
	EditChannelSubscribers(ctx context.Context, channelID uuid.UUID, on, off []uuid.UUID, updaterID uuid.UUID) error
	SetChannelSubscription(ctx context.Context, userID, channelID uuid.UUID, level model.ChannelSubscribeLevel) error

	GetDMChannel(ctx context.Context, user1, user2 uuid.UUID) (*model.Channel, error)
	GetDMChannelMapping(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]uuid.UUID, error)

	GetThread(ctx context.Context, id uuid.UUID) (*model.Thread, error)
	GetThreadNames(ctx context.Context, parentID uuid.UUID) (map[string]uuid.UUID, error)
	CreateThreadChannel(ctx context.Context, name string, parent, creatorID uuid.UUID) (*model.Thread, error)
	GetThreadChannels(ctx context.Context, query ThreadChannelsQuery) ([]*model.Thread, error)
	UpdateThread(ctx context.Context, id uuid.UUID, args UpdateThreadArgs) error

	IsChannelAccessibleToUser(ctx context.Context, userID, channelID uuid.UUID) (bool, error)
	IsPublicChannel(ctx context.Context, id uuid.UUID) bool
	IsThreadChannel(ctx context.Context, id uuid.UUID) (bool, error)

	// Wait チャンネル履歴の記録完了を待ちます
	Wait()
}
