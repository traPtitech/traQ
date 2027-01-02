// Package scutil exposes sc cache statistics through Prometheus.
package scutil

import (
	"sync"
	"weak"

	"github.com/motoki317/sc"
	"github.com/prometheus/client_golang/prometheus"
)

var (
	caches   collector
	hitRatio = prometheus.NewDesc("traq_sc_cache_hit_ratio",
		"Fraction of lookups that hit, including grace hits, since cache creation.",
		[]string{"cache"}, nil)
	lookups = prometheus.NewDesc("traq_sc_cache_lookups_total",
		"Cache lookups by result.",
		[]string{"cache", "result"}, nil)
)

func init() {
	prometheus.MustRegister(&caches)
}

// TrackMetrics exposes the latest cache for a fixed name and returns it unchanged.
func TrackMetrics[K comparable, V any](name string, cache *sc.Cache[K, V]) *sc.Cache[K, V] {
	// Let sc stop its cleaner when the cache is no longer used.
	ref := weak.Make(cache)
	caches.sources.Store(name, func() (sc.Stats, bool) {
		if c := ref.Value(); c != nil {
			return c.Stats(), true
		}
		return sc.Stats{}, false
	})
	return cache
}

type collector struct {
	sources sync.Map // string -> func() (sc.Stats, bool)
}

func (*collector) Describe(ch chan<- *prometheus.Desc) {
	ch <- hitRatio
	ch <- lookups
}

func (c *collector) Collect(ch chan<- prometheus.Metric) {
	c.sources.Range(func(key, value any) bool {
		stats, ok := value.(func() (sc.Stats, bool))()
		if !ok {
			return true
		}
		name := key.(string)
		ch <- prometheus.MustNewConstMetric(hitRatio, prometheus.GaugeValue, stats.HitRatio(), name)
		ch <- prometheus.MustNewConstMetric(lookups, prometheus.CounterValue, float64(stats.Hits), name, "hit")
		ch <- prometheus.MustNewConstMetric(lookups, prometheus.CounterValue, float64(stats.GraceHits), name, "grace_hit")
		ch <- prometheus.MustNewConstMetric(lookups, prometheus.CounterValue, float64(stats.Misses), name, "miss")
		return true
	})
}
