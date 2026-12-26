package ogpparser

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/dyatlov/go-opengraph/opengraph"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/traPtitech/traQ/utils/jsonutil"
)

var errTwitterPostNotFound = errors.New("post not found on X")

var twitterStatusPath = regexp.MustCompile("(?i)^/([a-z0-9_]{1,15}|i/web)/status(?:es)?/([0-9]+)(?:/|$)")

func isTwitterHost(host string) bool {
	switch host {
	case "x.com", "www.x.com", "mobile.x.com", "m.x.com",
		"twitter.com", "www.twitter.com", "mobile.twitter.com", "m.twitter.com":
		return true
	default:
		return false
	}
}

func (p *Parser) fetchTwitterMeta(u *url.URL) (*opengraph.OpenGraph, *DefaultPageMeta, error) {
	og, meta, err := p.fetchHTML(u)
	if err == nil && hasPreviewContent(og) {
		return og, meta, nil
	}

	statusURL := twitterStatusURL(u)
	if statusURL == "" {
		return og, meta, err
	}

	embed, embedErr := p.fetchTwitterOEmbed(statusURL)
	if embedErr == nil {
		if meta == nil {
			meta = &DefaultPageMeta{}
		}

		meta.URL = statusURL
		if embed.Title == "" {
			embed.Title = meta.Title
		}

		return embed, meta, nil
	}

	// 存在しない投稿でも HTML は 200 を返すことがある
	if embedErr == errTwitterPostNotFound {
		return nil, nil, ErrClient
	}

	if err == nil {
		meta.RetrySoon = true
		return og, meta, nil
	}

	if err == ErrServer || embedErr == ErrServer {
		return nil, nil, ErrServer
	}

	if err == ErrClient && embedErr == ErrClient {
		return nil, nil, ErrClient
	}

	return nil, nil, ErrTemporary
}

func hasPreviewContent(og *opengraph.OpenGraph) bool {
	return og.Title != "" || og.Description != "" || len(og.Images) > 0 || len(og.Videos) > 0
}

func twitterStatusURL(u *url.URL) string {
	if (u.Scheme != "https" || (u.Port() != "" && u.Port() != "443")) &&
		(u.Scheme != "http" || (u.Port() != "" && u.Port() != "80")) {
		return ""
	}

	match := twitterStatusPath.FindStringSubmatch(u.EscapedPath())
	if match == nil {
		return ""
	}

	user := match[1]
	if strings.EqualFold(user, "i/web") {
		user = "i"
	}

	return "https://x.com/" + user + "/status/" + match[2]
}

func (p *Parser) fetchTwitterOEmbed(statusURL string) (*opengraph.OpenGraph, error) {
	query := url.Values{
		"url":         {statusURL},
		"omit_script": {"true"},
		"hide_thread": {"true"},
	}

	resp, err := p.client.Get("https://publish.x.com/oembed?" + query.Encode())
	if err != nil {
		return nil, ErrNetwork
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, errTwitterPostNotFound
	}

	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return nil, ErrServer
	}

	if resp.StatusCode != http.StatusOK {
		return nil, ErrClient
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodySize+1))
	if err != nil {
		return nil, ErrNetwork
	}

	var data struct {
		AuthorName string `json:"author_name"`
		HTML       string `json:"html"`
	}

	if len(body) > maxBodySize || jsonutil.Unmarshal(body, &data) != nil {
		return nil, ErrParse
	}

	text := twitterPostText(data.HTML)
	if text == "" && data.AuthorName == "" {
		return nil, ErrParse
	}

	og := &opengraph.OpenGraph{
		Type:        "article",
		Title:       data.AuthorName,
		SiteName:    "X",
		Description: text,
		URL:         statusURL,
	}

	return og, nil
}

func twitterPostText(embed string) string {
	z := html.NewTokenizer(strings.NewReader(embed))
	var text strings.Builder
	inParagraph := false

	for {
		switch z.Next() {
		case html.ErrorToken:
			return strings.TrimSpace(text.String())
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			switch atom.Lookup(name) {
			case atom.P:
				inParagraph = true
			case atom.Br:
				if inParagraph {
					text.WriteByte('\n')
				}
			}
		case html.TextToken:
			if inParagraph {
				text.Write(z.Text())
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			if atom.Lookup(name) == atom.P {
				return strings.TrimSpace(text.String())
			}
		}
	}
}
