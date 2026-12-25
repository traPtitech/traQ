package search

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/utils/jsonutil"
)

// EmbeddingDimension embedding-serverが返すベクトルの次元数
const EmbeddingDimension = 4096

const (
	maxEmbeddingTextLength = 8192
	maxEmbeddingImageSize  = 20 << 20
)

// errImageJobNotFound embedding-server上にジョブが存在しない(404)ことを表す
var errImageJobNotFound = errors.New("image embedding job not found")

// ImageSearchConfig 画像検索用外部サーバー設定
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

// ImageJobStatus embedding-serverの画像埋め込みジョブ状態
type ImageJobStatus string

const (
	// ImageJobPending 処理待ち
	ImageJobPending ImageJobStatus = "pending"
	// ImageJobProcessing 処理中
	ImageJobProcessing ImageJobStatus = "processing"
	// ImageJobCompleted 完了
	ImageJobCompleted ImageJobStatus = "completed"
	// ImageJobFailed 失敗
	ImageJobFailed ImageJobStatus = "failed"
)

// ImageSearchClient 画像検索用外部サーバークライアントインターフェース
type ImageSearchClient interface {
	// EmbedText テキストをベクトルに変換する（検索クエリ用）
	EmbedText(ctx context.Context, text string) ([]float64, error)
	// SubmitImageJob 画像を送信して埋め込みジョブを作成する
	SubmitImageJob(ctx context.Context, filename, contentType string, r io.Reader, webhookURL string) (uuid.UUID, error)
	// GetJob 埋め込みジョブの状態と結果を取得する
	GetJob(ctx context.Context, jobID uuid.UUID) (ImageJobStatus, []float64, error)
	// Available 外部サーバーが利用可能かどうか
	Available() bool
}

type httpImageSearchClient struct {
	baseURL     string
	apiKey      string
	textTimeout time.Duration
	client      *http.Client
}

// NewImageSearchClient 画像検索クライアントを生成する
func NewImageSearchClient(config ImageSearchConfig) ImageSearchClient {
	baseURL := strings.TrimRight(strings.TrimSpace(config.URL), "/")
	if baseURL == "" {
		return &nullImageSearchClient{}
	}
	return &httpImageSearchClient{
		baseURL:     baseURL,
		apiKey:      config.APIKey,
		textTimeout: config.TextTimeout,
		client: &http.Client{
			Timeout: 60 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *httpImageSearchClient) endpoint(path string) string {
	return c.baseURL + path
}

func (c *httpImageSearchClient) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint(path), body)
	if err != nil {
		return nil, err
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	return req, nil
}

type embeddingResult struct {
	Vector []float64 `json:"vector"`
}

type embeddingErrorResponse struct {
	Message string `json:"message"`
}

func (c *httpImageSearchClient) EmbedText(ctx context.Context, text string) ([]float64, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("embedding text is empty")
	}
	if utf8.RuneCountInString(text) > maxEmbeddingTextLength {
		return nil, fmt.Errorf("embedding text is too long (max %d characters)", maxEmbeddingTextLength)
	}

	timeout := c.textTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	body, err := jsonutil.Marshal(map[string]string{"text": text})
	if err != nil {
		return nil, err
	}

	for attempt := range 2 {
		vector, retryAfter, err := c.postText(ctx, body)
		if err != nil {
			return nil, err
		}
		if vector != nil {
			return vector, nil
		}

		// 503の場合はRetry-Afterに従って1回だけ再試行する
		if attempt > 0 {
			break
		}
		if retryAfter > 0 {
			if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= retryAfter {
				return nil, errors.New("embedding server is busy")
			}
			if err := waitWithContext(ctx, retryAfter); err != nil {
				return nil, err
			}
		}
	}
	return nil, errors.New("embedding server is busy")
}

