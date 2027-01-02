package scutil

import (
	"context"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/motoki317/sc"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/require"
)

func TestTrackMetrics(t *testing.T) {
	registry := prometheus.NewPedanticRegistry()
	registry.MustRegister(&caches)
	handler := promhttp.HandlerFor(registry, promhttp.HandlerOpts{})
	scrape := func() []string {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
		require.Equal(t, 200, rec.Code)
		return strings.Split(rec.Body.String(), "\n")
	}

	load := func(_ context.Context, key int) (int, error) { return key, nil }
	fresh := TrackMetrics("fresh", sc.NewMust(load, time.Hour, time.Hour))
	grace := TrackMetrics("grace", sc.NewMust(load, 0, time.Hour))
	require.Contains(t, scrape(), `traq_sc_cache_hit_ratio{cache="fresh"} 0`)

	for _, cache := range []*sc.Cache[int, int]{fresh, grace} {
		_, err := cache.Get(t.Context(), 1)
		require.NoError(t, err)
		_, ok := cache.GetIfExists(1)
		require.True(t, ok)
	}
	lines := scrape()
	require.Contains(t, lines, `traq_sc_cache_hit_ratio{cache="fresh"} 0.5`)
	require.Contains(t, lines, `traq_sc_cache_lookups_total{cache="fresh",result="hit"} 1`)
	require.Contains(t, lines, `traq_sc_cache_lookups_total{cache="fresh",result="miss"} 1`)
	require.Contains(t, lines, `traq_sc_cache_hit_ratio{cache="grace"} 0.5`)
	require.Contains(t, lines, `traq_sc_cache_lookups_total{cache="grace",result="grace_hit"} 1`)
	require.Contains(t, lines, `traq_sc_cache_lookups_total{cache="grace",result="hit"} 0`)

	replacement := TrackMetrics("fresh", sc.NewMust(load, time.Hour, time.Hour))
	require.Contains(t, scrape(), `traq_sc_cache_hit_ratio{cache="fresh"} 0`)
	runtime.KeepAlive(replacement)
	runtime.KeepAlive(fresh)
	runtime.KeepAlive(grace)
}
