//go:generate mockgen -source=$GOFILE -destination=mock_$GOPACKAGE/mock_$GOFILE
package channel

import (
	"context"
	"errors"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/optional"
)

var (
	ErrNestedTreeUpdate      = errors.New("channel tree updates require an outermost transaction")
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
	ErrThreadConflicts       = errors.New("thread conflict")
)

type UpdateChannelArgs struct {
	UpdaterID          uuid.UUID
	Name               optional.Of[string]
	Topic              optional.Of[string]
	Visibility         optional.Of[bool]
	ForcedNotification optional.Of[bool]
	Parent             optional.Of[uuid.UUID]
}

type UpdateThreadArgs struct {
	UpdaterID uuid.UUID
	Name      optional.Of[string]
	Archived  optional.Of[bool]
}

type ThreadSort uint8

const (
	ThreadSortUnspecified ThreadSort = iota
	ThreadSortCreatedAtAsc
	ThreadSortCreatedAtDesc
)

type ThreadQuery struct {
	IncludeArchived bool
	Limit           int
	Offset          int
	Sort            ThreadSort
}

type EventsQuery struct {
	Since     optional.Of[time.Time]
	Until     optional.Of[time.Time]
	Inclusive bool
	Limit     int
	Offset    int
	Asc       bool
}

type Stats struct {
	TotalMessageCount int64 `json:"totalMessageCount"`
	Stamps            []struct {
		ID    uuid.UUID `json:"id"`
		Count int64     `json:"count"`
		Total int64     `json:"total"`
	} `json:"stamps"`
	Users []struct {
		ID           uuid.UUID `json:"id"`
		MessageCount int64     `json:"messageCount"`
	} `json:"users"`
	DateTime time.Time `json:"datetime"`
}

// Manager はチャンネル操作を提供する。公開ツリーを更新する CreatePublicChannel、
// UpdateChannel、ArchiveChannel、UnarchiveChannel、CreateThreadChannel、
// UpdateThread は既存の TX 内から呼ぶと ErrNestedTreeUpdate を返す。
type Manager interface {
	GetChannel(ctx context.Context, id uuid.UUID) (*model.Channel, error)
	GetChannelPathFromID(ctx context.Context, id uuid.UUID) string
	GetChannelFromPath(ctx context.Context, path string) (*model.Channel, error)
	CreatePublicChannel(ctx context.Context, name string, parent, creatorID uuid.UUID) (*model.Channel, error)
	UpdateChannel(ctx context.Context, id uuid.UUID, args UpdateChannelArgs) error
	GetChannelStats(ctx context.Context, channelID uuid.UUID, excludeDeletedMessages bool) (*Stats, error)
	GetChannelEvents(ctx context.Context, channelID uuid.UUID, query EventsQuery) (events []*model.ChannelEvent, more bool, err error)
	PublicChannelTree(ctx context.Context) Tree

	GetUserChannelSubscriptions(ctx context.Context, userID uuid.UUID) ([]*model.UserSubscribeChannel, error)
	GetThreadSubscriptionDefaults(ctx context.Context, userID uuid.UUID) ([]*model.UserThreadSubscriptionDefault, error)
	GetThreadSubscriptions(ctx context.Context, userID uuid.UUID) ([]*model.UserThreadSubscription, error)
	GetThreadSubscriptionLevel(ctx context.Context, userID, channelID uuid.UUID) (int, error)
	SetThreadSubscriptionDefault(ctx context.Context, userID, channelID uuid.UUID, level int) error
	SetThreadSubscription(ctx context.Context, userID, channelID uuid.UUID, level int) error
	GetChannelSubscribers(ctx context.Context, channelID uuid.UUID) ([]uuid.UUID, error)
	SetChannelSubscribers(ctx context.Context, channelID uuid.UUID, on []uuid.UUID, updaterID uuid.UUID) error
	EditChannelSubscribers(ctx context.Context, channelID uuid.UUID, on, off []uuid.UUID, updaterID uuid.UUID) error
	ChangeChannelSubscriptions(ctx context.Context, channelID uuid.UUID, subscriptions map[uuid.UUID]model.ChannelSubscribeLevel, keepOffLevel bool, updaterID uuid.UUID) error

	ArchiveChannel(ctx context.Context, id uuid.UUID, updaterID uuid.UUID) error
	UnarchiveChannel(ctx context.Context, id uuid.UUID, updaterID uuid.UUID) error

	GetDMChannel(ctx context.Context, user1, user2 uuid.UUID) (*model.Channel, error)
	GetDMChannelMembers(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error)
	GetDMChannelMapping(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]uuid.UUID, error)

	CreateThreadChannel(ctx context.Context, name string, parent, creatorID uuid.UUID) (*model.Thread, error)
	GetThreadParentMessageID(ctx context.Context, threadID uuid.UUID) (uuid.UUID, error)
	GetThreadChannels(ctx context.Context, parentID uuid.UUID, query ThreadQuery) ([]*model.Thread, error)
	UpdateThread(ctx context.Context, id uuid.UUID, args UpdateThreadArgs) error

	IsChannelAccessibleToUser(ctx context.Context, userID, channelID uuid.UUID) (bool, error)
	IsArchivedChannel(ctx context.Context, id uuid.UUID) (bool, error)
	IsPublicChannel(ctx context.Context, id uuid.UUID) bool
	IsThreadChannel(ctx context.Context, id uuid.UUID) (bool, error)

	// Wait マネージャーの処理の完了を待ちます
	Wait()
}
