//go:build !test

package stream

// beforeWait runs in ReadBlocking between releasing the read lock and waiting.
// It does nothing outside builds with the test tag.
func beforeWait() {}
