package search

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/message"
	"github.com/traPtitech/traQ/utils/storage"
)

func TestEsMessageMapping_ImageVector(t *testing.T) {
	t.Parallel()

	properties := esMessageMapping()["properties"].(m)

	imageVector, ok := properties["imageVector"].(m)
	if assert.True(t, ok, "imageVector must be mapped") {
		assert.Equal(t, "nested", imageVector["type"])

		nested := imageVector["properties"].(m)
		vector := nested["vector"].(m)
		assert.Equal(t, "dense_vector", vector["type"])
		assert.Equal(t, EmbeddingDimension, vector["dims"])
		assert.Equal(t, "cosine", vector["similarity"])
		for _, field := range []string{"jobId", "fileId"} {
			assert.Equal(t, "keyword", nested[field].(m)["type"], "%s must be keyword", field)
		}
	}
}

func TestIsEmbeddableImage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		meta *model.FileMeta
		want bool
	}{
		{"png", &model.FileMeta{Mime: "image/png", Size: 1}, true},
		{"jpeg", &model.FileMeta{Mime: "image/jpeg", Size: 1}, true},
		{"webp", &model.FileMeta{Mime: "image/webp", Size: 1}, true},
		{"gif", &model.FileMeta{Mime: "image/gif", Size: 1}, false},
		{"animated", &model.FileMeta{Mime: "image/png", Size: 1, IsAnimatedImage: true}, false},
		{"too-large", &model.FileMeta{Mime: "image/png", Size: maxEmbeddingImageSize + 1}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, isEmbeddableImage(tt.meta))
		})
	}
}

func TestESEngine_GetAttributes_DeduplicatesImages(t *testing.T) {
	t.Parallel()

	f1 := uuid.Must(uuid.NewV4())
	f2 := uuid.Must(uuid.NewV4())
	repo := &searchTestRepository{
		files: map[uuid.UUID]*model.FileMeta{
			f1: {ID: f1, Name: "1.png", Mime: "image/png", Size: 10},
			f2: {ID: f2, Name: "2.png", Mime: "image/png", Size: 10},
		},
	}
	engine := &esEngine{repo: repo, l: zap.NewNop()}

	msg := &model.Message{
		Text: fmt.Sprintf(`!{"type":"file","raw":"","id":"%s"} !{"type":"file","raw":"","id":"%s"} !{"type":"file","raw":"","id":"%s"}`, f1, f2, f1),
	}
	attr := engine.getAttributes(t.Context(), msg, message.Parse(msg.Text))
	assert.True(t, attr.HasImage)
	assert.True(t, attr.HasAttachments)
	assert.Equal(t, []uuid.UUID{f1, f2}, attr.ImageFileIDs)
}

func TestSyncNewMessages_DoesNotSubmitImagesOnBulkError(t *testing.T) {
	t.Parallel()

	f1 := uuid.Must(uuid.NewV4())
	repo := &searchTestRepository{
		getUserErr: errors.New("db error"),
		files: map[uuid.UUID]*model.FileMeta{
			f1: {ID: f1, Name: "1.png", Mime: "image/png", Size: 10, Type: model.FileTypeUserFile},
		},
	}
	fs := storage.NewInMemoryFileStorage()
	require.NoError(t, fs.SaveByKey(bytes.NewReader([]byte("img")), f1.String(), "1.png", "image/png", model.FileTypeUserFile))

	var mu sync.Mutex
	var submitted []string
	client := newSearchTestESClient(t, func(*http.Request) (*http.Response, error) {
		return searchTestResponse(http.StatusOK, `{"took":1,"errors":false,"items":[]}`), nil
	})

	engine := &esEngine{
		client: client,
		repo:   repo,
		cm:     &searchTestChannelManager{public: true},
		l:      zap.NewNop(),
		images: &imageJobHandler{
			client: client,
			repo:   repo,
			fs:     fs,
			embeddingClient: &searchTestEmbeddingClient{
				available: true,
				submitImageFn: func(_ context.Context, filename, _ string, _ io.Reader, _ string) (uuid.UUID, error) {
					mu.Lock()
					submitted = append(submitted, filename)
					mu.Unlock()
					return uuid.Must(uuid.NewV4()), nil
				},
			},
			l: zap.NewNop(),
		},
	}

	now := time.Now()
	msg := &model.Message{
		ID:        uuid.Must(uuid.NewV4()),
		UserID:    uuid.Must(uuid.NewV4()),
		ChannelID: uuid.Must(uuid.NewV4()),
		Text:      fmt.Sprintf(`!{"type":"file","raw":"","id":"%s"}`, f1),
		CreatedAt: now,
		UpdatedAt: now,
	}

	err := syncNewMessages(t.Context(), engine, []*model.Message{msg}, now, now.Add(-time.Minute), nil)
	assert.Error(t, err)
	engine.wg.Wait()
	assert.Empty(t, submitted)
}

