package ogpparser

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/dyatlov/go-opengraph/opengraph"
	"github.com/dyatlov/go-opengraph/opengraph/types/image"
	"go.uber.org/zap"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/traPtitech/traQ/utils/jsonutil"
)

const (
	twitterOEmbedEndpoint      = "https://publish.x.com/oembed"
	maxTwitterDescriptionRunes = 500
)

var (
	twitterStatusIDPattern   = regexp.MustCompile("^[0-9]+$")
	twitterScreenNamePattern = regexp.MustCompile("^[A-Za-z0-9_]{1,15}$")

	twitterReservedPaths = map[string]struct{}{
		"about":         {},
		"account":       {},
		"bookmarks":     {},
		"communities":   {},
		"compose":       {},
		"explore":       {},
		"hashtag":       {},
		"home":          {},
		"i":             {},
		"intent":        {},
		"jobs":          {},
		"lists":         {},
		"login":         {},
		"logout":        {},
		"messages":      {},
		"notifications": {},
		"premium":       {},
		"privacy":       {},
		"search":        {},
		"settings":      {},
		"share":         {},
		"signup":        {},
		"tos":           {},
	}
)

type twitterURLKind int

const (
	twitterURLKindUnknown twitterURLKind = iota
	twitterURLKindStatus
	twitterURLKindUser
)

type twitterTarget struct {
	kind          twitterURLKind
	screenName    string
	statusID      string
	normalizedURL string
}

type fxTwitterStatusResponse struct {
	Code    int              `json:"code"`
	Message string           `json:"message"`
	Status  *fxTwitterStatus `json:"status"`
}

type fxTwitterUserResponse struct {
	Code    int            `json:"code"`
	Message string         `json:"message"`
	User    *fxTwitterUser `json:"user"`
}

type fxTwitterStatus struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	URL     string `json:"url"`
	Text    string `json:"text"`
	RawText struct {
		Facets []struct {
			Type     string `json:"type"`
			Original string `json:"original"`
		} `json:"facets"`
	} `json:"raw_text"`
	Author fxTwitterUser    `json:"author"`
	Media  *fxTwitterMedia  `json:"media"`
	Quote  *fxTwitterStatus `json:"quote"`
}

