package tracking

import (
	"sync"
	"time"
)

// RestoreGate holds an entity's live tracking back until its state has been restored from history, or the restore
// has failed, or a bounded time has run out. An entity that has no restore to wait for simply has no gate: a nil
// *RestoreGate is open, so callers do not need to check for one.
//
// The gate is a channel that is closed once. Closing never blocks, and any number of goroutines can wait on it, so it
// has none of the hand-off hazards of sending a result to a single waiter.
type RestoreGate struct {
	once sync.Once
	done chan struct{}
}

// NewRestoreGate creates a gate that holds live tracking back: Wait blocks until Open is called.
func NewRestoreGate() *RestoreGate {
	return &RestoreGate{done: make(chan struct{})}
}

// Open lets live tracking proceed. It is safe to call more than once and from any goroutine; the first call counts.
func (g *RestoreGate) Open() {
	if g == nil {
		return
	}

	g.once.Do(func() { close(g.done) })
}

// IsOpen reports whether the gate has been opened. A nil gate is open.
func (g *RestoreGate) IsOpen() bool {
	if g == nil {
		return true
	}

	select {
	case <-g.done:
		return true
	default:
		return false
	}
}

// IsOpenAndSet reports whether the gate exists and has been opened. Unlike IsOpen, a nil gate is not open here.
func (g *RestoreGate) IsOpenAndSet() bool {
	return g != nil && g.IsOpen()
}

// Done returns a channel that is closed when the gate opens, for use in a select. A nil gate returns a closed channel.
func (g *RestoreGate) Done() <-chan struct{} {
	if g == nil {
		return closedChannel
	}

	return g.done
}

// Wait blocks until the gate opens or the timeout passes, and reports whether the gate is open. A timeout of zero
// or less just reports the current state. The gate is not opened by timing out: a restore that finishes later can
// still tell, through IsOpen, that it came too late.
func (g *RestoreGate) Wait(timeout time.Duration) bool {
	if g.IsOpen() {
		return true
	}

	if timeout <= 0 {
		return false
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-g.done:
		return true
	case <-timer.C:
		return g.IsOpen()
	}
}

var closedChannel = func() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)

	return ch
}()
