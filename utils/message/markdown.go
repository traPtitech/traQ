package message

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	commonmark "github.com/traPtitech/traq-flavored-markdown/packages/plugins/commonmark/go"
	extensions "github.com/traPtitech/traq-flavored-markdown/packages/plugins/extensions/go"
	traq "github.com/traPtitech/traq-flavored-markdown/packages/plugins/traq/go"
	traqprofile "github.com/traPtitech/traq-flavored-markdown/packages/profiles/traq/go"
	traqruntime "github.com/traPtitech/traq-flavored-markdown/packages/runtimes/traq/go"
	markdown "github.com/traPtitech/traq-flavored-markdown/packages/sdk/go"
)

type markdownRuntime struct {
	mu        sync.RWMutex
	origin    string
	runtime   *traqruntime.Runtime
	parser    *markdown.Parser
	extractor *traqruntime.Extractor
	renderer  *traqruntime.PlainTextRenderer
}

var markdownState = markdownRuntime{origin: "http://localhost:3000"}

// SetOrigin configures same-origin links before serving requests.
func SetOrigin(origin string) {
	markdownState.mu.Lock()
	defer markdownState.mu.Unlock()

	markdownState.origin = origin
	markdownState.closeInstancesLocked()
}

func (state *markdownRuntime) initializedLocked() bool {
	return state.runtime != nil && state.parser != nil && state.extractor != nil && state.renderer != nil
}

func (state *markdownRuntime) initializeLocked(ctx context.Context) error {
	if state.runtime == nil {
		payloads := markdown.CombinePayloadFactories(commonmark.NewPayload, extensions.NewPayload, traq.NewPayload)
		runtime, err := traqruntime.NewBundledRuntime(ctx, payloads)
		if err != nil {
			return err
		}

		state.runtime = runtime
	}

	var err error
	if state.parser == nil {
		state.parser, err = state.runtime.NewParser(ctx, traqprofile.V1())
		if err != nil {
			return err
		}
	}

	if state.extractor == nil {
		state.extractor, err = state.runtime.NewExtractor(ctx, traqruntime.ExtractorOptions{Origin: state.origin})
		if err != nil {
			return err
		}
	}

	if state.renderer == nil {
		state.renderer, err = state.runtime.NewPlainTextRenderer(ctx, traqruntime.PlainTextOptions{Origin: state.origin})
		if err != nil {
			return err
		}
	}

	return nil
}

func (state *markdownRuntime) closeInstancesLocked() {
	if state.parser != nil {
		_ = state.parser.Close()
		state.parser = nil
	}

	if state.extractor != nil {
		_ = state.extractor.Close()
		state.extractor = nil
	}

	if state.renderer != nil {
		_ = state.renderer.Close()
		state.renderer = nil
	}
}

// InitializeMarkdown compiles and checks the embedded parser before startup.
func InitializeMarkdown(ctx context.Context) error {
	markdownState.mu.Lock()
	defer markdownState.mu.Unlock()

	return markdownState.initializeLocked(ctx)
}

// CloseMarkdown releases the compiled module and its instances.
func CloseMarkdown() error {
	markdownState.mu.Lock()
	defer markdownState.mu.Unlock()

	if markdownState.runtime == nil {
		return nil
	}

	err := markdownState.runtime.Close()
	markdownState.runtime = nil
	markdownState.parser = nil
	markdownState.extractor = nil
	markdownState.renderer = nil
	return err
}

// Parse collects extraction and notification text in a single Wasm call.
func Parse(ctx context.Context, text string) (*ParseResult, error) {
	var result *ParseResult
	err := markdownState.withDocument(ctx, text, func(ctx context.Context, document *markdown.DocumentBuilder, extractor *traqruntime.Extractor, renderer *traqruntime.PlainTextRenderer) error {
		extractionRef := extractor.Extract(document)
		notificationRef := renderer.Render(document)
		results, err := document.Collect(ctx)
		if err != nil {
			return err
		}

		extraction, err := extractionRef.Get(results)
		if err != nil {
			return err
		}

		notification, err := notificationRef.Get(results)
		if err != nil {
			return err
		}

		result = adaptExtraction(extraction, notification)
		return nil
	})

	return result, err
}

func planReferenceEmbedding(ctx context.Context, text string) (traqruntime.ReferenceEmbeddingPlan, error) {
	var plan traqruntime.ReferenceEmbeddingPlan
	err := markdownState.withDocument(ctx, text, func(ctx context.Context, document *markdown.DocumentBuilder, _ *traqruntime.Extractor, _ *traqruntime.PlainTextRenderer) error {
		ref := traqruntime.PlanReferenceEmbedding(document)
		results, err := document.Collect(ctx)
		if err != nil {
			return err
		}

		plan, err = ref.Get(results)
		return err
	})

	return plan, err
}

func (state *markdownRuntime) withDocument(ctx context.Context, text string, consume func(context.Context, *markdown.DocumentBuilder, *traqruntime.Extractor, *traqruntime.PlainTextRenderer) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	for {
		state.mu.RLock()
		if !state.initializedLocked() {
			state.mu.RUnlock()

			state.mu.Lock()
			var err error
			if !state.initializedLocked() {
				err = state.initializeLocked(ctx)
			}
			state.mu.Unlock()
			if err != nil {
				return fmt.Errorf("initialize Markdown: %w", err)
			}
			continue
		}

		parser := state.parser
		operationCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := consume(operationCtx, parser.Parse(text), state.extractor, state.renderer)
		cancel()
		state.mu.RUnlock()

		if err == nil {
			return nil
		}

		// Cancellation may close an instance. Recreate instances on the next request.
		state.mu.Lock()
		if state.parser == parser {
			state.closeInstancesLocked()
		}
		state.mu.Unlock()
		return fmt.Errorf("process Markdown: %w", err)
	}
}

func adaptExtraction(result traqruntime.Extraction, notification string) *ParseResult {
	return &ParseResult{
		Embeddings:       embeddedInfos(result.References.Embeddings),
		PlainText:        result.MessageText,
		notificationText: notification,
		Mentions:         referenceIDs(result.References.Mentions),
		GroupMentions:    referenceIDs(result.References.GroupMentions),
		ChannelLink:      referenceIDs(result.References.ChannelLinks),
		Attachments:      referenceIDs(result.Attachments),
		Citation:         referenceIDs(result.Citations),
	}
}

func embeddedInfos(values []traqruntime.EmbeddedInfo) []*EmbeddedInfo {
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
