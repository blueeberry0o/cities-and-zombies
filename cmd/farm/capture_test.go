// capture_test.go — Story 11 T7: in-memory farmIO for driving the scheduler in tests.
package main

import (
	"io"
	"sync"
	"testing"
	"time"
)

// captureIO is a thread-safe farmIO for tests: it records every emitted
// message and signals waiters via notify.
type captureIO struct {
	msgs    chan any
	mu      sync.Mutex
	emitted []any
	notify  chan struct{}
}

func newCaptureIO() *captureIO {
	return &captureIO{
		msgs:   make(chan any, 512),
		notify: make(chan struct{}, 256),
	}
}

func (c *captureIO) Emit(msg any) error {
	c.mu.Lock()
	c.emitted = append(c.emitted, msg)
	c.mu.Unlock()
	select {
	case c.notify <- struct{}{}:
	default:
	}
	return nil
}

func (c *captureIO) WaitMessage() (any, bool) {
	msg, ok := <-c.msgs
	return msg, ok
}

func (c *captureIO) PeekMessage() (any, bool, error) {
	select {
	case msg, ok := <-c.msgs:
		if !ok {
			return nil, false, io.EOF
		}
		return msg, true, nil
	default:
		return nil, false, nil
	}
}

// push enqueues a trainer message synchronously.
func (c *captureIO) push(m any) {
	c.msgs <- m
}

// close closes the input channel (trainer EOF).
func (c *captureIO) close() {
	close(c.msgs)
}

// snapshot returns a copy of the emitted messages.
func (c *captureIO) snapshot() []any {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]any, len(c.emitted))
	copy(out, c.emitted)
	return out
}

// emitCount is the number of messages emitted so far.
func (c *captureIO) emitCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.emitted)
}

// countObsBatches returns how many obs_batch_ready messages were emitted.
func countObsBatches(c *captureIO) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, m := range c.emitted {
		if _, ok := m.(ObsBatchReady); ok {
			n++
		}
	}
	return n
}

// newestBatch returns the most recently emitted obs_batch_ready.
func newestBatch(c *captureIO) *ObsBatchReady {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := len(c.emitted) - 1; i >= 0; i-- {
		if b, ok := c.emitted[i].(ObsBatchReady); ok {
			return &b
		}
	}
	return nil
}

// waitBatch blocks until at least n obs_batch_ready messages have been
// emitted and returns the newest one.
func waitBatch(t *testing.T, c *captureIO, n int) ObsBatchReady {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		select {
		case <-c.notify:
			if countObsBatches(c) >= n {
				if b := newestBatch(c); b != nil {
					return *b
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for at least %d obs_batch_ready messages", n)
			return ObsBatchReady{}
		}
	}
}

// countWhere returns how many emitted messages satisfy pred.
func countWhere(c *captureIO, pred func(any) bool) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, m := range c.emitted {
		if pred(m) {
			n++
		}
	}
	return n
}

// episodeEnds returns all emitted episode_end messages.
func episodeEnds(c *captureIO) []EpisodeEnd {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]EpisodeEnd, 0, 4)
	for _, m := range c.emitted {
		if e, ok := m.(EpisodeEnd); ok {
			out = append(out, e)
		}
	}
	return out
}
