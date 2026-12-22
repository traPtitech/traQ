package message

import (
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"
)

func TestNonceManagerConcurrent(t *testing.T) {
	m := NewNonceManager()
	user := uuid.Must(uuid.NewV4())
	var calls atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 32 {
		wg.Go(func() {
			<-start
			err := m.Do(user, "same", func() error {
				calls.Add(1)
				return nil
			})
			if err != nil && err != ErrDuplicateNonce {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
	close(start)
	wg.Wait()
	require.EqualValues(t, 1, calls.Load())
}

func TestNonceManagerRetry(t *testing.T) {
	m := NewNonceManager()
	user := uuid.Must(uuid.NewV4())
	post := func() error { return nil }
	failure := errors.New("post failed")

	require.ErrorIs(t, m.Do(user, "retry", func() error { return failure }), failure)
	require.NoError(t, m.Do(user, "retry", post))
	require.ErrorIs(t, m.Do(user, "retry", post), ErrDuplicateNonce)
	require.NoError(t, m.Do(uuid.Must(uuid.NewV4()), "retry", post))
	require.NoError(t, m.Do(user, "", post))
	require.NoError(t, m.Do(user, "", post))
}

func TestNonceManagerExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewNonceManager()
		user := uuid.Must(uuid.NewV4())
		post := func() error { return nil }
		require.NoError(t, m.Do(user, "slow", func() error {
			time.Sleep(nonceTTL)
			require.ErrorIs(t, m.Do(user, "slow", post), ErrDuplicateNonce)
			return nil
		}))
		time.Sleep(nonceTTL - time.Nanosecond)
		require.ErrorIs(t, m.Do(user, "slow", post), ErrDuplicateNonce)
		time.Sleep(time.Nanosecond)
		require.NoError(t, m.Do(user, "slow", post))
	})
}

func TestNonceManagerCapacity(t *testing.T) {
	m := NewNonceManager()
	user := uuid.Must(uuid.NewV4())
	post := func() error { return nil }
	require.NoError(t, m.Do(user, "pending", func() error {
		for i := range maxNonces {
			require.NoError(t, m.Do(user, strconv.Itoa(i), post))
		}
		require.Len(t, m.used, maxNonces)
		require.ErrorIs(t, m.Do(user, "pending", post), ErrDuplicateNonce)
		require.NoError(t, m.Do(user, "0", post))
		return nil
	}))
	require.Len(t, m.completed, maxNonces)
}

func TestNonceManagerAllPending(t *testing.T) {
	m := NewNonceManager()
	user := uuid.Must(uuid.NewV4())
	for i := range maxNonces {
		require.NoError(t, m.reserve(nonceKey{user, strconv.Itoa(i)}))
	}
	require.ErrorIs(t, m.reserve(nonceKey{user, "new"}), ErrNonceCapacity)
	require.ErrorIs(t, m.reserve(nonceKey{user, "0"}), ErrDuplicateNonce)
	require.Len(t, m.used, maxNonces)
}
