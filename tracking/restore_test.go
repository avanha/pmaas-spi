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

func TestRestoreCoordinator_AnExpectedRepoMakesLiveTrackingWaitUntilItArrivesAndRestores(t *testing.T) {
	var c RestoreCoordinator
	c.Expect()

	go func() {
		time.Sleep(30 * time.Millisecond)
		gate, ok := c.Begin()

		if !ok {
			t.Error("the repo arriving after Expect must be allowed to restore")
			return
		}

		time.Sleep(20 * time.Millisecond)
		gate.Open()
	}()

	start := time.Now()

	if !c.StartLive(5 * time.Second) {
		t.Fatal("StartLive should have seen the restore finish")
	}

	if time.Since(start) < 40*time.Millisecond {
		t.Fatal("StartLive must wait for a repo that was expected, even before it arrived")
	}
}

func TestRestoreCoordinator_ExpectedButTheProviderDeclinesReleasesLiveTrackingAtOnce(t *testing.T) {
	var c RestoreCoordinator
	c.Expect()
	c.Cancel()

	start := time.Now()

	if !c.StartLive(time.Hour) || time.Since(start) > time.Second {
		t.Fatal("a declined entity must not be held back")
	}

	if _, ok := c.Begin(); ok {
		t.Fatal("no restore may begin after the provider declined")
	}
}

func TestRestoreCoordinator_ExpectedButNothingComesTimesOutAndAbandons(t *testing.T) {
	var c RestoreCoordinator
	c.Expect()

	if c.StartLive(20 * time.Millisecond) {
		t.Fatal("nothing arrived, so StartLive must report that it did not finish")
	}

	if _, ok := c.Begin(); ok {
		t.Fatal("a repo that arrives after live tracking started must not restore")
	}
}

func TestRestoreCoordinator_ExpectAfterLiveTrackingStartedDoesNothing(t *testing.T) {
	var c RestoreCoordinator
	c.StartLive(0)
	c.Expect()

	start := time.Now()

	if !c.StartLive(time.Hour) || time.Since(start) > time.Second {
		t.Fatal("Expect after the start of live tracking must not hold anything back")
	}
}
