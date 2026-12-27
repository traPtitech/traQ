package search

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/elastic/go-elasticsearch/v8/esapi"
	"github.com/gofrs/uuid"
	"github.com/samber/lo"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/utils/jsonutil"
	"github.com/traPtitech/traQ/utils/storage"
)

const (
	esRequiredVersionPrefix = "8."
	esIndexPrefix           = "traq_"
	esMessageIndex          = "message"
	esDateFormat            = "2006-01-02T15:04:05.000000000Z"

	esKnnTopK          = 1000
	esKnnNumCandidates = 2000
)

func getIndexName(index string) string {
	return esIndexPrefix + index
}

// ESEngineConfig Elasticsearch検索エンジン設定
type ESEngineConfig struct {
	// URL ESのURL
	URL string
	// Username ESのユーザー名
	Username string
	// Password ESのパスワード
	Password string
	// ImageSearch 画像検索設定
	ImageSearch ImageSearchConfig
}

// ImageSearchConfig 画像検索設定
type ImageSearchConfig struct {
	// URL 外部サーバーのURL (空の場合は画像検索無効)
	URL string
	// APIKey 外部サーバーのAPIキー
	APIKey string
	// WebhookURL ジョブ完了通知を受け取るURL (空の場合は通知を要求しない)
	WebhookURL string
	// TextTimeout テキスト埋め込みのタイムアウト
	TextTimeout time.Duration
	// JobTimeout 画像ジョブの完了待ち上限
	JobTimeout time.Duration
	// KnnSimilarity knn検索で要求する最小類似度 (0以下で無効)
	KnnSimilarity float64
}

// esEngine search.Engine 実装
type esEngine struct {
	client      *elasticsearch.Client
	mm          message.Manager
	cm          channel.Manager
	repo        repository.Repository
	images      *imageJobHandler
	imageTaskCh chan imageProcessTask
	l           *zap.Logger
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	closeOnce   sync.Once
}

// esImageVector 画像ごとのEmbeddingベクトル
type esImageVector struct {
	JobID  string    `json:"jobId"`
	FileID string    `json:"fileId"`
	Vector []float64 `json:"vector"`
}

// esMessageDoc Elasticsearchに入るメッセージの情報
type esMessageDoc struct {
	ID             uuid.UUID       `json:"-"`
	UserID         uuid.UUID       `json:"userId"`
	ChannelID      uuid.UUID       `json:"channelId"`
	IsPublic       bool            `json:"isPublic"`
	Bot            bool            `json:"bot"`
	Text           string          `json:"text"`
	CreatedAt      time.Time       `json:"createdAt"`
	UpdatedAt      time.Time       `json:"updatedAt"`
	To             []uuid.UUID     `json:"to"`
	Citation       []uuid.UUID     `json:"citation"`
	HasURL         bool            `json:"hasURL"`
	HasAttachments bool            `json:"hasAttachments"`
	HasImage       bool            `json:"hasImage"`
	HasVideo       bool            `json:"hasVideo"`
	HasAudio       bool            `json:"hasAudio"`
	ImageVectors   []esImageVector `json:"imageVector,omitempty"`
}

// esMessageDocUpdate Update用 Elasticsearchに入るメッセージの部分的な情報
type esMessageDocUpdate struct {
	Text           string           `json:"text"`
	UpdatedAt      time.Time        `json:"updatedAt"`
	Citation       []uuid.UUID      `json:"citation"`
	HasURL         bool             `json:"hasURL"`
	HasAttachments bool             `json:"hasAttachments"`
	HasImage       bool             `json:"hasImage"`
	HasVideo       bool             `json:"hasVideo"`
	HasAudio       bool             `json:"hasAudio"`
	ImageVectors   *[]esImageVector `json:"imageVector,omitempty"`
}

type esCreateIndexBody struct {
	Mappings m `json:"mappings"`
	Settings m `json:"settings"`
}

type m map[string]any

