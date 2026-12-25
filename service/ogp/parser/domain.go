package ogpparser

import (
	"net/url"
	"strings"

	"github.com/dyatlov/go-opengraph/opengraph"
)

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

func (p *Parser) FetchSpecialDomainInfo(u *url.URL) (og *opengraph.OpenGraph, meta *DefaultPageMeta, handled bool, err error) {
	host, ok := canonicalHost(u)
	if !ok {
		return nil, nil, false, nil
	}

	switch {
	case host == "vrchat.com":
		if og, meta, err = p.FetchVRChatInfo(u); err == nil {
			return og, meta, true, nil
		}

		return nil, nil, false, nil
	case isYouTubeHost(host):
		if og, meta, err = p.FetchYouTubeInfo(u); err == nil {
			return og, meta, true, nil
		}

		return nil, nil, false, nil
	case isTwitterHost(host):
		// X(Twitter)のHTMLはSPAの空シェルを200で返すため、失敗時もHTMLフォールバックさせない
		og, meta, err = p.FetchTwitterInfo(u)
		return og, meta, true, err
	}

	return nil, nil, false, nil
}

func truncateRunes(s string, maxRunes int) string {
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i] + "..."
		}

		count++
	}

	return s
}
