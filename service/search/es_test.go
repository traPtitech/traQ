package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/gofrs/uuid"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/utils/optional"
)

func TestESEngine_Do_From(t *testing.T) {
	t.Parallel()

	user1 := uuid.Must(uuid.NewV4())
	user2 := uuid.Must(uuid.NewV4())
	user3 := uuid.Must(uuid.NewV4())
	group1 := uuid.Must(uuid.NewV4())
	group2 := uuid.Must(uuid.NewV4())
	emptyGroup := uuid.Must(uuid.NewV4())
	largeGroup := uuid.Must(uuid.NewV4())
	unknownID := uuid.Must(uuid.NewV4())
	groups := map[uuid.UUID]*model.UserGroup{
		group1: {
			ID: group1,
			Members: []*model.UserGroupMember{
				{UserID: user1}, {UserID: user2},
			},
		},
		group2: {
			ID: group2,
			Members: []*model.UserGroupMember{
				{UserID: user2}, {UserID: user3},
			},
		},
		emptyGroup: {ID: emptyGroup},
		largeGroup: {ID: largeGroup},
	}
	largeGroupUsers := make([]uuid.UUID, 1500)
	for i := range largeGroupUsers {
		largeGroupUsers[i] = uuid.Must(uuid.NewV4())
		groups[largeGroup].Members = append(groups[largeGroup].Members, &model.UserGroupMember{UserID: largeGroupUsers[i]})
	}

	for _, tc := range []struct {
		name      string
		from      []uuid.UUID
		wantUsers []uuid.UUID
	}{
		{name: "no from filter"},
		{name: "user", from: []uuid.UUID{user1}, wantUsers: []uuid.UUID{user1}},
		{name: "multiple users", from: []uuid.UUID{user1, user2}, wantUsers: []uuid.UUID{user1, user2}},
		{name: "group", from: []uuid.UUID{group1}, wantUsers: []uuid.UUID{user1, user2}},
		{name: "overlapping groups", from: []uuid.UUID{group1, group2}, wantUsers: []uuid.UUID{user1, user2, user3}},
		{name: "user and group", from: []uuid.UUID{user3, group1}, wantUsers: []uuid.UUID{user3, user1, user2}},
		{name: "user also in group", from: []uuid.UUID{user1, group1}, wantUsers: []uuid.UUID{user1, user2}},
		{name: "empty group", from: []uuid.UUID{emptyGroup}},
		{name: "empty group and user", from: []uuid.UUID{emptyGroup, user1}, wantUsers: []uuid.UUID{user1}},
		{name: "unknown ID", from: []uuid.UUID{unknownID}, wantUsers: []uuid.UUID{unknownID}},
		{name: "duplicate IDs", from: []uuid.UUID{group1, group1, user1, user1}, wantUsers: []uuid.UUID{user1, user2}},
		{name: "large group", from: []uuid.UUID{largeGroup}, wantUsers: largeGroupUsers},
		{name: "many source IDs", from: largeGroupUsers, wantUsers: largeGroupUsers},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			repo := &searchTestRepository{groups: groups}
			var requestBody string
			client, err := elasticsearch.NewClient(elasticsearch.Config{
				Transport: searchTestTransport(func(req *http.Request) (*http.Response, error) {
					assert.Equal(t, "/traq_message/_search", req.URL.Path)
					body, err := io.ReadAll(req.Body)
					if err != nil {
						return nil, err
					}
					requestBody = string(body)
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"X-Elastic-Product": []string{"Elasticsearch"}},
						Body:       io.NopCloser(strings.NewReader(`{"hits":{"total":{"value":0},"hits":[]}}`)),
					}, nil
				}),
			})
			require.NoError(t, err)
			engine := &esEngine{client: client, repo: repo, mm: &searchTestMessageManager{}, l: zap.NewNop()}
			query := &Query{From: tc.from}

			result, err := engine.Do(context.Background(), query)
			require.NoError(t, err)
			assert.Zero(t, result.TotalHits())
			assert.Empty(t, result.Hits())

			wantFrom := ""
			if len(tc.from) > 0 {
				if len(tc.wantUsers) == 0 {
					wantFrom = `,{"match_none":{}}`
				} else {
					usersJSON, err := json.Marshal(tc.wantUsers)
					require.NoError(t, err)
					wantFrom = fmt.Sprintf(`,{"terms":{"userId":%s}}`, usersJSON)
				}
			}
			assert.JSONEq(t, fmt.Sprintf(`{"query":{"bool":{"must":[{"term":{"isPublic":{"value":true}}}%s]}},"_source":{"excludes":["imageVector"]}}`, wantFrom), requestBody)
			if len(tc.from) == 0 {
				assert.Zero(t, repo.calls)
			} else {
				assert.Equal(t, 1, repo.calls, "all source IDs should be resolved in one batch")
				assert.ElementsMatch(t, lo.Uniq(tc.from), repo.requestedIDs)
			}
		})
	}
}

