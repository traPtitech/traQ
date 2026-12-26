package ogpparser

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/dyatlov/go-opengraph/opengraph"
	"github.com/dyatlov/go-opengraph/opengraph/types/image"

	"github.com/traPtitech/traQ/utils/jsonutil"
)

const (
	vrChatAPIBasePath = "https://vrchat.com/api/1"
	vrChatAPIKey      = "JlE5Jldo5Jibnk5O5hTx6XVqsJu4WJ26"
)

type VRChatAPIWorldResponse struct {
	Name              string `json:"name"`
	Description       string `json:"description"`
	ImageURL          string `json:"imageUrl"`
	ThumbnailImageURL string `json:"thumbnailImageUrl"`
}

func (p *Parser) fetchVRChatMeta(u *url.URL) (*opengraph.OpenGraph, *DefaultPageMeta, error) {
	parts := strings.Split(u.Path, "/")
	if len(parts) < 4 || parts[1] != "home" || parts[2] != "world" || !strings.HasPrefix(parts[3], "wrld_") {
		return p.fetchHTML(u)
	}

	info, err := p.fetchVRChatWorldInfo(parts[3])
	if err != nil {
		return p.fetchHTML(u)
	}

	og := &opengraph.OpenGraph{
		Title:       fmt.Sprintf("%s - VRChat", info.Name),
		Description: info.Description,
		URL:         u.String(),
		Images:      []*image.Image{{URL: info.ThumbnailImageURL}},
	}

	return og, &DefaultPageMeta{}, nil
}

func (p *Parser) fetchVRChatWorldInfo(worldID string) (*VRChatAPIWorldResponse, error) {
	requestURL := fmt.Sprintf("%s/worlds/%s?apiKey=%s", vrChatAPIBasePath, worldID, vrChatAPIKey)
	req, err := http.NewRequest("GET", requestURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, ErrNetwork
	}

	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return nil, ErrServer
	} else if resp.StatusCode >= 400 {
		return nil, ErrClient
	}

	var data VRChatAPIWorldResponse
	if err = jsonutil.Decode(resp.Body, &data); err != nil {
		return nil, err
	}
	return &data, nil
}
