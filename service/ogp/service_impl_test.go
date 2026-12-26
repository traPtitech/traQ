package ogp

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	ogpparser "github.com/traPtitech/traQ/service/ogp/parser"
)

func TestCacheDuration(t *testing.T) {
	require.Equal(t, 7*24*time.Hour, cacheDuration(&ogpparser.DefaultPageMeta{}, nil))
	require.Zero(t, cacheDuration(&ogpparser.DefaultPageMeta{RetrySoon: true}, nil))
	require.Zero(t, cacheDuration(nil, ogpparser.ErrServer))
	require.Zero(t, cacheDuration(nil, ogpparser.ErrTemporary))

	for _, err := range []error{
		ogpparser.ErrClient, ogpparser.ErrParse, ogpparser.ErrNetwork,
		ogpparser.ErrContentTypeNotSupported, ogpparser.ErrNotAllowed,
	} {
		require.Equal(t, 7*24*time.Hour, cacheDuration(nil, err), err.Error())
	}
}
