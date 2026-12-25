package ogpparser

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type twitterTransport func(*http.Request) (*http.Response, error)

func (f twitterTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func twitterJSONResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header: http.Header{
			"Content-Type": {"application/json"},
		},
		Body: io.NopCloser(strings.NewReader(body)),
	}
}

func TestParseTwitterURL(t *testing.T) {
	t.Parallel()

	t.Run("status URLs", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			rawURL         string
			wantStatusID   string
			wantNormalized string
		}{
			{
				rawURL:         "https://x.com/jack/status/20",
				wantStatusID:   "20",
				wantNormalized: "https://x.com/jack/status/20",
			},
			{
				rawURL:         "https://x.com:443/jack/status/20",
				wantStatusID:   "20",
				wantNormalized: "https://x.com/jack/status/20",
			},
			{
				rawURL:         "http://twitter.com:80/jack/status/20?s=20&t=abc",
				wantStatusID:   "20",
				wantNormalized: "https://x.com/jack/status/20",
			},
			{
				rawURL:         "https://mobile.twitter.com/BarackObama/statuses/266031293945503744/",
				wantStatusID:   "266031293945503744",
				wantNormalized: "https://x.com/BarackObama/status/266031293945503744",
			},
			{
				rawURL:         "https://x.com/BarackObama/status/266031293945503744/photo/1",
				wantStatusID:   "266031293945503744",
				wantNormalized: "https://x.com/BarackObama/status/266031293945503744",
			},
			{
				rawURL:         "https://www.x.com/i/status/20",
				wantStatusID:   "20",
				wantNormalized: "https://x.com/i/status/20",
			},
			{
				rawURL:         "https://twitter.com/i/web/status/20",
				wantStatusID:   "20",
				wantNormalized: "https://x.com/i/status/20",
			},
		}

		for _, tt := range tests {
			u, err := url.Parse(tt.rawURL)
			require.NoError(t, err)

			got := parseTwitterURL(u)
			assert.Equal(t, twitterURLKindStatus, got.kind, tt.rawURL)
			assert.Empty(t, got.screenName, tt.rawURL)
			assert.Equal(t, tt.wantStatusID, got.statusID, tt.rawURL)
			assert.Equal(t, tt.wantNormalized, got.normalizedURL, tt.rawURL)
		}
	})

	t.Run("user URLs", func(t *testing.T) {
		t.Parallel()

		for _, rawURL := range []string{
			"https://x.com/jack",
			"https://x.com/grok",
			"https://twitter.com:443/jack/",
			"https://m.x.com/traPisct?s=21",
		} {
			u, err := url.Parse(rawURL)
			require.NoError(t, err)

			got := parseTwitterURL(u)
			assert.Equal(t, twitterURLKindUser, got.kind, rawURL)
			assert.NotEmpty(t, got.screenName, rawURL)
		}
	})

	t.Run("unsupported URLs", func(t *testing.T) {
		t.Parallel()

		for _, rawURL := range []string{
			"https://x.com",
			"https://x.com/",
			"https://x.com/home",
			"https://x.com/explore",
			"https://x.com/search?q=traQ",
			"https://x.com/hashtag/golang",
			"https://x.com/jack/likes",
			"https://x.com/jack/status/notanumber",
			"https://x.com:8443/jack/status/20",
			"https://x.com:80/jack/status/20",
			"http://x.com:443/jack/status/20",
			"https://x.com.evil.org/jack/status/20",
			"https://x.com/this_username_is_too_long",
		} {
			u, err := url.Parse(rawURL)
			require.NoError(t, err)

			got := parseTwitterURL(u)
			assert.Equal(t, twitterURLKindUnknown, got.kind, rawURL)
		}
	})
}

