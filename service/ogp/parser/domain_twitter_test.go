package ogpparser

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTwitterStatusURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://X.COM:443/name/status/42/photo/1?s=20": "https://x.com/name/status/42",
		"http://mobile.twitter.com/i/web/status/42":     "https://x.com/i/status/42",
		"https://x.com/name":                            "",
		"https://x.com/name/status/42x":                 "",
		"https://x.com:8443/name/status/42":             "",
	} {
		u, err := url.Parse(raw)
		require.NoError(t, err)
		require.Equal(t, want, twitterStatusURL(u), raw)
	}
}

func TestTwitterHTMLOnly(t *testing.T) {
	for _, raw := range []string{
		"https://x.com.example.org/name/status/42",
		"https://x.com:8443/name/status/42",
		"https://x.com/name",
	} {
		t.Run(raw, func(t *testing.T) {
			u, err := url.Parse(raw)
			require.NoError(t, err)

			p := NewParser(Config{}, nil)
			stubTransport(p, func(r *http.Request) (*http.Response, error) {
				require.Equal(t, raw, r.URL.String())
				return testResponse(http.StatusOK, "<title>HTML</title>"), nil
			})

			_, meta, err := p.ParseMetaForURL(u)
			require.NoError(t, err)
			require.Equal(t, "HTML", meta.Title)
		})
	}
}

func TestTwitterPreview(t *testing.T) {
	const embed = `{"author_name":"Author","html":"<blockquote><p>A &amp; B<br><a href='link'>link</a></p>signature</blockquote>"}`

	for _, tc := range []struct {
		name        string
		status      int
		body        string
		embedStatus int
		embedBody   string
		wantErr     error
	}{
		{"prefer HTML", 200, testHTML, 0, "", nil},
		{"empty shell", 200, "<title>X</title>", 200, embed, nil},
		{"unavailable", 503, "", 200, embed, nil},
		{"missing", 404, "", 404, "", ErrClient},
		{"missing with HTML shell", 200, "<title>X</title>", 404, "", ErrClient},
		{"missing with unavailable HTML", 503, "", 404, "", ErrClient},
		{"rate limited", 503, "", 429, "", ErrServer},
		{"empty response body", 200, "", 200, "{}", ErrTemporary},
		{"invalid response", 503, "", 200, "{}", ErrServer},
		{"timeout", 503, "", -1, "", ErrServer},
		{"temporary fallback failure", 404, "", -1, "", ErrTemporary},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse("https://twitter.com/name/status/42?s=20")
			require.NoError(t, err)

			p := NewParser(Config{UserAgents: map[string]string{"twitter.com": "TestBot"}}, nil)
			calls := 0

			stubTransport(p, func(r *http.Request) (*http.Response, error) {
				calls++

				if calls == 1 {
					require.Equal(t, u.String(), r.URL.String())
					require.Equal(t, "TestBot", r.UserAgent())
					return testResponse(tc.status, tc.body), nil
				}

				require.Equal(t, "publish.x.com", r.URL.Host)
				require.Equal(t, "/oembed", r.URL.Path)
				require.Equal(t, "https://x.com/name/status/42", r.URL.Query().Get("url"))
				require.Equal(t, userAgent, r.UserAgent())

				if tc.embedStatus < 0 {
					return nil, context.DeadlineExceeded
				}

				return testResponse(tc.embedStatus, tc.embedBody), nil
			})

			og, meta, err := p.ParseMetaForURL(u)
			require.ErrorIs(t, err, tc.wantErr)

			if tc.embedStatus == 0 {
				require.Equal(t, 1, calls)
				require.Equal(t, "TITLE", og.Title)
				return
			}

			require.Equal(t, 2, calls)

			if err == nil {
				require.Equal(t, "Author", og.Title)
				require.Equal(t, "A & B\nlink", og.Description)
				require.Equal(t, "https://x.com/name/status/42", meta.URL)
			}
		})
	}
}

func TestTwitterPreservesHTMLOnOEmbedFailure(t *testing.T) {
	for _, tc := range []struct {
		name, body, title, description string
		embedStatus                    int
	}{
		{"default metadata", `<title>Post</title><meta name="description" content="Text">`, "Post", "Text", http.StatusOK},
		{"empty page", "<html></html>", "", "", http.StatusOK},
		{"shell", "<title>X</title>", "X", "", http.StatusOK},
		{"forbidden", "<title>Post</title>", "Post", "", http.StatusForbidden},
		{"rate limited", "<title>Post</title>", "Post", "", http.StatusTooManyRequests},
		{"unavailable", "<title>Post</title>", "Post", "", http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse("https://x.com/name/status/42")
			require.NoError(t, err)

			p := NewParser(Config{}, nil)
			var hosts []string

			stubTransport(p, func(r *http.Request) (*http.Response, error) {
				hosts = append(hosts, r.URL.Host)

				if r.URL.Host == "x.com" {
					return testResponse(http.StatusOK, tc.body), nil
				}

				return testResponse(tc.embedStatus, "{}"), nil
			})

			og, meta, err := p.ParseMetaForURL(u)
			require.NoError(t, err)
			require.Equal(t, []string{"x.com", "publish.x.com"}, hosts)
			require.True(t, meta.RetrySoon)

			result := p.MergeDefaultPageMetaAndOpenGraph(og, meta)
			require.Equal(t, tc.title, result.Title)
			require.Equal(t, tc.description, result.Description)
		})
	}
}

func TestTwitterPartialOEmbed(t *testing.T) {
	const page = `<title>Page title</title><meta name="description" content="Page description">`

	for _, tc := range []struct {
		name, embed, title, description string
	}{
		{"author only", `{"author_name":"Author"}`, "Author", "Page description"},
		{"text only", `{"html":"<p>Post</p>"}`, "Page title", "Post"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse("https://X.COM.:443/name/status/42")
			require.NoError(t, err)

			p := NewParser(Config{UserAgents: map[string]string{"x.com": "TestBot"}}, nil)

			stubTransport(p, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == u.Host {
					require.Equal(t, "TestBot", r.UserAgent())
					return testResponse(http.StatusOK, page), nil
				}

				require.Equal(t, "publish.x.com", r.URL.Host)
				return testResponse(http.StatusOK, tc.embed), nil
			})

			og, meta, err := p.ParseMetaForURL(u)
			require.NoError(t, err)
			require.False(t, meta.RetrySoon)

			result := p.MergeDefaultPageMetaAndOpenGraph(og, meta)
			require.Equal(t, tc.title, result.Title)
			require.Equal(t, tc.description, result.Description)
			require.Equal(t, "https://x.com/name/status/42", result.URL)
		})
	}
}
