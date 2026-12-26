package message

import (
	"github.com/gofrs/uuid"
	traqruntime "github.com/traPtitech/traq-flavored-markdown/packages/runtimes/traq/go"
)

// EmbeddedInfo is an embedding extracted by the Rust preset.
type EmbeddedInfo = traqruntime.EmbeddedInfo

// ParseResult adapts the Rust processing result to traQ event and bot payloads.
type ParseResult struct {
	Embeddings       []*EmbeddedInfo
	PlainText        string
	Mentions         []uuid.UUID
	GroupMentions    []uuid.UUID
	ChannelLink      []uuid.UUID
	Attachments      []uuid.UUID
	Citation         []uuid.UUID
	notificationText string
}

// NotificationText returns the notification text formatted by the Rust preset.
func (pr *ParseResult) NotificationText() string { return pr.notificationText }