func TestSyncNewMessages_SubmitsDeduplicatedImages(t *testing.T) {
	t.Parallel()

	f1 := uuid.Must(uuid.NewV4())
	f2 := uuid.Must(uuid.NewV4())
	repo := &searchTestRepository{
		files: map[uuid.UUID]*model.FileMeta{
			f1: {ID: f1, Name: "1.png", Mime: "image/png", Size: 10, Type: model.FileTypeUserFile},
			f2: {ID: f2, Name: "2.png", Mime: "image/png", Size: 10, Type: model.FileTypeUserFile},
		},
	}
	fs := storage.NewInMemoryFileStorage()
	require.NoError(t, fs.SaveByKey(bytes.NewReader([]byte("img1")), f1.String(), "1.png", "image/png", model.FileTypeUserFile))
	require.NoError(t, fs.SaveByKey(bytes.NewReader([]byte("img2")), f2.String(), "2.png", "image/png", model.FileTypeUserFile))

	var mu sync.Mutex
	var submitted []string
	client := newSearchTestESClient(t, func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, "/traq_message/_bulk", req.URL.Path)
		return searchTestResponse(http.StatusOK, `{"took":1,"errors":false,"items":[]}`), nil
	})

	engine := &esEngine{
		client: client,
		repo:   repo,
		cm:     &searchTestChannelManager{public: true},
		l:      zap.NewNop(),
		images: &imageJobHandler{
			client: client,
			repo:   repo,
			fs:     fs,
			embeddingClient: &searchTestEmbeddingClient{
				available: true,
				submitImageFn: func(_ context.Context, filename, _ string, _ io.Reader, _ string) (uuid.UUID, error) {
					mu.Lock()
					submitted = append(submitted, filename)
					mu.Unlock()
					return uuid.Must(uuid.NewV4()), nil
				},
			},
			l: zap.NewNop(),
		},
	}

	now := time.Now()
	msg := &model.Message{
		ID:        uuid.Must(uuid.NewV4()),
		UserID:    uuid.Must(uuid.NewV4()),
		ChannelID: uuid.Must(uuid.NewV4()),
		Text:      fmt.Sprintf(`!{"type":"file","raw":"","id":"%s"} !{"type":"file","raw":"","id":"%s"} !{"type":"file","raw":"","id":"%s"}`, f1, f2, f1),
		CreatedAt: now,
		UpdatedAt: now,
	}

	err := syncNewMessages(t.Context(), engine, []*model.Message{msg}, now, now.Add(-time.Minute), nil)
	assert.NoError(t, err)
	engine.wg.Wait()
	assert.Equal(t, []string{"1.png", "2.png"}, submitted)
}

func TestESEngine_ConvertMessageUpdated_ImageVector(t *testing.T) {
	t.Parallel()

	f1 := uuid.Must(uuid.NewV4())
	repo := &searchTestRepository{
		files: map[uuid.UUID]*model.FileMeta{
			f1: {ID: f1, Name: "1.png", Mime: "image/png", Size: 10},
		},
	}
	engine := &esEngine{repo: repo, l: zap.NewNop()}

	t.Run("clears imageVector when images are removed", func(t *testing.T) {
		t.Parallel()

		msg := &model.Message{Text: "plain text"}
		doc := engine.convertMessageUpdated(t.Context(), msg, message.Parse(msg.Text))
		assert.False(t, doc.HasImage)
		if assert.NotNil(t, doc.ImageVectors) {
			assert.Empty(t, *doc.ImageVectors)
		}
	})

	t.Run("preserves imageVector when image remains", func(t *testing.T) {
		t.Parallel()

		msg := &model.Message{Text: fmt.Sprintf(`!{"type":"file","raw":"","id":"%s"}`, f1)}
		doc := engine.convertMessageUpdated(t.Context(), msg, message.Parse(msg.Text))
		assert.True(t, doc.HasImage)
		assert.Nil(t, doc.ImageVectors)
	})
}

func TestESEngine_EnqueueImageTasks_DropsWhenQueueFull(t *testing.T) {
	t.Parallel()

	engine := &esEngine{
		imageTaskCh: make(chan imageProcessTask, 1),
		images: &imageJobHandler{
			embeddingClient: &searchTestEmbeddingClient{available: true},
			l:               zap.NewNop(),
		},
		l: zap.NewNop(),
	}

	t1 := imageProcessTask{MessageID: uuid.Must(uuid.NewV4()), FileID: uuid.Must(uuid.NewV4())}
	t2 := imageProcessTask{MessageID: uuid.Must(uuid.NewV4()), FileID: uuid.Must(uuid.NewV4())}
	engine.enqueueImageTasks([]imageProcessTask{t1, t2})

	if assert.Len(t, engine.imageTaskCh, 1) {
		assert.Equal(t, t1, <-engine.imageTaskCh)
	}
}
