package ogpparser

import (
	"net/url"
	"strings"

	"github.com/dyatlov/go-opengraph/opengraph"
)

// X(Twitter)のOGPを取得するのにuserAgentの中にbotという文字列が入っている必要がある
// Spotifyの新しいOGPを取得するのにuserAgentの中にcurl-botという文字列が入っている必要がある
const userAgent = "traq-ogp-fetcher-curl-bot; contact: github.com/traPtitech/traQ"

// canonicalHost はhttp/https URLのホスト名を小文字で返す。
// スキームのデフォルトポート以外のポート番号が明示されている場合やhttp/https以外はfalseを返す。
func canonicalHost(u *url.URL) (string, bool) {
	port := u.Port()
	switch strings.ToLower(u.Scheme) {
	case "https":
		if port != "" && port != "443" {
			return "", false
		}
	case "http":
		if port != "" && port != "80" {
			return "", false
		}
	default:
		return "", false
	}

	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", false
	}

	return host, true
}

func (p *Parser) FetchSpecialDomainInfo(u *url.URL) (og *opengraph.OpenGraph, meta *DefaultPageMeta, isSpecialDomain bool, err error) {
	host, ok := canonicalHost(u)
	if !ok {
		return nil, nil, false, nil
	}

	switch {
	case host == "vrchat.com":
		og, meta, err = p.FetchVRChatInfo(u)
		return og, meta, true, err
	case isYouTubeHost(host):
		og, meta, err = p.FetchYouTubeInfo(u)
		return og, meta, true, err
	}

	return nil, nil, false, nil
}