// postText テキスト埋め込みを送信する。503の場合はvectorがnil、retryAfterに待機時間を返す。
func (c *httpImageSearchClient) postText(ctx context.Context, body []byte) (vector []float64, retryAfter time.Duration, err error) {
	req, err := c.newRequest(ctx, http.MethodPost, "/v1/embeddings/text", bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")

	res, err := c.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusServiceUnavailable {
		return nil, parseRetryAfter(res.Header.Get("Retry-After")), nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, 0, c.responseError(res)
	}

	var result embeddingResult
	if err := jsonutil.Decode(res.Body, &result); err != nil {
		return nil, 0, fmt.Errorf("failed to decode embedding response: %w", err)
	}
	if len(result.Vector) != EmbeddingDimension {
		return nil, 0, fmt.Errorf("unexpected embedding dimension: got %d, want %d", len(result.Vector), EmbeddingDimension)
	}
	return result.Vector, 0, nil
}

func (c *httpImageSearchClient) SubmitImageJob(ctx context.Context, filename, contentType string, r io.Reader, webhookURL string) (uuid.UUID, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	if filename == "" {
		filename = "image"
	}
	contentDisposition := mime.FormatMediaType("form-data", map[string]string{
		"name":     "images",
		"filename": filename,
	})
	if contentDisposition == "" {
		contentDisposition = mime.FormatMediaType("form-data", map[string]string{
			"name":     "images",
			"filename": "image",
		})
	}
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", contentDisposition)
	if contentType != "" {
		header.Set("Content-Type", contentType)
	}
	part, err := writer.CreatePart(header)
	if err != nil {
		return uuid.Nil, err
	}
	n, err := io.Copy(part, io.LimitReader(r, maxEmbeddingImageSize+1))
	if err != nil {
		return uuid.Nil, err
	}
	if n > maxEmbeddingImageSize {
		return uuid.Nil, fmt.Errorf("image size exceeds limit (%d bytes)", maxEmbeddingImageSize)
	}
	if webhookURL != "" {
		if err := writer.WriteField("webhook_url", webhookURL); err != nil {
			return uuid.Nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return uuid.Nil, err
	}

	req, err := c.newRequest(ctx, http.MethodPost, "/v1/embeddings/images", &buf)
	if err != nil {
		return uuid.Nil, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

	res, err := c.client.Do(req)
	if err != nil {
		return uuid.Nil, err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusAccepted {
		return uuid.Nil, c.responseError(res)
	}

	var result struct {
		ID string `json:"id"`
	}
	if err := jsonutil.Decode(res.Body, &result); err != nil {
		return uuid.Nil, fmt.Errorf("failed to decode embedding job response: %w", err)
	}
	jobID, err := uuid.FromString(result.ID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("invalid embedding job id: %w", err)
	}
	return jobID, nil
}

func (c *httpImageSearchClient) GetJob(ctx context.Context, jobID uuid.UUID) (ImageJobStatus, []float64, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/embeddings/jobs/"+url.PathEscape(jobID.String()), nil)
	if err != nil {
		return "", nil, err
	}

	res, err := c.client.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusNotFound {
		return "", nil, fmt.Errorf("%w: %w", errImageJobNotFound, c.responseError(res))
	}
	if res.StatusCode != http.StatusOK {
		return "", nil, c.responseError(res)
	}

	var result struct {
		ID     string           `json:"id"`
		Status ImageJobStatus   `json:"status"`
		Result *embeddingResult `json:"result"`
	}
	if err := jsonutil.Decode(res.Body, &result); err != nil {
		return "", nil, fmt.Errorf("failed to decode embedding job status: %w", err)
	}

	switch result.Status {
	case ImageJobPending, ImageJobProcessing, ImageJobFailed:
		return result.Status, nil, nil
	case ImageJobCompleted:
		if result.Result == nil || len(result.Result.Vector) != EmbeddingDimension {
			return "", nil, errors.New("embedding job completed without a valid vector")
		}
		return result.Status, result.Result.Vector, nil
	default:
		return "", nil, fmt.Errorf("unknown embedding job status: %s", result.Status)
	}
}

func (c *httpImageSearchClient) Available() bool {
	return c.baseURL != ""
}

func (c *httpImageSearchClient) responseError(res *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	var e embeddingErrorResponse
	if jsonutil.Unmarshal(body, &e) == nil && e.Message != "" {
		return fmt.Errorf("embedding server returned %d: %s", res.StatusCode, e.Message)
	}
	return fmt.Errorf("embedding server returned %d: %s", res.StatusCode, strings.TrimSpace(string(body)))
}

func parseRetryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 5 * time.Second
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds < 0 {
			return 5 * time.Second
		}
		return time.Duration(seconds) * time.Second
	}
	if t, err := http.ParseTime(value); err == nil {
		return max(time.Until(t), 0)
	}
	return 5 * time.Second
}

// nullImageSearchClient 画像検索無効時のnull実装
type nullImageSearchClient struct{}

func (c *nullImageSearchClient) EmbedText(context.Context, string) ([]float64, error) {
	return nil, ErrImageSearchUnavailable
}

func (c *nullImageSearchClient) SubmitImageJob(context.Context, string, string, io.Reader, string) (uuid.UUID, error) {
	return uuid.Nil, ErrImageSearchUnavailable
}

func (c *nullImageSearchClient) GetJob(context.Context, uuid.UUID) (ImageJobStatus, []float64, error) {
	return "", nil, ErrImageSearchUnavailable
}

func (c *nullImageSearchClient) Available() bool {
	return false
}