func TestExtractOEmbedText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		html string
		want string
	}{
		{
			name: "plain text",
			html: `<blockquote class="twitter-tweet"><p lang="en" dir="ltr">just setting up my twttr</p>&mdash; jack (@jack) <a href="https://x.com/jack/status/20">March 21, 2006</a></blockquote>`,
			want: "just setting up my twttr",
		},
		{
			name: "media placeholder stripped and hashtag kept",
			html: `<blockquote class="twitter-tweet"><p lang="en" dir="ltr">If only Bradley&#39;s arm was longer. Best photo ever. <a href="https://x.com/hashtag/oscars">#oscars</a> <a href="http://t.co/C9U5NOtGap">pic.twitter.com/C9U5NOtGap</a></p>&mdash; The Ellen Show (@TheEllenShow)</blockquote>`,
			want: "If only Bradley's arm was longer. Best photo ever. #oscars",
		},
		{
			name: "line breaks and pic.x.com stripped",
			html: `<blockquote class="twitter-tweet"><p lang="ja" dir="ltr">設営完了しました！<br>西え-33aにてお待ちしています！<br><a href="https://x.com/hashtag/C102">#C102</a> <a href="https://t.co/abc">pic.x.com/abc</a></p></blockquote>`,
			want: "設営完了しました！\n西え-33aにてお待ちしています！\n#C102",
		},
		{
			name: "image only tweet",
			html: `<blockquote class="twitter-tweet"><p lang="zxx" dir="ltr"><a href="https://t.co/abc">pic.twitter.com/abc</a></p></blockquote>`,
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, extractOEmbedText(tt.html))
		})
	}
}

