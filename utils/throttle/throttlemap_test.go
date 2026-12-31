package throttle

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMapCoalescesTriggers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := make(chan time.Time, 3)
		throttles := Map[string]{
			throttles: make(map[string]*throttleEntry),
			interval:  time.Second,
			callback:  func(string) { calls <- time.Now() },
		}

		start := time.Now()
		throttles.Trigger("key")
		synctest.Wait()
		require.Len(t, calls, 1)
		require.Equal(t, start, <-calls)

		throttles.Trigger("key")
		time.Sleep(time.Second / 2)
		throttles.Trigger("key")
		synctest.Wait()
		require.Empty(t, calls)

		time.Sleep(time.Second / 2)
		synctest.Wait()
		require.Len(t, calls, 1)
		require.Equal(t, start.Add(time.Second), <-calls)

		time.Sleep(time.Second)
		synctest.Wait()
		require.Empty(t, calls)
	})
}

func TestMapStopCancelsPendingCallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := make(chan struct{}, 3)
		throttles := Map[string]{
			throttles: make(map[string]*throttleEntry),
			interval:  time.Second,
			callback:  func(string) { calls <- struct{}{} },
		}

		throttles.Trigger("key")
		synctest.Wait()

		throttles.Trigger("key")
		throttles.Stop("key")
		throttles.Trigger("key")
		synctest.Wait()
		require.Len(t, calls, 2)

		time.Sleep(time.Second)
		synctest.Wait()
		require.Len(t, calls, 2)
	})
}