type fxTwitterUser struct {
	ScreenName  string `json:"screen_name"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Description string `json:"description"`
	AvatarURL   string `json:"avatar_url"`
}

type fxTwitterMedia struct {
	All []struct {
		Type         string `json:"type"`
		URL          string `json:"url"`
		ThumbnailURL string `json:"thumbnail_url"`
		Width        uint64 `json:"width"`
		Height       uint64 `json:"height"`
	} `json:"all"`
}

type twitterOEmbedResponse struct {
	URL        string `json:"url"`
	AuthorName string `json:"author_name"`
	AuthorURL  string `json:"author_url"`
	HTML       string `json:"html"`
}

func isTwitterHost(host string) bool {
	switch host {
	case "twitter.com", "www.twitter.com", "mobile.twitter.com", "m.twitter.com",
		"x.com", "www.x.com", "mobile.x.com", "m.x.com":
		return true
	}

	return false
}

func parseTwitterURL(u *url.URL) twitterTarget {
	host, ok := canonicalHost(u)
	if !ok || !isTwitterHost(host) {
		return twitterTarget{}
	}

	trimmedPath := strings.Trim(u.Path, "/")
	if trimmedPath == "" {
		return twitterTarget{}
	}

	segments := strings.Split(trimmedPath, "/")

	// /i/web/status/<id>
	if len(segments) >= 4 && strings.EqualFold(segments[0], "i") &&
		strings.EqualFold(segments[1], "web") &&
		isStatusSegment(segments[2]) &&
		twitterStatusIDPattern.MatchString(segments[3]) {
		id := segments[3]
		return twitterTarget{
			kind:          twitterURLKindStatus,
			statusID:      id,
			normalizedURL: "https://x.com/i/status/" + id,
		}
	}

	// /<user>/status/<id> または /i/status/<id>（末尾に /photo/1 等が付く場合も許容）
	if len(segments) >= 3 && isStatusSegment(segments[1]) && twitterStatusIDPattern.MatchString(segments[2]) {
		if twitterScreenNamePattern.MatchString(segments[0]) {
			return twitterTarget{
				kind:          twitterURLKindStatus,
				statusID:      segments[2],
				normalizedURL: fmt.Sprintf("https://x.com/%s/status/%s", segments[0], segments[2]),
			}
		}
	}

	// /<screenName>
	if len(segments) == 1 && twitterScreenNamePattern.MatchString(segments[0]) {
		if _, reserved := twitterReservedPaths[strings.ToLower(segments[0])]; !reserved {
			return twitterTarget{
				kind:          twitterURLKindUser,
				screenName:    segments[0],
				normalizedURL: "https://x.com/" + segments[0],
			}
		}
	}

	return twitterTarget{}
}

func isStatusSegment(s string) bool {
	return strings.EqualFold(s, "status") || strings.EqualFold(s, "statuses")
}

// FetchTwitterInfo X(Twitter)のOGPを取得する。
// FxTwitter互換APIのベースURLが設定されていればそちらを優先し、未設定・失敗時はステータスURLのみ公式oEmbedへフォールバックする。
func (p *Parser) FetchTwitterInfo(u *url.URL) (*opengraph.OpenGraph, *DefaultPageMeta, error) {
	target := parseTwitterURL(u)
	switch target.kind {
	case twitterURLKindStatus:
		if p.fxTwitterBaseURL != "" {
			og, status, err := p.fetchFxTwitterStatus(target)
			if err == nil {
				return og, &DefaultPageMeta{}, nil
			}

			if status != http.StatusNotFound {
				fields := []zap.Field{zap.String("statusID", target.statusID), zap.Error(err)}
				if status != 0 {
					fields = append(fields, zap.Int("status", status))
				}

				p.logger.Warn("FxTwitter API request failed, falling back to oEmbed", fields...)
			}
		}

		og, err := p.fetchTwitterOEmbed(target)
		if err != nil {
			return nil, nil, err
		}

		return og, &DefaultPageMeta{}, nil

	case twitterURLKindUser:
		if p.fxTwitterBaseURL == "" {
			return nil, nil, ErrClient
		}

		og, status, err := p.fetchFxTwitterUser(target)
		if err != nil {
			if status != http.StatusNotFound {
				fields := []zap.Field{zap.String("screenName", target.screenName), zap.Error(err)}
				if status != 0 {
					fields = append(fields, zap.Int("status", status))
				}

				p.logger.Warn("FxTwitter API user request failed", fields...)
			}

			return nil, nil, err
		}

		return og, &DefaultPageMeta{}, nil

	default:
		return nil, nil, ErrClient
	}
}

func (p *Parser) fetchFxTwitterStatus(target twitterTarget) (*opengraph.OpenGraph, int, error) {
	endpoint := fmt.Sprintf("%s/2/status/%s", p.fxTwitterBaseURL, target.statusID)
	body, status, err := p.fetchJSON(endpoint)
	if err != nil {
		return nil, status, err
	}

	var data fxTwitterStatusResponse
	if jsonutil.Unmarshal(body, &data) != nil {
		return nil, status, ErrParse
	}

	if data.Status == nil || data.Status.Type == "tombstone" {
		return nil, status, ErrClient
	}

	if data.Status.Type != "status" || data.Status.ID != target.statusID {
		return nil, status, ErrParse
	}

	og, err := buildFxTwitterStatusOGP(data.Status, target)
	if err != nil {
		return nil, status, err
	}

	return og, status, nil
}

func (p *Parser) fetchFxTwitterUser(target twitterTarget) (*opengraph.OpenGraph, int, error) {
	endpoint := fmt.Sprintf("%s/2/profile/%s", p.fxTwitterBaseURL, target.screenName)
	body, status, err := p.fetchJSON(endpoint)
	if err != nil {
		return nil, status, err
	}

	var data fxTwitterUserResponse
	if jsonutil.Unmarshal(body, &data) != nil {
		return nil, status, ErrParse
	}

	if data.User == nil {
		return nil, status, ErrClient
	}

	u := data.User
	if !strings.EqualFold(u.ScreenName, target.screenName) {
		return nil, status, ErrParse
	}

	description := strings.TrimSpace(u.Description)
	if u.Name == "" && description == "" && u.AvatarURL == "" {
		return nil, status, ErrParse
	}

	og := &opengraph.OpenGraph{
		Type:        "profile",
		Title:       formatTwitterTitle(u.Name, u.ScreenName),
		Description: truncateRunes(description, maxTwitterDescriptionRunes),
		URL:         "https://x.com/" + u.ScreenName,
		SiteName:    "X",
	}

	if u.AvatarURL != "" {
		og.Images = []*image.Image{{URL: u.AvatarURL}}
	}

	return og, status, nil
}

func (p *Parser) fetchTwitterOEmbed(target twitterTarget) (*opengraph.OpenGraph, error) {
	reqURL, err := url.Parse(twitterOEmbedEndpoint)
	if err != nil {
		return nil, ErrNetwork
	}

	reqURL.RawQuery = url.Values{
		"url":         {target.normalizedURL},
		"omit_script": {"true"},
	}.Encode()

	body, _, err := p.fetchJSON(reqURL.String())
	if err != nil {
		return nil, err
	}

	var data twitterOEmbedResponse
	if jsonutil.Unmarshal(body, &data) != nil {
		return nil, ErrParse
	}

	pageURL := target.normalizedURL
	if data.URL != "" {
		normalized, ok := validateTwitterStatusURL(data.URL, target.statusID)
		if !ok {
			return nil, ErrParse
		}

		pageURL = normalized
	}

	text := extractOEmbedText(data.HTML)
	if data.AuthorName == "" && data.AuthorURL == "" && text == "" {
		return nil, ErrParse
	}

	screenName := extractScreenNameFromURL(data.AuthorURL)

	return &opengraph.OpenGraph{
		Type:        "article",
		Title:       formatTwitterTitle(data.AuthorName, screenName),
		Description: truncateRunes(text, maxTwitterDescriptionRunes),
		URL:         pageURL,
		SiteName:    "X",
	}, nil
}

func (p *Parser) fetchJSON(endpoint string) ([]byte, int, error) {
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, ErrNetwork
	}

	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, 0, ErrNetwork
	}

	defer resp.Body.Close()

	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return nil, resp.StatusCode, ErrServer
	}

	if resp.StatusCode >= 400 {
		return nil, resp.StatusCode, ErrClient
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, resp.StatusCode, ErrClient
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodySize+1))
	if err != nil {
		return nil, resp.StatusCode, ErrNetwork
	}

	if len(body) > maxBodySize {
		return nil, resp.StatusCode, ErrParse
	}

	return body, resp.StatusCode, nil
}

func buildFxTwitterStatusOGP(status *fxTwitterStatus, target twitterTarget) (*opengraph.OpenGraph, error) {
	pageURL := target.normalizedURL
	if status.URL != "" {
		normalized, ok := validateTwitterStatusURL(status.URL, target.statusID)
		if !ok {
			return nil, ErrParse
		}

		pageURL = normalized
	}

	description := cleanFxTwitterText(status)
	if status.Quote != nil && status.Quote.Type != "tombstone" {
		quoteText := cleanFxTwitterText(status.Quote)
		if quoteText != "" {
			quoteHeader := formatQuoteHeader(status.Quote.Author.ScreenName)
			if description != "" {
				description += "\n\n" + quoteHeader + quoteText
			} else {
				description = quoteHeader + quoteText
			}
		}
	}

	images := extractFxTwitterMediaImages(status.Media)
	if len(images) == 0 && status.Quote != nil && status.Quote.Type != "tombstone" {
		images = extractFxTwitterMediaImages(status.Quote.Media)
	}

	hasAuthor := status.Author.Name != "" || status.Author.ScreenName != ""
	if !hasAuthor && description == "" && len(images) == 0 {
		return nil, ErrParse
	}

	if len(images) == 0 && status.Author.AvatarURL != "" {
		images = []*image.Image{{URL: status.Author.AvatarURL}}
	}

	return &opengraph.OpenGraph{
		Type:        "article",
		Title:       formatTwitterTitle(status.Author.Name, status.Author.ScreenName),
		Description: truncateRunes(description, maxTwitterDescriptionRunes),
		URL:         pageURL,
		SiteName:    "X",
		Images:      images,
	}, nil
}

func extractFxTwitterMediaImages(media *fxTwitterMedia) []*image.Image {
	if media == nil {
		return nil
	}

	var images []*image.Image

	for _, item := range media.All {
		var imgURL string
		switch item.Type {
		case "photo":
			imgURL = item.URL
		case "video":
			imgURL = item.ThumbnailURL
		case "gif":
			imgURL = item.ThumbnailURL
			if imgURL == "" {
				imgURL = item.URL
			}
		}

		if imgURL == "" {
			continue
		}

		images = append(images, &image.Image{
			URL:    imgURL,
			Width:  item.Width,
			Height: item.Height,
		})
	}

	return images
}

func cleanFxTwitterText(status *fxTwitterStatus) string {
	text := status.Text

	for _, facet := range status.RawText.Facets {
		if facet.Type == "media" && facet.Original != "" {
			text = strings.ReplaceAll(text, facet.Original, "")
		}
	}

	return strings.TrimSpace(text)
}

func validateTwitterStatusURL(rawURL, expectedStatusID string) (string, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}

	parsed := parseTwitterURL(u)
	if parsed.kind != twitterURLKindStatus || parsed.statusID != expectedStatusID {
		return "", false
	}

	return parsed.normalizedURL, true
}

func formatTwitterTitle(name, screenName string) string {
	switch {
	case name != "" && screenName != "":
		return fmt.Sprintf("%s (@%s) on X", name, screenName)
	case name != "":
		return fmt.Sprintf("%s on X", name)
	case screenName != "":
		return fmt.Sprintf("@%s on X", screenName)
	default:
		return "X"
	}
}

func formatQuoteHeader(screenName string) string {
	if screenName == "" {
		return "QT: "
	}

	return fmt.Sprintf("QT @%s: ", screenName)
}

func extractScreenNameFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}

	trimmed := strings.Trim(u.Path, "/")
	if trimmed == "" || strings.Contains(trimmed, "/") {
		return ""
	}

	if !twitterScreenNamePattern.MatchString(trimmed) {
		return ""
	}

	return trimmed
}

// extractOEmbedText oEmbedのblockquote内の<p>要素から本文テキストを抽出する。
func extractOEmbedText(rawHTML string) string {
	z := html.NewTokenizer(strings.NewReader(rawHTML))

	var sb strings.Builder
	var anchorBuf strings.Builder
	inParagraph := false
	inAnchor := false

	for {
		switch z.Next() {
		case html.ErrorToken:
			return strings.TrimSpace(sb.String())

		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			switch atom.Lookup(name) {
			case atom.P:
				if sb.Len() > 0 {
					sb.WriteString("\n\n")
				}

				inParagraph = true
			case atom.Br:
				if inParagraph {
					sb.WriteByte('\n')
				}
			case atom.A:
				if inParagraph {
					inAnchor = true
					anchorBuf.Reset()
				}
			}

		case html.EndTagToken:
			name, _ := z.TagName()
			switch atom.Lookup(name) {
			case atom.P:
				inParagraph = false
				inAnchor = false
			case atom.A:
				if inParagraph && inAnchor {
					text := anchorBuf.String()
					if !isTwitterMediaPlaceholder(text) {
						sb.WriteString(text)
					}

					inAnchor = false
				}
			}

		case html.TextToken:
			if !inParagraph {
				continue
			}

			if inAnchor {
				anchorBuf.Write(z.Text())
			} else {
				sb.Write(z.Text())
			}
		}
	}
}

func isTwitterMediaPlaceholder(s string) bool {
	trimmed := strings.TrimSpace(s)
	return strings.HasPrefix(trimmed, "pic.twitter.com/") || strings.HasPrefix(trimmed, "pic.x.com/")
}
