package ogpparser

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/dyatlov/go-opengraph/opengraph"
)

// X(Twitter)のOGPを取得するのにuserAgentの中にbotという文字列が入っている必要がある
// Spotifyの新しいOGPを取得するのにuserAgentの中にcurl-botという文字列が入っている必要がある
const userAgent = "traq-ogp-fetcher-curl-bot; contact: github.com/traPtitech/traQ"

func FetchSpecialDomainInfo(u *url.URL, youtubeAPIKey string, client http.Client) (og *opengraph.OpenGraph, meta *DefaultPageMeta, isSpecialDomain bool, err error) {
	switch strings.ToLower(u.Hostname()) {
	case "vrchat.com":
		og, meta, err = FetchVRChatInfo(u)
		return og, meta, true, err
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com",
		"youtu.be", "youtube-nocookie.com", "www.youtube-nocookie.com":
		og, meta, err = FetchYouTubeInfo(client, u, youtubeAPIKey)
		return og, meta, true, err
	}

	return nil, nil, false, nil
}
