package tracking

import (
	"sync"
	"testing"
	"time"
)

func TestRestoreGate_NilGateIsOpen(t *testing.T) {
	var gate *RestoreGate

	if !gate.IsOpen() {
		t.Error("a nil gate must be open")
	}

	if !gate.Wait(time.Hour) {
		t.Error("waiting on a nil gate must return at once")
	}

	select {
	case <-gate.Done():
	default:
		t.Error("a nil gate's Done channel must be closed")
	}

	// Must not panic.
	gate.Open()
}

func TestRestoreGate_WaitTimesOutWithoutOpeningTheGate(t *testing.T) {
	gate := NewRestoreGate()

	if gate.Wait(10 * time.Millisecond) {
		t.Fatal("Wait reported open for a gate that was never opened")
	}

	if gate.IsOpen() {
		t.Fatal("timing out must not open the gate")
	}

	if gate.Wait(0) {
		t.Fatal("a zero timeout must just report the state")
	}

	// A restore that finishes after the wait gave up can still open it, and can tell that it was late.
	gate.Open()

	if !gate.IsOpen() {
		t.Fatal("gate should be open after Open")
	}
}

func TestRestoreGate_OpenReleasesEveryWaiterAndIsRepeatable(t *testing.T) {
	gate := NewRestoreGate()

	var started, finished sync.WaitGroup

	for range 5 {
		started.Add(1)

		finished.Go(func() {
			started.Done()

			if !gate.Wait(5 * time.Second) {
				t.Error("a waiter timed out")
			}
		})
	}

	started.Wait()
	gate.Open()
	gate.Open()
	finished.Wait()
}

func TestBucket_IsZero(t *testing.T) {
	if !(Bucket{}).IsZero() {
		t.Error("the zero bucket must report zero")
	}

	if (Bucket{Width: time.Minute}).IsZero() {
		t.Error("a fixed-width bucket is not zero")
	}

	if (Bucket{CalendarDay: true, TimeZone: "UTC"}).IsZero() {
		t.Error("a calendar-day bucket is not zero")
	}
}
