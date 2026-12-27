package tracking

import (
	"testing"
	"time"
)

func TestRestoreCoordinator_NoRestoreMeansLiveTrackingStartsAtOnce(t *testing.T) {
	var c RestoreCoordinator

	start := time.Now()

	if !c.StartLive(time.Minute) {
		t.Fatal("with nothing to restore StartLive must report ready")
	}

	if time.Since(start) > time.Second {
		t.Fatal("StartLive waited with nothing to wait for")
	}
}

func TestRestoreCoordinator_LiveTrackingWaitsForTheRestore(t *testing.T) {
	var c RestoreCoordinator
	gate, ok := c.Begin()

	if !ok {
		t.Fatal("the first Begin must go ahead")
	}

	go func() {
		time.Sleep(20 * time.Millisecond)
		gate.Open()
	}()

	if !c.StartLive(5 * time.Second) {
		t.Fatal("StartLive should have seen the restore finish")
	}

	if c.Abandoned() {
		t.Fatal("a finished restore is not abandoned")
	}
}

func TestRestoreCoordinator_ATimedOutWaitAbandonsTheRestore(t *testing.T) {
	var c RestoreCoordinator
	gate, _ := c.Begin()

	if c.StartLive(10 * time.Millisecond) {
		t.Fatal("StartLive must report that the restore did not finish")
	}

	if !c.Abandoned() {
		t.Fatal("the restore should be abandoned, so that it discards its result")
	}

	// The late restore can still open the gate; that must be harmless.
	gate.Open()
}

func TestRestoreCoordinator_ARestoreHappensOnceAndNeverAfterLiveTracking(t *testing.T) {
	var c RestoreCoordinator

	if _, ok := c.Begin(); !ok {
		t.Fatal("first Begin must go ahead")
	}

	if _, ok := c.Begin(); ok {
		t.Fatal("a second restore must not begin")
	}

	var late RestoreCoordinator
	late.StartLive(0)

	if _, ok := late.Begin(); ok {
		t.Fatal("a repo that arrives after live tracking started must not restore")
	}
}

func TestRestoreCoordinator_CancelReleasesLiveTracking(t *testing.T) {
	var c RestoreCoordinator
	c.Begin()
	c.Cancel()

	if !c.StartLive(time.Hour) {
		t.Fatal("a canceled restore must not hold live tracking")
	}

	// Cancel without a restore must not panic.
	var none RestoreCoordinator
	none.Cancel()
}
