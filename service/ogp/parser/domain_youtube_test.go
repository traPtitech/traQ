package ogpparser

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type youtubeTransport func(*http.Request) (*http.Response, error)

func (f youtubeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestExtractYouTubeVideoID(t *testing.T) {
	const id = "abc_DEF-123"

	for _, prefix := range []string{
		"youtube.com/watch?v=",
		"WWW.YOUTUBE.COM/watch?v=",
		"m.youtube.com/watch?v=",
		"music.youtube.com/watch?v=",
		"youtu.be/",
		"youtube.com/shorts/",
		"www.youtube.com/shorts/",
		"m.youtube.com/shorts/",
		"youtube.com/live/",
		"www.youtube.com/live/",
		"m.youtube.com/live/",
		"youtube.com/embed/",
		"www.youtube.com/embed/",
		"youtube-nocookie.com/embed/",
		"www.youtube-nocookie.com/embed/",
	} {
		suffix := "?si=x"
		if strings.Contains(prefix, "?") {
			suffix = "&t=10"
		}

		u, err := url.Parse("https://" + prefix + id + suffix)
		require.NoError(t, err)

		require.Equal(t, id, extractYouTubeVideoID(u), prefix)
	}

	for _, s := range []string{
		"https://youtu.be/" + id + "/",
		"https://youtu.be:443/" + id,
		"http://youtube.com:80/watch?v=" + id,
		"https://youtube.com/shorts/" + id + "/",
		"https://youtube.com/watch/?v=" + id,
	} {
		u, err := url.Parse(s)
		require.NoError(t, err)

		require.Equal(t, id, extractYouTubeVideoID(u), s)
	}

	for _, s := range []string{
		"https://youtube.com:8443/watch?v=" + id,
		"https://youtube.com:80/watch?v=" + id,
		"http://youtu.be:443/" + id,
		"https://youtube-nocookie.com/other/" + id,
		"https://youtube.com.evil.org/watch?v=" + id,
		"https://youtube.com@evil.org/watch?v=" + id,
		"https://youtu.be/" + id + "/x",
		"https://youtu.be/abc_DEF-12",
		"https://youtu.be/abc_DEF-1234",
		"https://youtu.be/abc.DEF-123",
		"https://youtube.com/watch",
		"https://youtube.com/channel/" + id,
		"https://youtube.com/playlist?list=" + id,
		"https://youtube.com/results?v=" + id,
		"https://youtube-nocookie.com/watch?v=" + id,
		"https://music.youtube.com/live/" + id,
	} {
		u, err := url.Parse(s)
		require.NoError(t, err)

		require.Empty(t, extractYouTubeVideoID(u), s)
	}
}

func youtubeResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header: http.Header{
			"Content-Type": {"text/html"},
		},
		Body: io.NopCloser(strings.NewReader(body)),
	}
}

func TestYouTubeMetadata(t *testing.T) {
	u, err := url.Parse("https://youtu.be/abc_DEF-123?t=10")
	require.NoError(t, err)

	newParser := func(t *testing.T, body string) *Parser {
		p := NewParser(Config{YouTubeAPIKey: "test-key"}, nil)
		p.client = &http.Client{
			Transport: youtubeTransport(func(r *http.Request) (*http.Response, error) {
				require.Equal(t, http.MethodGet, r.Method)
				require.Equal(t, "https://youtube.googleapis.com/youtube/v3/videos?id=abc_DEF-123&part=snippet%2Cstatus", r.URL.String())
				require.Equal(t, "test-key", r.Header.Get("X-Goog-Api-Key"))
				require.Equal(t, userAgent, r.UserAgent())

				return youtubeResponse(http.StatusOK, body), nil
			}),
		}
		return p
	}

	t.Run("embeddable video", func(t *testing.T) {
		const body = `{
		  "items": [
		    {
		      "snippet": {
		        "title": "動画",
		        "description": "desc",
		        "thumbnails": {
		          "maxres": {
		            "url": "best",
		            "width": 1280,
		            "height": 720
		          },
		          "high": {
		            "url": "other"
		          }
		        }
		      },
		      "status": {
		        "embeddable": true
		      }
		    }
		  ]
		}`

		og, meta, err := newParser(t, body).ParseMetaForURL(u)
		require.NoError(t, err)

		require.Equal(t, "YouTube", og.SiteName)

		got := MergeDefaultPageMetaAndOpenGraph(og, meta)
		require.Equal(t, "video.other", got.Type)
		require.Equal(t, u.String(), got.URL)
		require.Equal(t, "動画", got.Title)
		require.Equal(t, "desc", got.Description)
		require.Len(t, got.Images, 1)
		require.Equal(t, "best", got.Images[0].URL)
		require.Len(t, got.Videos, 1)
		require.Equal(t, "text/html", og.Videos[0].Type)

		html, defaults, err := parseBody(strings.NewReader(`
			<meta property="og:video:url" content="https://www.youtube.com/embed/abc_DEF-123">
			<meta property="og:video:secure_url" content="https://www.youtube.com/embed/abc_DEF-123">
			<meta property="og:video:type" content="text/html">
			<meta property="og:video:width" content="1280">
			<meta property="og:video:height" content="720">`), "text/html")
		require.NoError(t, err)

		require.Len(t, html.Videos, 1)

		// go-opengraph は og:video:type を Tags に格納するため補う。
		html.Videos[0].Type = "text/html"
		require.Equal(t, MergeDefaultPageMetaAndOpenGraph(html, defaults).Videos, got.Videos)
	})

	t.Run("embedding disabled", func(t *testing.T) {
		const body = `{
		  "items": [
		    {
		      "snippet": {
		        "title": "test",
		        "thumbnails": {
		          "high": {
		            "url": "high",
		            "width": 480,
		            "height": 360
		          },
		          "default": {
		            "url": "low"
		          }
		        }
		      },
		      "status": {
		        "embeddable": false
		      }
		    }
		  ]
		}`

		og, meta, err := newParser(t, body).ParseMetaForURL(u)
		require.NoError(t, err)

		require.Equal(t, "high", og.Images[0].URL)
		require.Equal(t, uint64(480), og.Images[0].Width)
		require.Empty(t, MergeDefaultPageMetaAndOpenGraph(og, meta).Videos)
	})

	t.Run("missing thumbnail", func(t *testing.T) {
		const body = `{
		  "items": [
		    {
		      "snippet": {
		        "title": "test"
		      },
		      "status": {
		        "embeddable": true
		      }
		    }
		  ]
		}`

		og, _, err := newParser(t, body).ParseMetaForURL(u)
		require.NoError(t, err)

		require.Empty(t, og.Images)
		require.Equal(t, uint64(1280), og.Videos[0].Width)
		require.Equal(t, uint64(720), og.Videos[0].Height)
	})
}