// imageSearchAvailable 画像検索が利用可能かどうかを返す
func (e *esEngine) imageSearchAvailable() bool {
	return e.images.available()
}

func (e *esEngine) baseContext() context.Context {
	if e.ctx != nil {
		return e.ctx
	}
	return context.Background()
}

// esMessageMapping Elasticsearchに入るメッセージのマッピングを生成する
func esMessageMapping() m {
	properties := m{
		"userId": m{
			"type": "keyword",
		},
		"channelId": m{
			"type": "keyword",
		},
		"isPublic": m{
			"type": "boolean",
		},
		"bot": m{
			"type": "boolean",
		},
		"text": m{
			"type":     "text",
			"analyzer": "sudachi_analyzer",
			"fields": m{
				"literal": m{"type": "text", "analyzer": "literal_analyzer"},
			},
		},
		"createdAt": m{
			"type":   "date",
			"format": "strict_date_optional_time_nanos", // 2006-01-02T15:04:05.7891011Z
		},
		"updatedAt": m{
			"type":   "date",
			"format": "strict_date_optional_time_nanos",
		},
		"to": m{
			"type": "keyword",
		},
		"citation": m{
			"type": "keyword",
		},
		"hasURL": m{
			"type": "boolean",
		},
		"hasAttachments": m{
			"type": "boolean",
		},
		"hasImage": m{
			"type": "boolean",
		},
		"hasVideo": m{
			"type": "boolean",
		},
		"hasAudio": m{
			"type": "boolean",
		},
		"imageVector": esImageVectorMapping(),
	}
	return m{"properties": properties}
}

// esImageVectorMapping 画像ベクトル用のマッピング
func esImageVectorMapping() m {
	return m{
		"type": "nested",
		"properties": m{
			"jobId": m{
				"type": "keyword",
			},
			"fileId": m{
				"type": "keyword",
			},
			"vector": m{
				"type":       "dense_vector",
				"dims":       EmbeddingDimension,
				"index":      true,
				"similarity": "cosine",
			},
		},
	}
}

// esSetting Indexに追加するsetting情報
var esSetting = m{
	"index": m{
		"analysis": m{
			"tokenizer": m{
				"literal_tokenizer": m{"type": "ngram", "min_gram": 1, "max_gram": 1},
				"sudachi_tokenizer": m{
					"type": "sudachi_tokenizer",
				},
			},
			"filter": m{
				"sudachi_split_filter": m{
					"type": "sudachi_split",
					"mode": "search",
				},
			},
			"analyzer": m{
				"literal_analyzer": m{"type": "custom", "tokenizer": "literal_tokenizer"},
				"sudachi_analyzer": m{
					"tokenizer": "sudachi_tokenizer",
					"type":      "custom",
					"filter": []string{
						"sudachi_split_filter",
						"sudachi_normalizedform",
					},
					"discard_punctuation": true,
					"resources_path":      "/usr/share/elasticsearch/plugins/analysis-sudachi/",
					"settings_path":       "/usr/share/elasticsearch/plugins/analysis-sudachi/sudachi.json",
				},
			},
		},
	},
}

func newESClient(config ESEngineConfig, logger *zap.Logger) (*elasticsearch.Client, error) {
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{config.URL},
		Username:  config.Username,
		Password:  config.Password,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to init Elasticsearch: %w", err)
	}

	infoRes, err := client.Info()
	if err != nil {
		return nil, fmt.Errorf("failed to get Elasticsearch info: %w", err)
	}
	defer infoRes.Body.Close()

	if infoRes.IsError() {
		return nil, fmt.Errorf("failed to get Elasticsearch info: %s", infoRes.String())
	}

	var r struct {
		Version struct {
			Number string `json:"number"`
		} `json:"version"`
	}
	if err := jsonutil.Decode(infoRes.Body, &r); err != nil {
		return nil, fmt.Errorf("failed to unmarshal Elasticsearch info: %w", err)
	}

	if !strings.HasPrefix(r.Version.Number, esRequiredVersionPrefix) {
		return nil, fmt.Errorf("failed to init Elasticsearch: unsupported version (%s). expected major version %s", r.Version.Number, esRequiredVersionPrefix)
	}
	logger.Info(fmt.Sprintf("Using elasticsearch version %s", r.Version.Number))
	return client, nil
}

