package message

import (
	"context"

	"github.com/gofrs/uuid"
	traqruntime "github.com/traPtitech/traq-flavored-markdown/packages/runtimes/traq/go"
)

// ReplaceMapper resolves application identities for the Rust embedding plan.
type ReplaceMapper interface {
	Channel(path string) (uuid.UUID, bool)
	Group(name string) (uuid.UUID, bool)
	User(name string) (uuid.UUID, bool)
}

type Replacer struct {
	mapper ReplaceMapper
}

func NewReplacer(mapper ReplaceMapper) *Replacer {
	return &Replacer{mapper: mapper}
}

// Replace delegates syntax and replacement rules to the shared Markdown SDK.
func (re *Replacer) Replace(ctx context.Context, source string) (string, error) {
	result, err := extractMarkdown(ctx, source)
	if err != nil {
		return "", err
	}

	return traqruntime.EmbedReferences(source, result.ReferenceEmbedding, re.resolve)
}

func (re *Replacer) resolve(kind traqruntime.ReferenceKind, name string) (string, bool) {
	var id uuid.UUID
	var found bool

	switch kind {
	case traqruntime.ReferenceKindUser:
		id, found = re.mapper.User(name)

	case traqruntime.ReferenceKindGroup:
		id, found = re.mapper.Group(name)

	case traqruntime.ReferenceKindChannel:
		id, found = re.mapper.Channel(name)
	}

	return id.String(), found
}
