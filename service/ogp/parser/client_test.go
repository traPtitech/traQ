package ogpparser

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/utils/imaging"
)

func TestIsPrivateIP(t *testing.T) {
	t.Parallel()
	tests := []struct {
		ip   string
		want bool
	}{
		{"127.0.0.1", true},
		{"::1", true},
		{"10.0.0.1", true},
		{"172.16.0.1", true},
		{"192.168.0.1", true},
		{"fd00::1", true},
		{"169.254.169.254", true},
		{"fe80::1", true},
		{"0.0.0.0", true},
		{"0.1.2.3", true},
		{"::", true},
		{"224.0.0.1", true},
		{"100.64.0.1", true},
		{"100.100.100.200", true},
		{"198.18.0.1", true},
		{"255.255.255.255", true},
		{"::ffff:127.0.0.1", true},
		{"::ffff:169.254.169.254", true},
		{"64:ff9b::7f00:1", true},
		{"8.8.8.8", false},
		{"1.1.1.1", false},
		{"2001:4860:4860::8888", false},
	}
	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			t.Parallel()
			ip := net.ParseIP(tt.ip)
			require.NotNil(t, ip)
			assert.Equal(t, tt.want, isPrivateIP(ip))
		})
	}
	t.Run("nil", func(t *testing.T) {
		t.Parallel()
		assert.True(t, isPrivateIP(nil))
	})
}

func TestClientBlocksPrivateIP(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(testHTML))
	}))
	t.Cleanup(server.Close)

	t.Run("ParseMetaForURL", func(t *testing.T) {
		t.Parallel()
		u, err := url.Parse(server.URL)
		require.NoError(t, err)
		_, _, err = NewParser(Config{}, nil).ParseMetaForURL(u)
		assert.ErrorIs(t, err, ErrNetwork)
	})
	t.Run("FetchImageSize", func(t *testing.T) {
		t.Parallel()
		_, _, err := imaging.FetchImageSize(context.Background(), &client, server.URL+"/image.png")
		assert.ErrorContains(t, err, "private IP address is not allowed")
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func testResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header: http.Header{
			"Content-Type": {"text/html"},
		},
		Body: io.NopCloser(strings.NewReader(body)),
	}
}

func stubTransport(p *Parser, f roundTripFunc) {
	transport := p.client.Transport.(userAgentTransport)
	transport.base = f
	p.client.Transport = transport
}

func TestUserAgentRedirects(t *testing.T) {
	p := NewParser(Config{UserAgents: map[string]string{"twitter.com": "FirstBot", "x.com": "SecondBot"}}, nil)
	var agents []string

	stubTransport(p, func(r *http.Request) (*http.Response, error) {
		agents = append(agents, r.UserAgent())

		var location string
		switch r.URL.Hostname() {
		case "twitter.com":
			location = "https://X.COM:443/next"
		case "X.COM":
			location = "https://sub.x.com/end"
		default:
			return testResponse(200, testHTML), nil
		}

		resp := testResponse(302, "")
		resp.Header.Set("Location", location)
		return resp, nil
	})

	u, err := url.Parse("https://twitter.com/start")
	require.NoError(t, err)
	_, _, err = p.ParseMetaForURL(u)
	require.NoError(t, err)
	require.Equal(t, []string{"FirstBot", "SecondBot", userAgent}, agents)
}

func TestUserAgentForHost(t *testing.T) {
	transport := newUserAgentTransport(nil, map[string]string{
		"publish.x.com.":   "OtherBot",
		"*.x.com":          "GeneralBot",
		"*.media.x.com.":   "MediaBot",
		"img.media.x.com.": "ImageBot",
		"publish.x.com":    "",
	})

	for host, want := range map[string]string{
		"mobile.X.COM.":                     "GeneralBot",
		"img.media.x.com.":                  "ImageBot",
		"publish.x.com.":                    userAgent,
		"x.com":                             userAgent,
		strings.Repeat("a.", 128) + "x.com": userAgent,
		"mobile.X.COM":                      "GeneralBot",
		"a.b.x.com":                         "GeneralBot",
		"media.x.com":                       "GeneralBot",
		"cdn.media.x.com":                   "MediaBot",
		"img.media.x.com":                   "ImageBot",
		"publish.x.com":                     userAgent,
		"notx.com":                          userAgent,
		"x.com.example.org":                 userAgent,
	} {
		require.Equal(t, want, transport.userAgentForHost(host), host)
	}
}