func ensureMessageIndex(client *elasticsearch.Client, logger *zap.Logger) error {
	existsRes, err := client.Indices.Exists([]string{getIndexName(esMessageIndex)})
	if err != nil {
		return fmt.Errorf("failed to check index exists: %w", err)
	}
	defer existsRes.Body.Close()

	if existsRes.IsError() && existsRes.StatusCode != http.StatusNotFound {
		return fmt.Errorf("failed to check index exists: %s", existsRes.String())
	}

	if existsRes.StatusCode == http.StatusNotFound {
		reqBody, err := jsonutil.Marshal(esCreateIndexBody{
			Mappings: esMessageMapping(),
			Settings: esSetting,
		})
		if err != nil {
			return fmt.Errorf("failed to init Elasticsearch: %w", err)
		}

		createIndexRes, err := client.Indices.Create(
			getIndexName(esMessageIndex),
			client.Indices.Create.WithBody(bytes.NewBuffer(reqBody)),
			client.Indices.Create.WithContext(context.Background()))
		if err != nil {
			return fmt.Errorf("failed to create Elasticsearch index: %w", err)
		}
		defer createIndexRes.Body.Close()

		if createIndexRes.IsError() || createIndexRes.StatusCode != http.StatusOK {
			return fmt.Errorf("failed to create Elasticsearch index: StatusCode: %v, ResponseBody: %s", createIndexRes.StatusCode, readESErrorBody(createIndexRes.Body))
		}
		return nil
	}

	// 既存のindexには画像検索用のマッピングが無い可能性があるため追加する
	reqBody, err := jsonutil.Marshal(m{"properties": m{"imageVector": esImageVectorMapping()}})
	if err != nil {
		return fmt.Errorf("failed to init Elasticsearch: %w", err)
	}

	putMappingRes, err := client.Indices.PutMapping(
		[]string{getIndexName(esMessageIndex)},
		bytes.NewReader(reqBody),
		client.Indices.PutMapping.WithContext(context.Background()))
	if err != nil {
		return fmt.Errorf("failed to update Elasticsearch index mapping: %w", err)
	}
	defer putMappingRes.Body.Close()

	if putMappingRes.IsError() {
		logger.Warn("failed to update Elasticsearch index mapping", zap.String("response", putMappingRes.String()))
	}
	return nil
}

// NewESEngine Elasticsearch検索エンジンを生成します
func NewESEngine(mm message.Manager, cm channel.Manager, repo repository.Repository, fs storage.FileStorage, logger *zap.Logger, config ESEngineConfig) (Engine, error) {
	client, err := newESClient(config, logger)
	if err != nil {
		return nil, err
	}
	if err := ensureMessageIndex(client, logger); err != nil {
		return nil, err
	}

	searchLogger := logger.Named("search")
	embeddingClient := NewEmbeddingClient(EmbeddingClientConfig{
		URL:         config.ImageSearch.URL,
		APIKey:      config.ImageSearch.APIKey,
		TextTimeout: config.ImageSearch.TextTimeout,
	})
	ctx, cancel := context.WithCancel(context.Background())

	engine := &esEngine{
		client: client,
		mm:     mm,
		cm:     cm,
		repo:   repo,
		images: &imageJobHandler{
			client:          client,
			repo:            repo,
			fs:              fs,
			embeddingClient: embeddingClient,
			imageConfig:     config.ImageSearch,
			l:               searchLogger,
		},
		l:      searchLogger,
		ctx:    ctx,
		cancel: cancel,
	}

	engine.wg.Add(1)
	go func() {
		defer engine.wg.Done()
		engine.syncLoop(ctx)
	}()

	if engine.imageSearchAvailable() {
		engine.imageTaskCh = make(chan imageProcessTask, imageTaskQueueSize)
		engine.wg.Add(2)
		go func() {
			defer engine.wg.Done()
			engine.images.submitWorker(ctx, engine.imageTaskCh)
		}()
		go func() {
			defer engine.wg.Done()
			engine.images.reconcileLoop(ctx)
		}()
	}

	return engine, nil
}

