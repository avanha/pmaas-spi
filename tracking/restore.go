package tracking

import (
	"sync"
	"sync/atomic"
	"time"
)

// RestoreCoordinator is the handshake between an entity's state restore and its live tracking. The restore starts
// when the history repo arrives (Begin), and live tracking asks to start (StartLive) before it first updates the
// entity. If a restore has begun, live tracking waits for it, for a bounded time. If none has, because there is no
// history repo, there is nothing to wait for and it starts at once. If the repo arrives only after live tracking has
// started, the restore is skipped, so a restore never overwrites live data.
//
// Begin and StartLive may be called from different goroutines. The zero value is ready to use.
type RestoreCoordinator struct {
	mutex       sync.Mutex
	gate        *RestoreGate
	begun       bool
	liveStarted bool
	abandoned   atomic.Bool
}

// Begin is called when the history repo arrives. It returns the gate to open when the restore is finished,
// whether it worked or not, and true if the restore should go ahead. It returns false if a restore has already begun
// (a restore happens once per entity) or if live tracking has already started.
func (c *RestoreCoordinator) Begin() (*RestoreGate, bool) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	if c.begun || c.liveStarted {
		return nil, false
	}

	c.begun = true
	c.gate = NewRestoreGate()

	return c.gate, true
}

// StartLive is called before live tracking first updates the entity. If a restore has begun it waits up to timeout
// for it to finish, and reports whether it did. When the wait runs out the restore is abandoned: Abandoned reports
// true from then on, and the restore must not apply its result. With no restore, it returns true at once.
func (c *RestoreCoordinator) StartLive(timeout time.Duration) bool {
	c.mutex.Lock()
	c.liveStarted = true
	gate := c.gate
	c.mutex.Unlock()

	if gate.Wait(timeout) {
		return true
	}

	c.abandoned.Store(true)

	return false
}

// Abandoned reports whether live tracking gave up waiting for the restore. A restore that finishes after that must
// discard what it read.
func (c *RestoreCoordinator) Abandoned() bool {
	return c.abandoned.Load()
}

// Cancel ends a restore that has begun without a result, for example because the history repo was taken away. It opens
// the gate, so live tracking is not held for the rest of its wait.
func (c *RestoreCoordinator) Cancel() {
	c.mutex.Lock()
	gate := c.gate
	c.mutex.Unlock()

	gate.Open()
}