func TestESEngine_Do_FromGroupError(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("database unavailable")
	engine := &esEngine{
		repo: &searchTestRepository{err: wantErr},
		l:    zap.NewNop(),
	}
	result, err := engine.Do(context.Background(), &Query{From: []uuid.UUID{uuid.Must(uuid.NewV4())}})
	assert.Nil(t, result)
	assert.ErrorIs(t, err, wantErr)
}

func TestESEngine_Do_Context(t *testing.T) {
	t.Parallel()

	type contextKey struct{}
	for _, cancelAt := range []string{"none", "group lookup", "elasticsearch", "message loading"} {
		t.Run(cancelAt, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), contextKey{}, "search request"))
			defer cancel()
			repo := &searchTestRepository{}
			manager := &searchTestMessageManager{}
			var searchCtx context.Context
			client, err := elasticsearch.NewClient(elasticsearch.Config{
				DisableRetry: true,
				Transport: searchTestTransport(func(req *http.Request) (*http.Response, error) {
					searchCtx = req.Context()
					if cancelAt == "elasticsearch" {
						cancel()
						assert.ErrorIs(t, searchCtx.Err(), context.Canceled)
						return nil, context.Canceled
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"X-Elastic-Product": []string{"Elasticsearch"}},
						Body:       io.NopCloser(strings.NewReader(`{"hits":{"total":{"value":0},"hits":[]}}`)),
					}, nil
				}),
			})
			require.NoError(t, err)
			engine := &esEngine{client: client, repo: repo, mm: manager, l: zap.NewNop()}
			switch cancelAt {
			case "group lookup":
				cancel()
			case "message loading":
				manager.beforeGet = cancel
			}

			result, err := engine.Do(ctx, &Query{From: []uuid.UUID{uuid.Must(uuid.NewV4())}})
			if cancelAt == "none" {
				require.NoError(t, err)
				assert.NotNil(t, result)
			} else {
				assert.ErrorIs(t, err, context.Canceled)
				assert.Nil(t, result)
			}

			require.NotNil(t, repo.ctx)
			assert.Equal(t, "search request", repo.ctx.Value(contextKey{}))
			if cancelAt == "group lookup" {
				assert.Nil(t, searchCtx, "cancelled group lookups must stop before Elasticsearch")
			} else {
				require.NotNil(t, searchCtx)
				assert.Equal(t, "search request", searchCtx.Value(contextKey{}))
			}
			if cancelAt == "group lookup" || cancelAt == "elasticsearch" {
				assert.Nil(t, manager.ctx, "failed searches must stop before message loading")
			} else {
				require.NotNil(t, manager.ctx)
				assert.Equal(t, "search request", manager.ctx.Value(contextKey{}))
			}
		})
	}
}

