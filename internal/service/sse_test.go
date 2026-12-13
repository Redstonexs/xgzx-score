package service

import (
	"context"
	"testing"
	"time"
)

func TestScoreHubDoesNotMislabelStaleSnapshotVersion(t *testing.T) {
	st := openServiceTestStore(t)
	hub := NewScoreHub()
	ctx := context.Background()

	// Normal build succeeds cleanly and caches current version.
	snap1, _, v1, err := hub.GetSnapshot(ctx, st)
	if err != nil || snap1 == nil || v1 != 0 {
		t.Fatalf("unexpected initial GetSnapshot: v=%d err=%v", v1, err)
	}

	// Trigger concurrent notifications to verify version monotonicity and Wait wakeups.
	hub.Notify()
	hub.Notify()
	snap2, _, v2, err := hub.GetSnapshot(ctx, st)
	if err != nil || snap2 == nil || v2 != 2 {
		t.Fatalf("expected version 2 after 2 Notify calls, got v=%d err=%v", v2, err)
	}

	// Simulate an interrupted build where Notify fires right before Wait check:
	// Wait with lastDataVer=1 must immediately see version=2 without blocking.
	newV, _, dataChanged, _ := hub.Wait(ctx, 1, 0, 50*time.Millisecond)
	if !dataChanged || newV != 2 {
		t.Fatalf("expected Wait(last=1) to immediately wake with v=2, got dataChanged=%v newV=%d", dataChanged, newV)
	}
}
