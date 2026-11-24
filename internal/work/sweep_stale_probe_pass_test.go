package work

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"compound/internal/runattempt"
)

// The once-per-pass snapshot contract (see DefaultSweepStaleProbe): the
// run-attempt list is read exactly once per probe instance — one pass, one
// liveness definition — never once per candidate envelope. The un-memoized
// probe re-listed every attempt in the home per candidate; at real-home scale
// (~69k attempt files, hundreds of candidates) the dry-run never finished.
func TestSweepStaleProbeListsRunAttemptsOncePerPass(t *testing.T) {
	t.Parallel()

	homePath := t.TempDir()
	now := time.Date(2026, 11, 24, 4, 0, 0, 0, time.UTC)
	attemptStore := runattempt.Open(homePath)
	for _, workID := range []string{"work_pass_a", "work_pass_b", "work_pass_c"} {
		attempt, err := attemptStore.Mint(workID, "test-actor", "test-harness", now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := attemptStore.MarkRunning(attempt.ID, now.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}

	calls := 0
	probe := NewDefaultSweepStaleProbe(homePath)
	probe.Now = func() time.Time { return now.Add(time.Minute) }
	probe.AttemptLivenessThreshold = time.Hour
	probe.ListAttempts = func(home string) ([]runattempt.RunAttempt, error) {
		calls++
		return runattempt.Open(home).List()
	}
	for _, workID := range []string{"work_pass_a", "work_pass_b", "work_pass_c", "work_pass_unseen"} {
		live, err := probe.LiveRunAttempt(workID)
		if err != nil {
			t.Fatal(err)
		}
		if workID != "work_pass_unseen" && !live {
			t.Fatalf("%s live attempt not reported", workID)
		}
		if workID == "work_pass_unseen" && live {
			t.Fatalf("%s reported live with no attempt", workID)
		}
	}
	if calls != 1 {
		t.Fatalf("run-attempt list ran %d times for 4 candidates, want 1 (one pass, one snapshot)", calls)
	}
}

// The snapshot's documented freshness trade, pinned so it cannot drift into
// either extreme. On the un-memoized base this test is RED: the base re-listed
// per candidate, so the attempt minted mid-pass leaked into the same pass. The
// memoized candidate serves the pass-start snapshot (invisible to this pass,
// visible to the next pass's fresh probe). The next-pass leg also guards
// against any process-global cache, which would break re-diagnosis entirely.
func TestDefaultSweepStaleProbeRunAttemptSnapshotIsPassStart(t *testing.T) {
	t.Parallel()

	homePath := t.TempDir()
	now := time.Date(2026, 11, 24, 4, 0, 0, 0, time.UTC)
	attemptStore := runattempt.Open(homePath)
	first, err := attemptStore.Mint("work_snap_first", "test-actor", "test-harness", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := attemptStore.MarkRunning(first.ID, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}

	probe := NewDefaultSweepStaleProbe(homePath)
	probe.Now = func() time.Time { return now.Add(time.Minute) }
	probe.AttemptLivenessThreshold = time.Hour
	if live, err := probe.LiveRunAttempt("work_snap_first"); err != nil || !live {
		t.Fatalf("first work's live attempt not seen by the pass snapshot: live=%v err=%v", live, err)
	}

	// An attempt minted AFTER the pass snapshot was taken, mid-pass.
	late, err := attemptStore.Mint("work_snap_late", "test-actor", "test-harness", now.Add(30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := attemptStore.MarkRunning(late.ID, now.Add(31*time.Second)); err != nil {
		t.Fatal(err)
	}
	latePath := filepath.Join(homePath, "run_attempts", late.ID+".json")
	beforeLate, err := os.ReadFile(latePath)
	if err != nil {
		t.Fatal(err)
	}

	live, err := probe.LiveRunAttempt("work_snap_late")
	if err != nil {
		t.Fatal(err)
	}
	if live {
		t.Fatal("attempt minted after the pass snapshot leaked into this pass; the snapshot must govern the whole pass and the next pass re-diagnoses")
	}
	// The probe is report-only even mid-pass.
	afterLate, err := os.ReadFile(latePath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(beforeLate, afterLate) {
		t.Fatalf("probe mutated a mid-pass-minted RunAttempt:\nbefore=%s\nafter=%s", beforeLate, afterLate)
	}

	// A fresh probe (the next pass) re-diagnoses and sees the late attempt.
	next := NewDefaultSweepStaleProbe(homePath)
	next.Now = func() time.Time { return now.Add(2 * time.Minute) }
	next.AttemptLivenessThreshold = time.Hour
	if live, err := next.LiveRunAttempt("work_snap_late"); err != nil || !live {
		t.Fatalf("next pass did not re-diagnose the late attempt: live=%v err=%v", live, err)
	}
}

// A snapshot list error is sticky and fail-closed for the whole pass: every
// candidate of that pass is excluded, and the broken store is not re-walked
// once per candidate (the exact pathology the memo exists to kill).
func TestSweepStaleProbeListErrorIsStickyFailClosed(t *testing.T) {
	t.Parallel()

	calls := 0
	probe := NewDefaultSweepStaleProbe(t.TempDir())
	probe.ListAttempts = func(home string) ([]runattempt.RunAttempt, error) {
		calls++
		return nil, errors.New("synthetic list failure")
	}
	for i := 0; i < 3; i++ {
		if _, err := probe.LiveRunAttempt("work_fail_closed"); err == nil {
			t.Fatal("snapshot list error was not surfaced (fail-closed violated)")
		}
	}
	if calls != 1 {
		t.Fatalf("failing list ran %d times for 3 candidates, want 1 (sticky per pass)", calls)
	}
}
