package throttle

import (
	"sync"
	"time"
)

type Map[K comparable] struct {
	throttles map[K]*throttleEntry
	interval  time.Duration
	ttl       time.Duration
	mu        sync.Mutex
	callback  func(K)
}

type throttleEntry struct {
	timer         *time.Timer
	pending       bool
	nextRun       time.Time
	lastTriggered time.Time
}

// NewThrottleMap creates a new ThrottleMap.
// The callback function will be called with the key when the throttle is triggered.
// The interval is the time period in which the callback can be triggered.
// The ttl is the time to live for each key in the map, after which it will be removed.
func NewThrottleMap[K comparable](interval, ttl time.Duration, callback func(K)) *Map[K] {
	t := &Map[K]{
		throttles: make(map[K]*throttleEntry),
		interval:  interval,
		ttl:       ttl,
		callback:  callback,
	}

	go t.gcLoop()
	return t
}

// Trigger schedules a callback for key. The first call runs asynchronously,
// and triggers during the interval are coalesced into one trailing call.
func (tm *Map[K]) Trigger(key K) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	entry := tm.throttles[key]
	if entry == nil {
		entry = &throttleEntry{}
		tm.throttles[key] = entry
	}

	entry.lastTriggered = time.Now()
	entry.pending = true

	// Keep the timer assigned during the callback to serialize runs for this entry.
	if entry.timer == nil {
		entry.timer = time.AfterFunc(entry.nextRun.Sub(entry.lastTriggered), func() {
			tm.run(key, entry)
		})
	}
}

func (tm *Map[K]) run(key K, entry *throttleEntry) {
	tm.mu.Lock()
	if tm.throttles[key] != entry {
		tm.mu.Unlock()
		return
	}

	entry.pending = false
	entry.nextRun = time.Now().Add(tm.interval)
	tm.mu.Unlock()

	tm.callback(key)

	tm.mu.Lock()
	defer tm.mu.Unlock()

	if tm.throttles[key] != entry {
		return
	}

	if entry.pending {
		entry.timer.Reset(time.Until(entry.nextRun))
	} else {
		entry.timer = nil
	}
}

func (tm *Map[K]) Stop(key K) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	if entry := tm.throttles[key]; entry != nil {
		tm.remove(key, entry)
	}
}

func (tm *Map[K]) remove(key K, entry *throttleEntry) {
	if entry.timer != nil {
		entry.timer.Stop()
	}

	delete(tm.throttles, key)
}

func (tm *Map[K]) gcLoop() {
	for range time.Tick(tm.ttl / 2) {
		tm.mu.Lock()

		now := time.Now()
		for key, entry := range tm.throttles {
			if now.Sub(entry.lastTriggered) > tm.ttl {
				tm.remove(key, entry)
			}
		}

		tm.mu.Unlock()
	}
}