func TestTwitterFxTwitterStatus(t *testing.T) {
	t.Parallel()

	t.Run("photo tweet with media t.co facet", func(t *testing.T) {
		t.Parallel()

		const body = `{
			"code": 200,
			"status": {
				"type": "status",
				"id": "266031293945503744",
				"url": "https://x.com/BarackObama/status/266031293945503744",
				"text": "Four more years. http://t.co/bAJE6Vom",
				"raw_text": {
					"facets": [
						{"type": "media", "original": "http://t.co/bAJE6Vom"}
					]
				},
				"author": {
					"screen_name": "BarackObama",
					"name": "Barack Obama",
					"avatar_url": "https://pbs.twimg.com/profile_images/avatar.jpg"
				},
				"media": {
					"all": [
						{"type": "photo", "url": "https://pbs.twimg.com/media/A7EiDWcCYAAZT1D.jpg?name=orig", "width": 800, "height": 532}
					]
				}
			}
		}`

		p := NewParser(Config{FxTwitterBaseURL: "https://api.fxtwitter.com/"}, nil)
		p.client = &http.Client{
			Transport: twitterTransport(func(r *http.Request) (*http.Response, error) {
				require.Equal(t, "https://api.fxtwitter.com/2/status/266031293945503744", r.URL.String())
				require.Equal(t, userAgent, r.UserAgent())
				return twitterJSONResponse(http.StatusOK, body), nil
			}),
		}

		u, err := url.Parse("https://twitter.com/BarackObama/status/266031293945503744/photo/1")
		require.NoError(t, err)

		og, _, err := p.ParseMetaForURL(u)
		require.NoError(t, err)
		assert.Equal(t, "article", og.Type)
		assert.Equal(t, "Barack Obama (@BarackObama) on X", og.Title)
		assert.Equal(t, "Four more years.", og.Description)
		assert.Equal(t, "https://x.com/BarackObama/status/266031293945503744", og.URL)
		require.Len(t, og.Images, 1)
		assert.Equal(t, "https://pbs.twimg.com/media/A7EiDWcCYAAZT1D.jpg?name=orig", og.Images[0].URL)
		assert.EqualValues(t, 800, og.Images[0].Width)
		assert.EqualValues(t, 532, og.Images[0].Height)
	})

	t.Run("mixed photo and video tweet keeps both thumbnails in order", func(t *testing.T) {
		t.Parallel()

		const body = `{
			"code": 200,
			"status": {
				"type": "status",
				"id": "1845442658397049011",
				"url": "https://x.com/SpaceX/status/1845442658397049011",
				"text": "Mixed media post",
				"author": {
					"screen_name": "SpaceX",
					"name": "SpaceX",
					"avatar_url": "https://pbs.twimg.com/profile_images/spacex.jpg"
				},
				"media": {
					"all": [
						{"type": "video", "url": "https://video.twimg.com/clip.mp4", "thumbnail_url": "https://pbs.twimg.com/amplify_video_thumb/thumb.jpg", "width": 1920, "height": 1080},
						{"type": "photo", "url": "https://pbs.twimg.com/media/photo.jpg", "width": 1200, "height": 900}
					]
				}
			}
		}`

		p := NewParser(Config{FxTwitterBaseURL: "https://api.fxtwitter.com"}, nil)
		p.client = &http.Client{
			Transport: twitterTransport(func(*http.Request) (*http.Response, error) {
				return twitterJSONResponse(http.StatusNonAuthoritativeInfo, body), nil
			}),
		}

		u, err := url.Parse("https://x.com:443/SpaceX/status/1845442658397049011")
		require.NoError(t, err)

		og, _, err := p.ParseMetaForURL(u)
		require.NoError(t, err)
		assert.Equal(t, "article", og.Type)
		assert.Empty(t, og.Videos)
		require.Len(t, og.Images, 2)
		assert.Equal(t, "https://pbs.twimg.com/amplify_video_thumb/thumb.jpg", og.Images[0].URL)
		assert.EqualValues(t, 1920, og.Images[0].Width)
		assert.EqualValues(t, 1080, og.Images[0].Height)
		assert.Equal(t, "https://pbs.twimg.com/media/photo.jpg", og.Images[1].URL)
		assert.EqualValues(t, 1200, og.Images[1].Width)
		assert.EqualValues(t, 900, og.Images[1].Height)
	})

	t.Run("text only tweet falls back to quote text and avatar", func(t *testing.T) {
		t.Parallel()

		const body = `{
			"code": 200,
			"status": {
				"type": "status",
				"id": "100",
				"url": "https://x.com/alice/status/100",
				"text": "nice!",
				"author": {
					"screen_name": "alice",
					"name": "Alice",
					"avatar_url": "https://pbs.twimg.com/profile_images/alice.jpg"
				},
				"quote": {
					"type": "status",
					"text": "hello world",
					"author": {
						"screen_name": "bob",
						"name": "Bob"
					}
				}
			}
		}`

		p := NewParser(Config{FxTwitterBaseURL: "https://api.fxtwitter.com"}, nil)
		p.client = &http.Client{
			Transport: twitterTransport(func(*http.Request) (*http.Response, error) {
				return twitterJSONResponse(http.StatusOK, body), nil
			}),
		}

		u, err := url.Parse("https://x.com/alice/status/100")
		require.NoError(t, err)

		og, _, err := p.ParseMetaForURL(u)
		require.NoError(t, err)
		assert.Equal(t, "Alice (@alice) on X", og.Title)
		assert.Equal(t, "nice!\n\nQT @bob: hello world", og.Description)
		require.Len(t, og.Images, 1)
		assert.Equal(t, "https://pbs.twimg.com/profile_images/alice.jpg", og.Images[0].URL)
	})

	t.Run("ignores tombstone quote", func(t *testing.T) {
		t.Parallel()

		const body = `{
			"code": 200,
			"status": {
				"type": "status",
				"id": "101",
				"url": "https://x.com/alice/status/101",
				"text": "quoting a deleted post",
				"author": {
					"screen_name": "alice",
					"name": "Alice"
				},
				"quote": {
					"type": "tombstone",
					"text": "unavailable"
				}
			}
		}`

		p := NewParser(Config{FxTwitterBaseURL: "https://api.fxtwitter.com"}, nil)
		p.client = &http.Client{
			Transport: twitterTransport(func(*http.Request) (*http.Response, error) {
				return twitterJSONResponse(http.StatusOK, body), nil
			}),
		}

		u, err := url.Parse("https://x.com/alice/status/101")
		require.NoError(t, err)

		og, _, err := p.ParseMetaForURL(u)
		require.NoError(t, err)
		assert.Equal(t, "quoting a deleted post", og.Description)
	})
}

