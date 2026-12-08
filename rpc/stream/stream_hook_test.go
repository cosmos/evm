//go:build test

package stream

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestStreamReadBlockingWakesOnAddBeforeWait(t *testing.T) {
	stream := NewStream[int](16, 31)

	// Add an item in the gap between the reader releasing its lock and waiting.
	// The reader must wake for it instead of waiting for a later Add.
	var once sync.Once
	testHookBeforeWait = func() { once.Do(func() { stream.Add(1) }) }
	t.Cleanup(func() { testHookBeforeWait = nil })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	items, offset := stream.ReadBlocking(ctx, 0)
	require.Equal(t, []int{1}, items)
	require.Equal(t, 1, offset)
}