type searchQuery m

// esSearchSourceExcludes 検索結果で不要な大きなフィールドを_sourceから除外する
// imageVectorには4096次元のベクトルが含まれるため、ログやレスポンスを肥大化させないようにする
var esSearchSourceExcludes = m{"excludes": []string{"imageVector"}}

type searchBody struct {
	Query  searchQuery `json:"query,omitempty"`
	Source m           `json:"_source,omitempty"`
}

func newSearchBody(andQueries []searchQuery) searchBody {
	return searchBody{
		Query: searchQuery{
			"bool": boolQuery{
				Must: andQueries,
			},
		},
		Source: esSearchSourceExcludes,
	}
}

// ~N によるあいまい検索 (FUZZY) と近接検索 (NEAR/SLOP) は無効にする。
const simpleQueryFlags = "AND|NOT|OR|PREFIX|PHRASE|PRECEDENCE|ESCAPE|WHITESPACE"

type simpleQueryString struct {
	Query            string   `json:"query"`
	Fields           []string `json:"fields"`
	DefaultOperator  string   `json:"default_operator"`
	QuoteFieldSuffix string   `json:"quote_field_suffix"`
	Flags            string   `json:"flags"`
}

type boolQuery struct {
	Must   []searchQuery `json:"must,omitempty"`
	Should []searchQuery `json:"should,omitempty"`
}

type rangeQuery map[string]rangeParameters

type rangeParameters struct {
	Lt string `json:"lt,omitempty"`
	Gt string `json:"gt,omitempty"`
}

type termQuery map[string]termQueryParameter

type termQueryParameter struct {
	Value any `json:"value,omitempty"`
}