func TestTwitterFxTwitterUser(t *testing.T) {
	t.Parallel()

	t.Run("profile with FxTwitter configured", func(t *testing.T) {
		t.Parallel()

		const body = `{
			"code": 200,
			"message": "OK",
			"user": {
				"screen_name": "jack",
				"name": "jack",
				"url": "https://x.com/jack",
				"description": "no state is the best state",
				"avatar_url": "https://pbs.twimg.com/profile_images/jack.jpg"
			}
		}`

		p := NewParser(Config{FxTwitterBaseURL: "https://api.fxtwitter.com"}, nil)
		p.client = &http.Client{
			Transport: twitterTransport(func(r *http.Request) (*http.Response, error) {
				require.Equal(t, "https://api.fxtwitter.com/2/profile/jack", r.URL.String())
				return twitterJSONResponse(http.StatusOK, body), nil
			}),
		}

		u, err := url.Parse("https://x.com/jack")
		require.NoError(t, err)

		og, _, err := p.ParseMetaForURL(u)
		require.NoError(t, err)
		assert.Equal(t, "profile", og.Type)
		assert.Equal(t, "jack (@jack) on X", og.Title)
		assert.Equal(t, "no state is the best state", og.Description)
		assert.Equal(t, "https://x.com/jack", og.URL)
		require.Len(t, og.Images, 1)
		assert.Equal(t, "https://pbs.twimg.com/profile_images/jack.jpg", og.Images[0].URL)
	})

	t.Run("profile with mismatched screen_name returns ErrParse", func(t *testing.T) {
		t.Parallel()

		const body = `{
			"code": 200,
			"message": "OK",
			"user": {
				"screen_name": "other",
				"name": "Other",
				"url": "https://evil.example/other"
			}
		}`

		p := NewParser(Config{FxTwitterBaseURL: "https://api.fxtwitter.com"}, nil)
		p.client = &http.Client{
			Transport: twitterTransport(func(*http.Request) (*http.Response, error) {
				return twitterJSONResponse(http.StatusNonAuthoritativeInfo, body), nil
			}),
		}

		u, err := url.Parse("https://x.com/jack")
		require.NoError(t, err)

		_, _, err = p.ParseMetaForURL(u)
		assert.ErrorIs(t, err, ErrParse)
	})

	t.Run("profile with empty metadata returns ErrParse", func(t *testing.T) {
		t.Parallel()

		const body = `{
			"code": 200,
			"message": "OK",
			"user": {
				"screen_name": "jack"
			}
		}`

		p := NewParser(Config{FxTwitterBaseURL: "https://api.fxtwitter.com"}, nil)
		p.client = &http.Client{
			Transport: twitterTransport(func(*http.Request) (*http.Response, error) {
				return twitterJSONResponse(http.StatusOK, body), nil
			}),
		}

		u, err := url.Parse("https://x.com/jack")
		require.NoError(t, err)

		_, _, err = p.ParseMetaForURL(u)
		assert.ErrorIs(t, err, ErrParse)
	})

	t.Run("profile without FxTwitter returns ErrClient without HTML fallback", func(t *testing.T) {
		t.Parallel()

		calls := 0
		p := NewParser(Config{}, nil)
		p.client = &http.Client{
			Transport: twitterTransport(func(*http.Request) (*http.Response, error) {
				calls++
				return twitterJSONResponse(http.StatusOK, ""), nil
			}),
		}

		u, err := url.Parse("https://x.com/jack")
		require.NoError(t, err)

		_, _, err = p.ParseMetaForURL(u)
		assert.ErrorIs(t, err, ErrClient)
		assert.Zero(t, calls)
	})
}

