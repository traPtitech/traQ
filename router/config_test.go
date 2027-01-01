package router

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProvideSessionSecure(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		origin string
		want   bool
	}{
		{name: "https origin", origin: "https://q.trap.jp", want: true},
		{name: "uppercase https scheme", origin: "HTTPS://q.trap.jp", want: true},
		{name: "http origin", origin: "http://localhost:3000", want: false},
		{name: "empty origin", origin: "", want: false},
		{name: "scheme-less origin", origin: "q.trap.jp", want: false},
		{name: "invalid origin", origin: "://invalid", want: false},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, provideSessionSecure(&Config{Origin: tc.origin}))
		})
	}
}
