package ogpparser

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/dyatlov/go-opengraph/opengraph"
	"github.com/dyatlov/go-opengraph/opengraph/types/image"
	"github.com/dyatlov/go-opengraph/opengraph/types/video"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/utils/jsonutil"
)

const (
	youtubeAPIEndpoint         = "https://youtube.googleapis.com/youtube/v3/videos"
	maxYouTubeDescriptionRunes = 500
)

var youtubeID = regexp.MustCompile("^[A-Za-z0-9_-]{11}$")

type youtubeVideoListResponse struct {
	Items []youtubeVideo `json:"items"`
}

type youtubeVideo struct {
	Snippet struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		Thumbnails  map[string]struct {
			URL    string `json:"url"`
			Width  uint64 `json:"width"`
			Height uint64 `json:"height"`
		} `json:"thumbnails"`
	} `json:"snippet"`
	Status struct {
		Embeddable    bool   `json:"embeddable"`
		PrivacyStatus string `json:"privacyStatus"`
		UploadStatus  string `json:"uploadStatus"`
	} `json:"status"`
}

// FetchYouTubeInfo YouTube Data APIから動画のOGPを取得する。
func (p *Parser) FetchYouTubeInfo(u *url.URL) (*opengraph.OpenGraph, *DefaultPageMeta, error) {
	if p.youtubeAPIKey == "" {
		return nil, nil, ErrDomainRequest
	}

	id := extractYouTubeVideoID(u)
	if id == "" {
		return nil, nil, ErrDomainRequest
	}

	item, status, err := p.fetchYouTubeVideoInfo(id)
	if err != nil {
		if !errors.Is(err, ErrDomainRequest) {
			fields := []zap.Field{zap.String("videoID", id), zap.Error(err)}
			if status != 0 {
				fields = append(fields, zap.Int("status", status))
			}
			p.logger.Warn("YouTube Data API request failed, falling back to HTML", fields...)
		}

		return nil, nil, err
	}

	og := &opengraph.OpenGraph{
		Type:        "video.other",
		Title:       item.Snippet.Title,
		Description: truncateYouTubeDescription(item.Snippet.Description),
		URL:         u.String(),
		SiteName:    "YouTube",
	}

	// 埋め込みプレイヤーにはサムネイルの寸法を使い、不明な場合も画像サイズの再取得を避ける。
	var width, height uint64 = 1280, 720
	for _, size := range []string{"maxres", "standard", "high", "medium", "default"} {
		thumb := item.Snippet.Thumbnails[size]
		if thumb.URL == "" {
			continue
		}

		og.Images = []*image.Image{{
			URL:    thumb.URL,
			Width:  thumb.Width,
			Height: thumb.Height,
		}}
		if thumb.Width > 0 && thumb.Height > 0 {
			width, height = thumb.Width, thumb.Height
		}
		break
	}

	if item.Status.Embeddable {
		embedURL := "https://www.youtube.com/embed/" + id
		og.Videos = []*video.Video{{
			URL:       embedURL,
			SecureURL: embedURL,
			Type:      "text/html",
			Width:     width,
			Height:    height,
		}}
	}

	return og, &DefaultPageMeta{}, nil
}

func truncateYouTubeDescription(description string) string {
	count := 0
	for i := range description {
		if count == maxYouTubeDescriptionRunes {
			return description[:i] + "..."
		}
		count++
	}
	return description
}

func isYouTubeHost(host string) bool {
	switch host {
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com",
		"youtu.be", "youtube-nocookie.com", "www.youtube-nocookie.com":
		return true
	}
	return false
}

// extractYouTubeVideoID YouTubeの動画URLから動画IDを抽出する。対象外または不正なURLの場合は空文字列を返す。
func extractYouTubeVideoID(u *url.URL) string {
	if u.Scheme != "https" && u.Scheme != "http" {
		return ""
	}

	path := strings.TrimSuffix(u.Path, "/")
	host := strings.ToLower(u.Host)
	if !isYouTubeHost(host) {
		return ""
	}

	var id string
	switch host {
	case "youtu.be":
		id = strings.TrimPrefix(path, "/")
	case "youtube-nocookie.com", "www.youtube-nocookie.com":
		if rest, ok := strings.CutPrefix(path, "/embed/"); ok {
			id = rest
		}
	case "music.youtube.com":
		if path == "/watch" {
			id = u.Query().Get("v")
		}
	default:
		if path == "/watch" {
			id = u.Query().Get("v")
		} else if kind, rest, ok := strings.Cut(strings.TrimPrefix(path, "/"), "/"); ok {
			switch kind {
			case "shorts", "live", "embed":
				id = rest
			}
		}
	}

	if !youtubeID.MatchString(id) {
		return ""
	}
	return id
}

func (p *Parser) fetchYouTubeVideoInfo(id string) (*youtubeVideo, int, error) {
	req, err := http.NewRequest(http.MethodGet, youtubeAPIEndpoint, nil)
	if err != nil {
		return nil, 0, ErrNetwork
	}

	req.URL.RawQuery = url.Values{
		"part": {"snippet,status"},
		"id":   {id},
	}.Encode()
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("X-Goog-Api-Key", p.youtubeAPIKey)

	// APIキーを転送しないよう、共有Transportを使いつつこのリクエストだけリダイレクトを禁止する。
	ytClient := *p.client
	ytClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	resp, err := ytClient.Do(req)
	if err != nil {
		return nil, 0, ErrNetwork
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 500 {
		return nil, resp.StatusCode, ErrServer
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, ErrClient
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodySize+1))
	if err != nil {
		return nil, resp.StatusCode, ErrNetwork
	}

	var data youtubeVideoListResponse
	if len(body) > maxBodySize || jsonutil.Unmarshal(body, &data) != nil {
		return nil, resp.StatusCode, ErrParse
	}
	if len(data.Items) == 0 {
		return nil, resp.StatusCode, ErrDomainRequest
	}

	item := data.Items[0]
	if item.Status.PrivacyStatus == "private" || item.Status.UploadStatus == "deleted" || item.Snippet.Title == "" {
		return nil, resp.StatusCode, ErrDomainRequest
	}

	return &item, resp.StatusCode, nil
}
