package tracking

import (
	"sync"
	"sync/atomic"
	"time"
)

// RestoreCoordinator is the handshake between an entity's state restore and its live tracking. The restore starts
// when the history repo arrives (Begin), and live tracking asks to start (StartLive) before it first updates the
// entity.
//
// An entity that can be given a repo calls Expect when it registers, if the server has a history provider (see
// IPMAASContainer.HistoryProviderDeclared). Live tracking then waits, for a bounded time, for the repo to arrive and
// the restore to finish, however soon after registration it starts. The provider ends the wait early by telling the
// entity there will be no repo (SetHistoryRepo(nil), which the entity passes on as Cancel). An entity that never calls
// Expect is not held back: if its repo has not arrived by the time live tracking starts, there is no restore.
//
// If the repo arrives only after live tracking has started, the restore is skipped, so a restore never overwrites
// live data.
//
// Begin and StartLive may be called from different goroutines. The zero value is ready to use.
type RestoreCoordinator struct {
	mutex       sync.Mutex
	gate        *RestoreGate
	begun       bool
	liveStarted bool
	abandoned   atomic.Bool
}

// Expect is called when the entity registers, if a repo can be expected. It makes live tracking wait for the repo, or for
// word that there will be none, up to the timeout of StartLive. It does nothing once live tracking has started.
func (c *RestoreCoordinator) Expect() {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	if c.gate == nil && !c.liveStarted {
		c.gate = NewRestoreGate()
	}
}

// Begin is called when the history repo arrives. It returns the gate to open when the restore is finished,
// whether it worked or not, and true if the restore should go ahead. It returns false if a restore has already begun
// (a restore happens once per entity) or if live tracking has already started.
func (c *RestoreCoordinator) Begin() (*RestoreGate, bool) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	// A gate that is already open was ended by Cancel: no repo was to come, and live tracking may be running.
	if c.begun || c.liveStarted || c.gate.IsOpenAndSet() {
		return nil, false
	}

	c.begun = true

	if c.gate == nil {
		c.gate = NewRestoreGate()
	}

	return c.gate, true
}

// StartLive is called before live tracking first updates the entity. If a restore has begun, or a repo is expected,
// it waits up to timeout for the restore to finish, and reports whether it did. A repo that arrives during the wait is
// restored from. When the wait runs out the restore is abandoned: Abandoned reports true from then on, and the
// restore must not apply its result. With no restore and none expected, it returns true at once.
func (c *RestoreCoordinator) StartLive(timeout time.Duration) bool {
	c.mutex.Lock()
	gate := c.gate

	if gate == nil {
		c.liveStarted = true
	}

	c.mutex.Unlock()

	if gate == nil {
		return true
	}

	finished := gate.Wait(timeout)

	if !finished {
		// Set before live tracking can update the entity, so that a restore that applies after that sees it.
		c.abandoned.Store(true)
	}

	c.mutex.Lock()
	c.liveStarted = true
	c.mutex.Unlock()

	return finished
}

// Abandoned reports whether live tracking gave up waiting for the restore. A restore that finishes after that must
// discard what it read.
func (c *RestoreCoordinator) Abandoned() bool {
	return c.abandoned.Load()
}

// Cancel ends the wait for a restore without a result: the history repo was taken away, or the provider says there will
// be none. It opens the gate, so live tracking is not held for the rest of its wait, and no restore can begin after it.
func (c *RestoreCoordinator) Cancel() {
	c.mutex.Lock()
	gate := c.gate
	c.mutex.Unlock()

	gate.Open()
}