func TestESEngine_Do_HybridSearch(t *testing.T) {
	t.Parallel()

	var requestBody string
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Transport: searchTestTransport(func(req *http.Request) (*http.Response, error) {
			assert.Equal(t, "/traq_message/_search", req.URL.Path)
			body, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}
			requestBody = string(body)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"X-Elastic-Product": []string{"Elasticsearch"}},
				Body:       io.NopCloser(strings.NewReader(`{"hits":{"total":{"value":0},"hits":[]}}`)),
			}, nil
		}),
	})
	require.NoError(t, err)
	engine := &esEngine{
		client: client,
		repo:   &searchTestRepository{},
		mm:     &searchTestMessageManager{},
		l:      zap.NewNop(),
		imageClient: &searchTestImageClient{
			available: true,
			vector:    []float64{0.1, 0.2, 0.3},
		},
		imageConfig: ImageSearchConfig{
			KnnBoost:      5,
			KnnSimilarity: 0.2,
		},
	}
	query := &Query{
		Word:   optional.From("cat"),
		Limit:  optional.From(10),
		Offset: optional.From(20),
	}

	_, err = engine.Do(context.Background(), query)
	require.NoError(t, err)

	assert.JSONEq(t, `{
		"query": {"bool": {"must": [
			{"simple_query_string": {"query": "cat", "fields": ["text"], "default_operator": "AND"}},
			{"term": {"isPublic": {"value": true}}}
		]}},
		"knn": {
			"field": "imageVector.vector",
			"query_vector": [0.1, 0.2, 0.3],
			"k": 30,
			"num_candidates": 100,
			"boost": 5,
			"similarity": 0.2,
			"filter": {"bool": {"must": [{"term": {"isPublic": {"value": true}}}]}}
		},
		"size": 10,
		"from": 20,
		"sort": ["createdAt:desc"],
		"_source": {"excludes": ["imageVector"]}
	}`, requestBody)
}

func TestNewESEngine_DisableSyncLoop(t *testing.T) {
	t.Parallel()

	var searchCalled atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"version":{"number":"8.12.0"}}`))
		case r.Method == http.MethodHead && r.URL.Path == "/traq_message":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut && r.URL.Path == "/traq_message/_mapping":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"acknowledged":true}`))
		case r.URL.Path == "/traq_message/_search":
			searchCalled.Store(true)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"hits":{"total":{"value":0},"hits":[]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	engine, err := NewESEngine(nil, nil, &searchTestRepository{}, nil, zap.NewNop(), ESEngineConfig{
		URL:             srv.URL,
		DisableSyncLoop: true,
	})
	require.NoError(t, err)

	time.Sleep(50 * time.Millisecond)
	assert.False(t, searchCalled.Load(), "syncLoop should not run when DisableSyncLoop is true")
	assert.NoError(t, engine.Close())
}

type searchTestRepository struct {
	repository.Repository
	groups       map[uuid.UUID]*model.UserGroup
	calls        int
	requestedIDs []uuid.UUID
	ctx          context.Context
	err          error
	jobsMu       sync.RWMutex
	jobs         map[uuid.UUID]*model.ImageEmbeddingJob
	files        map[uuid.UUID]*model.FileMeta
}

// newSearchTestRepositoryWithJobs 画像埋め込みジョブを持つテスト用リポジトリを生成する
func newSearchTestRepositoryWithJobs(jobs ...*model.ImageEmbeddingJob) *searchTestRepository {
	repo := &searchTestRepository{jobs: make(map[uuid.UUID]*model.ImageEmbeddingJob, len(jobs))}
	for _, job := range jobs {
		repo.jobs[job.JobID] = job
	}
	return repo
}

func (r *searchTestRepository) GetFileMeta(_ context.Context, fileID uuid.UUID) (*model.FileMeta, error) {
	if meta, ok := r.files[fileID]; ok {
		return meta, nil
	}
	return nil, repository.ErrNotFound
}

func (r *searchTestRepository) CreateImageEmbeddingJob(_ context.Context, job *model.ImageEmbeddingJob) error {
	r.jobsMu.Lock()
	defer r.jobsMu.Unlock()
	if r.jobs == nil {
		r.jobs = make(map[uuid.UUID]*model.ImageEmbeddingJob)
	}
	r.jobs[job.JobID] = job
	return nil
}

func (r *searchTestRepository) GetImageEmbeddingJob(_ context.Context, jobID uuid.UUID) (*model.ImageEmbeddingJob, error) {
	r.jobsMu.RLock()
	defer r.jobsMu.RUnlock()
	job, ok := r.jobs[jobID]
	if !ok {
		return nil, repository.ErrNotFound
	}
	return job, nil
}

func (r *searchTestRepository) UpdateImageEmbeddingJobStatus(_ context.Context, jobID uuid.UUID, status model.ImageEmbeddingJobStatus) error {
	r.jobsMu.Lock()
	defer r.jobsMu.Unlock()
	job, ok := r.jobs[jobID]
	if !ok {
		return repository.ErrNotFound
	}
	job.Status = status
	return nil
}

