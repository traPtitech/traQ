package ogpparser

import (
	"net/url"
	"strings"

	"github.com/dyatlov/go-opengraph/opengraph"
)

// Spotifyの新しいOGPを取得するのにuserAgentの中にcurl-botという文字列が入っている必要がある
const userAgent = "traq-ogp-fetcher-curl-bot; contact: github.com/traPtitech/traQ"

func normalizeHostname(host string) string {
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

func (p *Parser) fetchMeta(u *url.URL) (*opengraph.OpenGraph, *DefaultPageMeta, error) {
	host := normalizeHostname(u.Host)

	switch {
	case host == "vrchat.com":
		return p.fetchVRChatMeta(u)
	case isYouTubeHost(host):
		return p.fetchYouTubeMeta(u)
	case isTwitterHost(normalizeHostname(u.Hostname())):
		return p.fetchTwitterMeta(u)
	default:
		return p.fetchHTML(u)
	}
}