func TestTruncateYouTubeDescription(t *testing.T) {
	description := strings.Repeat("動画", 250)
	require.Equal(t, description, truncateYouTubeDescription(description))

	got := truncateYouTubeDescription(description + "の説明")
	require.True(t, utf8.ValidString(got))
	require.Equal(t, description+"...", got)
}

func TestYouTubeFallback(t *testing.T) {
	const videoURL = "https://youtube.com/watch?v=abc_DEF-123"

	tests := []struct {
		rawURL      string
		disabled    bool
		name        string
		code        int
		unavailable bool
		body        string
	}{
		{
			name:     "disabled",
			disabled: true,
		},
		{
			name:   "channel",
			rawURL: "https://www.youtube.com/channel/abc_DEF-123",
		},
		{
			name:   "explicit port",
			rawURL: "https://youtube.com:8443/watch?v=abc_DEF-123",
		},
		{
			name: "timeout",
			code: -1,
			body: "",
		},
		{
			name: "redirect",
			code: 302,
			body: "",
		},
		{
			name: "quota",
			code: 403,
			body: "",
		},
		{
			name: "rate",
			code: 429,
			body: "",
		},
		{
			name: "server",
			code: 500,
			body: "",
		},
		{
			name: "decode",
			code: 200,
			body: "{",
		},
		{
			name:        "empty",
			unavailable: true,
			code:        200,
			body:        `{"items":[]}`,
		},
		{
			name:        "private",
			unavailable: true,
			code:        http.StatusOK,
			body: `{
			  "items": [
			    {
			      "snippet": {
			        "title": "private"
			      },
			      "status": {
			        "privacyStatus": "private"
			      }
			    }
			  ]
			}`,
		},
		{
			name:        "deleted",
			unavailable: true,
			code:        http.StatusOK,
			body: `{
			  "items": [
			    {
			      "snippet": {
			        "title": "deleted"
			      },
			      "status": {
			        "uploadStatus": "deleted"
			      }
			    }
			  ]
			}`,
		},
		{
			name: "oversize",
			code: 200,
			body: strings.Repeat(" ", maxBodySize) + `{"items":[{"snippet":{"title":"oversize"}}]}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rawURL := tc.rawURL
			if rawURL == "" {
				rawURL = videoURL
			}
			u, err := url.Parse(rawURL)
			require.NoError(t, err)

			key := "test-key"
			if tc.disabled {
				key = ""
			}

			calls := 0
			core, logs := observer.New(zap.WarnLevel)
			p := NewParser(Config{YouTubeAPIKey: key}, zap.New(core))
			p.client = &http.Client{
				Transport: youtubeTransport(func(r *http.Request) (*http.Response, error) {
					calls++

					if r.URL.String() == u.String() {
						require.Empty(t, r.Header.Get("X-Goog-Api-Key"))
						return youtubeResponse(200, `<meta property="og:title" content="HTML">`), nil
					}

					require.Equal(t, "youtube.googleapis.com", r.URL.Host)
					require.NotEmpty(t, key)
					if tc.code < 0 {
						return nil, context.DeadlineExceeded
					}

					resp := youtubeResponse(tc.code, tc.body)
					resp.Header.Set("Location", "https://evil.example/")
					return resp, nil
				}),
			}

			og, _, err := p.ParseMetaForURL(u)
			require.NoError(t, err)

			require.Equal(t, "HTML", og.Title)
			require.Nil(t, p.client.CheckRedirect)
			if tc.code == 0 {
				require.Equal(t, 1, calls)
				require.Zero(t, logs.Len())
				return
			}

			require.Equal(t, 2, calls)
			if tc.unavailable {
				require.Zero(t, logs.Len())
				return
			}

			require.Equal(t, 1, logs.Len())
			entry := logs.All()[0]
			require.Equal(t, zap.WarnLevel, entry.Level)
			require.NotContains(t, entry.Message, key)
			fields := entry.ContextMap()
			require.NotContains(t, fmt.Sprint(fields), key)
			require.Equal(t, "abc_DEF-123", fields["videoID"])
			require.NotEmpty(t, fields["error"])
			if tc.code > 0 {
				require.EqualValues(t, tc.code, fields["status"])
			}
		})
	}
}