func TestTwitterOEmbedFallback(t *testing.T) {
	t.Parallel()

	const oembedBody = `{
		"url": "https://x.com/jack/status/20",
		"author_name": "jack",
		"author_url": "https://x.com/jack",
		"html": "<blockquote class=\"twitter-tweet\"><p lang=\"en\" dir=\"ltr\">just setting up my twttr</p>&mdash; jack (@jack) <a href=\"https://x.com/jack/status/20\">March 21, 2006</a></blockquote>"
	}`

	t.Run("uses oEmbed directly when FxTwitter is unset", func(t *testing.T) {
		t.Parallel()

		calls := 0
		p := NewParser(Config{}, nil)
		p.client = &http.Client{
			Transport: twitterTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				require.Equal(t, "publish.x.com", r.URL.Host)
				require.Equal(t, "https://x.com/jack/status/20", r.URL.Query().Get("url"))
				require.Equal(t, "true", r.URL.Query().Get("omit_script"))
				return twitterJSONResponse(http.StatusOK, oembedBody), nil
			}),
		}

		u, err := url.Parse("https://twitter.com/jack/status/20/photo/1?s=20")
		require.NoError(t, err)

		og, _, err := p.ParseMetaForURL(u)
		require.NoError(t, err)
		assert.Equal(t, 1, calls)
		assert.Equal(t, "article", og.Type)
		assert.Equal(t, "jack (@jack) on X", og.Title)
		assert.Equal(t, "just setting up my twttr", og.Description)
		assert.Equal(t, "https://x.com/jack/status/20", og.URL)
		assert.Empty(t, og.Images)
	})

	t.Run("image only oEmbed tweet succeeds", func(t *testing.T) {
		t.Parallel()

		const imgOnlyBody = `{
			"url": "https://x.com/jack/status/20",
			"author_name": "jack",
			"author_url": "https://x.com/jack",
			"html": "<blockquote class=\"twitter-tweet\"><p lang=\"zxx\" dir=\"ltr\"><a href=\"https://t.co/abc\">pic.twitter.com/abc</a></p></blockquote>"
		}`

		p := NewParser(Config{}, nil)
		p.client = &http.Client{
			Transport: twitterTransport(func(*http.Request) (*http.Response, error) {
				return twitterJSONResponse(http.StatusOK, imgOnlyBody), nil
			}),
		}

		u, err := url.Parse("https://x.com/jack/status/20")
		require.NoError(t, err)

		og, _, err := p.ParseMetaForURL(u)
		require.NoError(t, err)
		assert.Equal(t, "jack (@jack) on X", og.Title)
		assert.Empty(t, og.Description)
	})

	t.Run("rejects empty or mismatched oEmbed responses with ErrParse", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			body string
		}{
			{
				name: "empty json",
				body: `{}`,
			},
			{
				name: "mismatched status URL",
				body: `{
					"url": "https://x.com/other/status/21",
					"author_name": "other",
					"author_url": "https://x.com/other",
					"html": "<blockquote class=\"twitter-tweet\"><p>wrong post</p></blockquote>"
				}`,
			},
			{
				name: "non-twitter URL",
				body: `{
					"url": "https://evil.example/phishing",
					"author_name": "jack",
					"author_url": "https://x.com/jack",
					"html": "<blockquote class=\"twitter-tweet\"><p>phishing</p></blockquote>"
				}`,
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				p := NewParser(Config{}, nil)
				p.client = &http.Client{
					Transport: twitterTransport(func(*http.Request) (*http.Response, error) {
						return twitterJSONResponse(http.StatusOK, tt.body), nil
					}),
				}

				u, err := url.Parse("https://x.com/jack/status/20")
				require.NoError(t, err)

				_, _, err = p.ParseMetaForURL(u)
				assert.ErrorIs(t, err, ErrParse)
			})
		}
	})

	t.Run("falls back to oEmbed when FxTwitter fails", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name     string
			fxCode   int
			fxErr    error
			fxBody   string
			wantWarn bool
		}{
			{
				name:     "500 error",
				fxCode:   http.StatusInternalServerError,
				fxBody:   `{"code":500}`,
				wantWarn: true,
			},
			{
				name:     "429 rate limit",
				fxCode:   http.StatusTooManyRequests,
				fxBody:   `{"code":429}`,
				wantWarn: true,
			},
			{
				name:     "network error",
				fxErr:    context.DeadlineExceeded,
				wantWarn: true,
			},
			{
				name:     "404 silent fallback",
				fxCode:   http.StatusNotFound,
				fxBody:   `{"code":404}`,
				wantWarn: false,
			},
			{
				name:     "tombstone status",
				fxCode:   http.StatusOK,
				fxBody:   `{"code":200,"status":{"type":"tombstone","text":"unavailable"}}`,
				wantWarn: true,
			},
			{
				name:     "oversize response",
				fxCode:   http.StatusOK,
				fxBody:   strings.Repeat(" ", maxBodySize+1),
				wantWarn: true,
			},
			{
				name:     "mismatched status id",
				fxCode:   http.StatusOK,
				fxBody:   `{"code":200,"status":{"type":"status","id":"999","text":"wrong tweet"}}`,
				wantWarn: true,
			},
			{
				name:     "empty metadata status",
				fxCode:   http.StatusOK,
				fxBody:   `{"code":200,"status":{"type":"status","id":"20"}}`,
				wantWarn: true,
			},
			{
				name:     "unexpected status URL",
				fxCode:   http.StatusOK,
				fxBody:   `{"code":200,"status":{"type":"status","id":"20","url":"https://evil.example/phishing","text":"hi","author":{"screen_name":"jack","name":"jack"}}}`,
				wantWarn: true,
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				core, logs := observer.New(zap.WarnLevel)
				calls := 0
				p := NewParser(Config{FxTwitterBaseURL: "https://api.fxtwitter.com"}, zap.New(core))
				p.client = &http.Client{
					Transport: twitterTransport(func(r *http.Request) (*http.Response, error) {
						calls++
						if r.URL.Host == "api.fxtwitter.com" {
							if tt.fxErr != nil {
								return nil, tt.fxErr
							}

							return twitterJSONResponse(tt.fxCode, tt.fxBody), nil
						}

						require.Equal(t, "publish.x.com", r.URL.Host)
						return twitterJSONResponse(http.StatusOK, oembedBody), nil
					}),
				}

				u, err := url.Parse("https://x.com/jack/status/20")
				require.NoError(t, err)

				og, _, err := p.ParseMetaForURL(u)
				require.NoError(t, err)
				assert.Equal(t, 2, calls)
				assert.Equal(t, "jack (@jack) on X", og.Title)
				assert.Equal(t, "just setting up my twttr", og.Description)

				if tt.wantWarn {
					assert.Equal(t, 1, logs.Len())
				} else {
					assert.Zero(t, logs.Len())
				}
			})
		}
	})

	t.Run("does not fall back to HTML when both FxTwitter and oEmbed fail", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name       string
			oembedCode int
			wantErr    error
		}{
			{
				name:       "not found returns ErrClient",
				oembedCode: http.StatusNotFound,
				wantErr:    ErrClient,
			},
			{
				name:       "rate limited returns ErrServer",
				oembedCode: http.StatusTooManyRequests,
				wantErr:    ErrServer,
			},
			{
				name:       "server error returns ErrServer",
				oembedCode: http.StatusServiceUnavailable,
				wantErr:    ErrServer,
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				p := NewParser(Config{FxTwitterBaseURL: "https://api.fxtwitter.com"}, nil)
				p.client = &http.Client{
					Transport: twitterTransport(func(r *http.Request) (*http.Response, error) {
						require.NotEqual(t, "x.com", r.URL.Host, "must not fall back to x.com HTML")
						return twitterJSONResponse(tt.oembedCode, ""), nil
					}),
				}

				u, err := url.Parse("https://x.com/jack/status/999999999999999999999")
				require.NoError(t, err)

				_, _, err = p.ParseMetaForURL(u)
				assert.ErrorIs(t, err, tt.wantErr)
			})
		}
	})

	t.Run("unsupported twitter path returns ErrClient without network requests", func(t *testing.T) {
		t.Parallel()

		calls := 0
		p := NewParser(Config{FxTwitterBaseURL: "https://api.fxtwitter.com"}, nil)
		p.client = &http.Client{
			Transport: twitterTransport(func(*http.Request) (*http.Response, error) {
				calls++
				return twitterJSONResponse(http.StatusOK, ""), nil
			}),
		}

		u, err := url.Parse("https://x.com/home")
		require.NoError(t, err)

		_, _, err = p.ParseMetaForURL(u)
		assert.ErrorIs(t, err, ErrClient)
		assert.Zero(t, calls)
	})
}