func (e *esEngine) Do(ctx context.Context, q *Query) (Result, error) {
	e.l.Debug("do search", zap.Reflect("q", q))

	var musts []searchQuery

	if q.Word.Valid {
		body := simpleQueryString{
			Query:            escapeQuotedParentheses(q.Word.V),
			Fields:           []string{"text"},
			DefaultOperator:  "AND",
			QuoteFieldSuffix: ".literal",
			Flags:            simpleQueryFlags,
		}
		musts = append(musts, searchQuery{"simple_query_string": body})
	}

	switch {
	case q.After.Valid && q.Before.Valid:
		musts = append(musts, searchQuery{"range": rangeQuery{"createdAt": rangeParameters{
			Gt: q.After.ValueOrZero().Format(esDateFormat),
			Lt: q.Before.ValueOrZero().Format(esDateFormat),
		}}})
	case q.After.Valid && !q.Before.Valid:
		musts = append(musts, searchQuery{"range": rangeQuery{"createdAt": rangeParameters{
			Gt: q.After.ValueOrZero().Format(esDateFormat),
		}}})
	case !q.After.Valid && q.Before.Valid:
		musts = append(musts, searchQuery{"range": rangeQuery{"createdAt": rangeParameters{
			Lt: q.Before.ValueOrZero().Format(esDateFormat),
		}}})
	}

	// チャンネル指定があるときはそのチャンネルを検索
	// そうでないときはPublicチャンネルを検索
	if q.In.Valid {
		musts = append(musts, searchQuery{"term": termQuery{"channelId": termQueryParameter{Value: q.In}}})
	} else {
		musts = append(musts, searchQuery{"term": termQuery{"isPublic": termQueryParameter{Value: true}}})
	}

	if len(q.To) > 0 {
		orQueries := make([]searchQuery, 0, len(q.To))
		for _, toID := range q.To {
			orQueries = append(orQueries, searchQuery{"term": termQuery{"to": termQueryParameter{Value: toID}}})
		}

		sq := searchQuery{"bool": boolQuery{Should: orQueries}}
		if len(q.To) == 1 {
			// OR検索が不要
			sq = orQueries[0]
		}

		musts = append(musts, sq)
	}

	if len(q.From) > 0 {
		fromIDs := lo.Uniq(q.From)
		groupMembers, err := e.repo.GetUserGroupMemberIDs(ctx, fromIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to get user group members for from: %w", err)
		}
		userIDs := make([]uuid.UUID, 0, len(q.From))
		for _, fromID := range fromIDs {
			if members, ok := groupMembers[fromID]; ok {
				userIDs = append(userIDs, members...)
			} else {
				userIDs = append(userIDs, fromID)
			}
		}

		if len(userIDs) == 0 {
			musts = append(musts, searchQuery{"match_none": m{}})
		} else {
			musts = append(musts, searchQuery{"terms": m{"userId": lo.Uniq(userIDs)}})
		}
	}

	if q.Citation.Valid {
		musts = append(musts, searchQuery{"term": termQuery{"citation": termQueryParameter{Value: q.Citation}}})
	}

	if q.Bot.Valid {
		musts = append(musts, searchQuery{"term": termQuery{"bot": termQueryParameter{Value: q.Bot}}})
	}

	if q.HasURL.Valid {
		musts = append(musts, searchQuery{"term": termQuery{"hasURL": termQueryParameter{Value: q.HasURL}}})
	}

	if q.HasAttachments.Valid {
		musts = append(musts, searchQuery{"term": termQuery{"hasAttachments": termQueryParameter{Value: q.HasAttachments}}})
	}

	if q.HasImage.Valid {
		musts = append(musts, searchQuery{"term": termQuery{"hasImage": termQueryParameter{Value: q.HasImage}}})
	}
	if q.HasVideo.Valid {
		musts = append(musts, searchQuery{"term": termQuery{"hasVideo": termQueryParameter{Value: q.HasVideo}}})
	}
	if q.HasAudio.Valid {
		musts = append(musts, searchQuery{"term": termQuery{"hasAudio": termQueryParameter{Value: q.HasAudio}}})
	}

	limit, offset := DefaultLimit, 0
	if q.Limit.Valid {
		limit = q.Limit.V
	}
	if q.Offset.Valid {
		offset = q.Offset.V
	}

	// NOTE: 現状`sort.Key`はそのままesのソートキーとして使える前提
	sort := q.GetSortKey()

	hasImageExcluded := q.HasImage.Valid && !q.HasImage.V
	if q.Word.Valid && !hasImageExcluded && e.imageSearchAvailable() {
		queryVector, err := e.images.embeddingClient.EmbedText(ctx, q.Word.V)
		if err == nil && queryVector != nil {
			return e.doHybridSearch(ctx, musts, queryVector, sort, limit, offset)
		}
		e.l.Debug("falling back to text-only search", zap.Error(err))
	}

	return e.doTextSearch(ctx, musts, sort, limit, offset)
}

// doTextSearch 通常のテキスト検索を実行する
func (e *esEngine) doTextSearch(ctx context.Context, musts []searchQuery, sort string, limit, offset int) (Result, error) {
	b, err := jsonutil.Marshal(newSearchBody(musts))
	if err != nil {
		return nil, fmt.Errorf("failed to marshal search query: %w", err)
	}

	sr, err := e.client.Search(
		e.client.Search.WithContext(ctx),
		e.client.Search.WithIndex(getIndexName(esMessageIndex)),
		e.client.Search.WithBody(bytes.NewBuffer(b)),
		e.client.Search.WithSort(sort),
		e.client.Search.WithSize(limit),
		e.client.Search.WithFrom(offset),
	)
	if err != nil {
		return nil, err
	}
	defer sr.Body.Close()

	if sr.IsError() {
		return nil, fmt.Errorf("failed to get search result: [%d] %s", sr.StatusCode, readESErrorBody(sr.Body))
	}

	return e.decodeSearchResult(ctx, sr, "search result")
}

