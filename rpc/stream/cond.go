package stream

import (
	"context"
	"sync"
)

// Cond implements conditional variable with a channel
type Cond struct {
	mu sync.Mutex // guards ch
	ch chan struct{}
}

func NewCond() *Cond {
	return &Cond{ch: make(chan struct{})}
}

// Chan returns the channel that the next Broadcast closes. Take it while
// holding the lock that guards the condition, so a Broadcast that runs after
// the lock is released is not missed.
func (c *Cond) Chan() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ch
}

// Wait returns true if the condition is signaled, false if the context is canceled.
// It misses a Broadcast that runs before it takes the channel; use Chan and
// WaitChan when the condition is checked under a lock.
func (c *Cond) Wait(ctx context.Context) bool {
	return WaitChan(ctx, c.Chan())
}

// WaitChan returns true once ch is closed, false if the context is canceled first.
func WaitChan(ctx context.Context, ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	case <-ctx.Done():
		return false
	}
}

func (c *Cond) Broadcast() {
	c.mu.Lock()
	defer c.mu.Unlock()
	close(c.ch)
	c.ch = make(chan struct{})
}
