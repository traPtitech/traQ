package message

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/traPtitech/traq-flavored-markdown"
)

type markdownRuntime struct {
	mu         sync.RWMutex
	origin     string
	runtime    *tfm.Runtime
	messages   *tfm.Parser[*ParseResult]
	references *tfm.Parser[tfm.ReferenceEmbeddingPlan]
}

var markdownState = markdownRuntime{origin: "http://localhost:3000"}

// SetOrigin configures same-origin links before serving requests.
func SetOrigin(origin string) {
	markdownState.mu.Lock()
	defer markdownState.mu.Unlock()

	if markdownState.origin != origin {
		markdownState.origin = origin
		_ = markdownState.closeLocked()
	}
}

func (state *markdownRuntime) initializeLocked(ctx context.Context) error {
	if state.runtime != nil {
		return nil
	}

	runtime, err := tfm.NewRuntime(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if state.runtime == nil {
			_ = runtime.Close()
		}
	}()

	grammar, err := runtime.Compile(ctx, tfm.V1())
	if err != nil {
		return err
	}

	extractor, err := runtime.NewMessageExtractor(ctx, tfm.MessageExtractorOptions{Origin: state.origin})
	if err != nil {
		return err
	}

	renderer, err := runtime.NewPlainTextRenderer(ctx, tfm.PlainTextRendererOptions{Origin: state.origin})
	if err != nil {
		return err
	}

	messages, err := grammar.WithOutput(ctx, tfm.Combine(extractor, renderer, adaptExtraction))
	if err != nil {
		return err
	}

	references, err := grammar.WithOutput(ctx, tfm.PlanReferenceEmbedding())
	if err != nil {
		return err
	}

	state.runtime = runtime
	state.messages = messages
	state.references = references

	return nil
}

func (state *markdownRuntime) closeLocked() error {
	if state.runtime == nil {
		return nil
	}

	err := state.runtime.Close()
	state.runtime = nil
	state.messages = nil
	state.references = nil
	return err
}

func InitializeMarkdown(ctx context.Context) error {
	markdownState.mu.Lock()
	defer markdownState.mu.Unlock()

	return markdownState.initializeLocked(ctx)
}

func CloseMarkdown() error {
	markdownState.mu.Lock()
	defer markdownState.mu.Unlock()

	return markdownState.closeLocked()
}

func Parse(ctx context.Context, text string) (*ParseResult, error) {
	return parseWith(ctx, text, &markdownState.messages)
}

func planReferenceEmbedding(ctx context.Context, text string) (tfm.ReferenceEmbeddingPlan, error) {
	return parseWith(ctx, text, &markdownState.references)
}

func parseWith[T any](ctx context.Context, text string, parser **tfm.Parser[T]) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}

	markdownState.mu.RLock()
	for markdownState.runtime == nil {
		markdownState.mu.RUnlock()
		if err := InitializeMarkdown(ctx); err != nil {
			return zero, fmt.Errorf("initialize Markdown: %w", err)
		}
		markdownState.mu.RLock()
	}
	defer markdownState.mu.RUnlock()

	operationCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	result, err := (*parser).Parse(operationCtx, text)
	if err != nil {
		return zero, fmt.Errorf("process Markdown: %w", err)
	}

	return result, nil
}

func adaptExtraction(result tfm.MessageExtraction, notification string) (*ParseResult, error) {
	return &ParseResult{
		Embeddings:       embeddedInfos(result.References.Embeddings),
		PlainText:        result.MessageMarkdown,
		notificationText: notification,
		Mentions:         referenceIDs(result.References.Mentions),
		GroupMentions:    referenceIDs(result.References.GroupMentions),
		ChannelLink:      referenceIDs(result.References.ChannelLinks),
		Attachments:      referenceIDs(result.Attachments),
		Citation:         referenceIDs(result.Citations),
	}, nil
}

func embeddedInfos(values []EmbeddedInfo) []*EmbeddedInfo {
	infos := make([]*EmbeddedInfo, len(values))

	for i := range values {
		infos[i] = &values[i]
	}

	return infos
}

func referenceIDs(values []string) []uuid.UUID {
	if len(values) == 0 {
		return nil
	}

	ids := make([]uuid.UUID, len(values))

	for i, value := range values {
		ids[i] = uuid.Must(uuid.FromString(value))
	}

	return ids
}
