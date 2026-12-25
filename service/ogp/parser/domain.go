package ogpparser

import (
	"net/url"
	"strings"

	"github.com/dyatlov/go-opengraph/opengraph"
)

// X(Twitter)のOGPを取得するのにuserAgentの中にDiscordbot/2.0という文字列が入っている必要がある
// Spotifyの新しいOGPを取得するのにuserAgentの中にcurl-botという文字列が入っている必要がある
const userAgent = "traq-ogp-fetcher-curl-bot; contact: github.com/traPtitech/traQ (like Discordbot/2.0)"

func (p *Parser) FetchSpecialDomainInfo(u *url.URL) (og *opengraph.OpenGraph, meta *DefaultPageMeta, isSpecialDomain bool, err error) {
	host := strings.ToLower(u.Host)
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