func (r *searchTestRepository) GetUnfinishedImageEmbeddingJobs(_ context.Context, limit int) ([]*model.ImageEmbeddingJob, error) {
	r.jobsMu.RLock()
	defer r.jobsMu.RUnlock()
	jobs := make([]*model.ImageEmbeddingJob, 0, len(r.jobs))
	for _, job := range r.jobs {
		if !job.Status.IsFinished() {
			jobs = append(jobs, job)
		}
	}
	if limit > 0 && len(jobs) > limit {
		jobs = jobs[:limit]
	}
	return jobs, nil
}

func (r *searchTestRepository) GetImageEmbeddingJobsByMessageIDs(_ context.Context, messageIDs []uuid.UUID) ([]*model.ImageEmbeddingJob, error) {
	r.jobsMu.RLock()
	defer r.jobsMu.RUnlock()
	idSet := make(map[uuid.UUID]struct{}, len(messageIDs))
	for _, id := range messageIDs {
		idSet[id] = struct{}{}
	}
	jobs := make([]*model.ImageEmbeddingJob, 0)
	for _, job := range r.jobs {
		if _, ok := idSet[job.MessageID]; ok {
			jobs = append(jobs, job)
		}
	}
	return jobs, nil
}

func (r *searchTestRepository) CountUnfinishedImageEmbeddingJobs(_ context.Context) (int64, error) {
	r.jobsMu.RLock()
	defer r.jobsMu.RUnlock()
	var count int64
	for _, job := range r.jobs {
		if !job.Status.IsFinished() {
			count++
		}
	}
	return count, nil
}

func (r *searchTestRepository) GetUserGroupMemberIDs(ctx context.Context, groupIDs []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error) {
	r.calls++
	r.requestedIDs = groupIDs
	r.ctx = ctx
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.err != nil {
		return nil, r.err
	}
	members := make(map[uuid.UUID][]uuid.UUID)
	for _, id := range groupIDs {
		if group, ok := r.groups[id]; ok {
			members[id] = []uuid.UUID{}
			for _, member := range group.Members {
				members[id] = append(members[id], member.UserID)
			}
		}
	}
	return members, nil
}

type searchTestMessageManager struct {
	message.Manager
	ctx       context.Context
	beforeGet func()
}

func (m *searchTestMessageManager) GetIn(ctx context.Context, _ []uuid.UUID) ([]message.Message, error) {
	m.ctx = ctx
	if m.beforeGet != nil {
		m.beforeGet()
	}
	return nil, ctx.Err()
}

type searchTestImageClient struct {
	available     bool
	vector        []float64
	status        ImageJobStatus
	submitImageFn func(ctx context.Context, filename, mimeType string, image io.Reader, webhookURL string) (uuid.UUID, error)
}

func (c *searchTestImageClient) EmbedText(context.Context, string) ([]float64, error) {
	return c.vector, nil
}

func (c *searchTestImageClient) SubmitImageJob(ctx context.Context, filename, mimeType string, image io.Reader, webhookURL string) (uuid.UUID, error) {
	if c.submitImageFn != nil {
		return c.submitImageFn(ctx, filename, mimeType, image, webhookURL)
	}
	return uuid.Nil, ErrImageSearchUnavailable
}

func (c *searchTestImageClient) GetJob(context.Context, uuid.UUID) (ImageJobStatus, []float64, error) {
	if c.status != "" {
		return c.status, c.vector, nil
	}
	return "", nil, ErrImageSearchUnavailable
}

func (c *searchTestImageClient) Available() bool {
	return c.available
}

type searchTestTransport func(*http.Request) (*http.Response, error)

func (f searchTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newSearchTestESClient(t *testing.T, handler searchTestTransport) *elasticsearch.Client {
	t.Helper()

	client, err := elasticsearch.NewClient(elasticsearch.Config{Transport: handler})
	require.NoError(t, err)
	return client
}

func searchTestResponse(statusCode int, body string) *http.Response {
	return &http.Response{
		StatusCode: statusCode,
		Header:     http.Header{"X-Elastic-Product": []string{"Elasticsearch"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}
