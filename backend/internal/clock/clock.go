package clock

import (
	"sync"
	"time"
)

// Clock abstracts wall time so deadlines, schedules, and reminders can be tested deterministically.
type Clock interface {
	Now() time.Time
}

type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now().UTC() }

type TestClock struct {
	mu  sync.RWMutex
	now time.Time
}

func NewTestClock(initial time.Time) *TestClock {
	return &TestClock{now: initial.UTC()}
}

func (c *TestClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.now
}

func (c *TestClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *TestClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t.UTC()
}