// doHybridSearch テキスト検索とknn検索を和集合（OR）で統合し、指定されたソートキー順で返す
func (e *esEngine) doHybridSearch(ctx context.Context, musts []searchQuery, queryVector []float64, sort string, limit, offset int) (Result, error) {
	// queryとknnはORで統合され、指定されたタイムスタンプ順（createdAt/updatedAt）でソートされる。
	// 固定のkを使うことで、ページングを跨いでも結果集合とtotalHitsが一貫するようにする。
	textQuery := newSearchBody(musts)

	// knnにもテキスト検索以外のフィルタを適用する（公開範囲外のメッセージを除外するため）
	filters := make([]searchQuery, 0, len(musts))
	for _, q := range musts {
		if _, ok := q["simple_query_string"]; ok {
			continue
		}
		filters = append(filters, q)
	}

	knnQuery := m{
		"field":          "imageVector.vector",
		"query_vector":   queryVector,
		"k":              esKnnTopK,
		"num_candidates": esKnnNumCandidates,
	}
	if e.images.imageConfig.KnnSimilarity > 0 {
		knnQuery["similarity"] = e.images.imageConfig.KnnSimilarity
	}
	if len(filters) > 0 {
		knnQuery["filter"] = searchQuery{"bool": boolQuery{Must: filters}}
	}

	hybridBody := m{
		"query":   textQuery.Query,
		"knn":     knnQuery,
		"size":    limit,
		"from":    offset,
		"sort":    []string{sort},
		"_source": esSearchSourceExcludes,
	}

	b, err := jsonutil.Marshal(hybridBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal hybrid search query: %w", err)
	}

	sr, err := e.client.Search(
		e.client.Search.WithContext(ctx),
		e.client.Search.WithIndex(getIndexName(esMessageIndex)),
		e.client.Search.WithBody(bytes.NewBuffer(b)),
	)
	if err != nil {
		// ハイブリッド検索に失敗した場合はテキスト検索にフォールバック
		e.l.Warn("hybrid search failed, falling back to text search", zap.Error(err))
		return e.doTextSearch(ctx, musts, sort, limit, offset)
	}
	if sr.IsError() {
		errBody := readESErrorBody(sr.Body)
		sr.Body.Close()
		e.l.Warn("hybrid search returned error, falling back to text search",
			zap.Int("statusCode", sr.StatusCode),
			zap.String("body", errBody))
		return e.doTextSearch(ctx, musts, sort, limit, offset)
	}
	defer sr.Body.Close()

	return e.decodeSearchResult(ctx, sr, "hybrid search result")
}

func (e *esEngine) decodeSearchResult(ctx context.Context, sr *esapi.Response, logLabel string) (Result, error) {
	var res esSearchResponse
	if err := jsonutil.Decode(sr.Body, &res); err != nil {
		return nil, err
	}

	e.l.Debug(logLabel, zap.Reflect("hits", res.Hits))
	return e.parseResultFromResponse(ctx, res)
}

func (e *esEngine) Available() bool {
	// このクライアントにはライフサイクルが無いので、常にtrueを返す。
	return true
}

func (e *esEngine) Close() error {
	e.closeOnce.Do(func() {
		if e.cancel != nil {
			e.cancel()
		}
		e.wg.Wait()
	})
	return nil
}

// HandleImageWebhook embedding-serverからの完了通知を処理する
func (e *esEngine) HandleImageWebhook(ctx context.Context, jobID uuid.UUID) error {
	if e.images == nil {
		return ErrImageSearchUnavailable
	}
	return e.images.handleImageWebhook(ctx, jobID)
}
