//go:build test

package stream

// testHookBeforeWait, if set, runs in ReadBlocking after the read lock is
// released and before the reader waits. Not safe to set from parallel tests.
var testHookBeforeWait func()

func beforeWait() {
	if testHookBeforeWait != nil {
		testHookBeforeWait()
	}
}
