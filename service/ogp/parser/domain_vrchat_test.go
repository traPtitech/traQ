package ogpparser

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVRChatHTMLFallback(t *testing.T) {
	for _, tc := range []struct {
		name    string
		url     string
		wantAPI bool
	}{
		{"explicit port", "https://vrchat.com:8443/home/world/wrld_test", false},
		{"trailing dot", "https://vrchat.com./home/world/wrld_test", true},
		{"other page", "https://vrchat.com/home", false},
		{"API failure", "https://vrchat.com/home/world/wrld_test", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse(tc.url)
			require.NoError(t, err)

			p := NewParser(Config{}, nil)
			var paths []string

			stubTransport(p, func(r *http.Request) (*http.Response, error) {
				paths = append(paths, r.URL.Path)
				if r.URL.String() == tc.url {
					return testResponse(http.StatusOK, testHTML), nil
				}

				return testResponse(http.StatusServiceUnavailable, ""), nil
			})

			og, _, err := p.ParseMetaForURL(u)
			require.NoError(t, err)
			require.Equal(t, "TITLE", og.Title)

			want := []string{u.Path}
			if tc.wantAPI {
				want = append([]string{"/api/1/worlds/wrld_test"}, want...)
			}

			require.Equal(t, want, paths)
		})
	}
}

func Test_fetchVRChatWorldInfo(t *testing.T) {
	p := NewParser(Config{}, nil)

	tests := []struct {
		name    string
		worldID string
		want    func(t *testing.T, res *VRChatAPIWorldResponse)
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name:    "success",
			worldID: "wrld_aa762efb-17b3-4302-8f41-09c4db2489ed",
			want: func(t *testing.T, res *VRChatAPIWorldResponse) {
				assert.Equal(t, "PROJECT˸ SUMMER FLARE", res.Name)
				// 説明文はワールドの作者によって随時変更されるため、取得できていることのみ確認する
				assert.NotEmpty(t, res.Description)
				assert.True(t, strings.HasPrefix(res.ImageURL, "https://"))
				assert.True(t, strings.HasPrefix(res.ThumbnailImageURL, "https://"))
			},
			wantErr: assert.NoError,
		},
		{
			name:    "not found",
			worldID: "wrld_aa762efb-17b3-4302-8f41-09c4db2489ee",
			want: func(_ *testing.T, _ *VRChatAPIWorldResponse) {
			},
			wantErr: func(t assert.TestingT, err error, i ...interface{}) bool {
				return assert.ErrorIs(t, err, ErrClient, i...)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := p.fetchVRChatWorldInfo(tt.worldID)
			if !tt.wantErr(t, err, fmt.Sprintf("fetchVRChatWorldInfo(%v)", tt.worldID)) {
				return
			}
			tt.want(t, got)
		})
	}
}
