package work

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"compound/internal/authority/gitrepository"
	"compound/internal/landlease"
)

var psrStart = time.Date(2026, time.January, 5, 6, 7, 8, 0, time.UTC)

type psrWorld struct {
	t        *testing.T
	s        *Store
	request  PresubmitExecutionRequest
	slotPath string
	backing  string
}

type psrSlotRecord struct {
	Holder                 string `json:"holder"`
	AcquiredAt             string `json:"acquired_at"`
	ExpiresAt              string `json:"expires_at"`
	TerminationRequestedBy string `json:"termination_requested_by"`
}

func psrPresubmitWorld(t *testing.T) *psrWorld {
	t.Helper()
	s, request := nativePresubmitFixture(t)
	backing, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = landlease.MigrateLegacyLayout(s.home, backing, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(s.home)
	if err != nil {
		t.Fatal(err)
	}
	if err = landlease.MigrateProofDomain(backing, []string{canonical}, func() error { return nil }, nil); err != nil {
		t.Fatal(err)
	}
	generation, err := landlease.ProofCoordinationGeneration(s.home)
	if err != nil || generation == "" {
		t.Fatalf("proof domain generation: %q %v", generation, err)
	}
	request.Wait = time.Minute
	slot := filepath.Join(backing, "landlease", "proof", generation, "classes", string(landlease.ProofCapacitySystemFull), "state", "land-lease.json")
	return &psrWorld{t: t, s: s, request: request, slotPath: slot, backing: backing}
}

func (w *psrWorld) slot() (psrSlotRecord, bool) {
	w.t.Helper()
	body, err := os.ReadFile(w.slotPath)
	if errors.Is(err, os.ErrNotExist) {
		return psrSlotRecord{}, false
	}
	if err != nil {
		w.t.Fatal(err)
	}
	var record psrSlotRecord
	if err = json.Unmarshal(body, &record); err != nil {
		w.t.Fatal(err)
	}
	return record, true
}

func (w *psrWorld) slotNames(holder string) bool {
	record, ok := w.slot()
	return ok && holder != "" && record.Holder == holder
}

type psrClock struct {
	mu      sync.Mutex
	start   time.Time
	delay   time.Duration
	reads   int
	pinned  *time.Time
	observe func(time.Time)
}

func (c *psrClock) install(t *testing.T) {
	prior := presubmitLeaseNow
	presubmitLeaseNow = c.now
	t.Cleanup(func() { presubmitLeaseNow = prior })
}

func (c *psrClock) now() time.Time {
	c.mu.Lock()
	c.reads++
	at := c.start
	if c.reads > 1 {
		at = c.start.Add(c.delay)
	}
	if c.pinned != nil {
		at = *c.pinned
	}
	observe := c.observe
	c.mu.Unlock()
	if observe != nil {
		observe(at)
	}
	return at
}

func (c *psrClock) pin(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pinned = &at
}

func psrRealClock(t *testing.T) {
	prior := presubmitLeaseNow
	presubmitLeaseNow = time.Now
	t.Cleanup(func() { presubmitLeaseNow = prior })
}

func (w *psrWorld) successorPresubmit(predicate string) PresubmitExecutionRequest {
	w.t.Helper()
	source, err := gitrepository.CaptureCleanSnapshot(w.request.Repo, "HEAD")
	if err != nil {
		w.t.Fatal(err)
	}
	next := createDifferentialProofWork(w.t, w.s, w.request.Repo, source, source.BaseSHA, w.request.Actor, time.Now().Add(-time.Minute))
	if _, err = w.s.Advance(next.ID, AdvanceInput{To: "running", Actor: w.request.Actor}, time.Now()); err != nil {
		w.t.Fatal(err)
	}
	if _, err = w.s.Advance(next.ID, AdvanceInput{To: "verifying", Actor: w.request.Actor, ArtifactID: "commit:" + source.HeadSHA}, time.Now()); err != nil {
		w.t.Fatal(err)
	}
	request := w.request
	request.WorkID = next.ID
	request.BaseRef = source.BaseSHA
	request.OutPath = filepath.Join(w.t.TempDir(), predicate+".json")
	return request
}

func (w *psrWorld) sameRepositoryFullCheck(stealReason string) error {
	w.t.Helper()
	repo := w.request.Repo
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module compound\n\ngo 1.24\n"), 0o600); err != nil {
		w.t.Fatal(err)
	}
	runProofSourceGit(w.t, repo, "add", "go.mod")
	runProofSourceGit(w.t, repo, "commit", "-m", "full check fixture")
	source, err := gitrepository.CaptureCleanSnapshot(repo, "HEAD")
	if err != nil {
		w.t.Fatal(err)
	}
	profile, err := NewProofResourceProfileWithSource(ProofResourceProfileCanonicalFull, repo, source, []ProofResourceGateProfile{{Name: "fixture", Command: []string{"true"}, ProofRef: "fixture"}})
	if err != nil {
		w.t.Fatal(err)
	}
	if class, err := CanonicalProofCapacityClass(profile); err != nil || class != landlease.ProofCapacitySystemFull {
		w.t.Fatalf("full check fixture is not system_full: %s %v", class, err)
	}
	full := claimedProofWork(w.t, w.s, "full check after a presubmit", proofActorAlpha, time.Now())
	reserved, err := w.s.ReserveProofResource(full.ID, ProofResourceReserveInput{Actor: proofActorAlpha, TTL: time.Minute, Workspace: repo, Command: "compound proof-check", Profile: profile, Steal: stealReason != "", StealReason: stealReason}, time.Now())
	if err != nil {
		return err
	}
	if err = reserved.ExecutionBarrier.Close(); err != nil {
		w.t.Fatal(err)
	}
	done, err := w.s.CompleteProofResource(full.ID, ProofResourceCompleteInput{Actor: proofActorAlpha, ReservationID: reserved.Reservation.ID, FailureReason: "fixture stopped before gates", ProducerExitKnown: true, ProducerExitCode: 1}, time.Now())
	if err != nil || !done.ResourceReleased {
		w.t.Fatalf("admitted full check did not release: %+v %v", done, err)
	}
	return nil
}

func psrPrepareDelays() []time.Duration {
	return []time.Duration{0, presubmitLeaseTTL - time.Second, presubmitLeaseTTL, presubmitLeaseTTL + time.Second, 3 * presubmitLeaseTTL}
}

func TestLaw_ProofSlot_NoRunLeavesTheSlotDead(t *testing.T) {
	for _, delay := range []time.Duration{presubmitLeaseTTL - time.Second, presubmitLeaseTTL, 3 * presubmitLeaseTTL} {
		t.Run(delay.String(), func(t *testing.T) {
			w := psrPresubmitWorld(t)
			clock := &psrClock{start: psrStart, delay: delay}
			clock.install(t)
			first, runErr := w.s.RunPresubmitProducer(context.Background(), w.request, nativePresubmitSuccessfulReport)
			psrRealClock(t)
			if first.Holder == "" || !first.LeasePrepared {
				t.Fatalf("run never reached the slot: %+v %v", first, runErr)
			}
			if record, ok := w.slot(); ok && record.Holder == first.Holder {
				t.Errorf("prepare delay %s: run ended (err=%v) and the slot still names it: holder=%s expires=%s journal prepared=%v quiescent=%v released=%v", delay, runErr, record.Holder, record.ExpiresAt, first.LeasePrepared, first.Quiescent, first.Released)
			}
			_, closeErr := w.s.Close(w.request.WorkID, CloseInput{Outcome: "failed", MoveType: "audit_only", Actor: w.request.Actor, Summary: "presubmit owner gives up"}, time.Now())
			if closeErr == nil && w.slotNames(first.Holder) {
				t.Errorf("prepare delay %s: work close accepted the work while the slot names its presubmit holder", delay)
			}
			if w.slotNames(first.Holder) {
				if _, doorErr := w.s.RecoverPresubmitProducer(w.request.WorkID, w.request.Actor, first.RunAttemptID, "slot recovery"); doorErr != nil || w.slotNames(first.Holder) {
					t.Errorf("prepare delay %s: recovery door left the slot dead: %v", delay, doorErr)
				}
			}
			next := w.successorPresubmit("successor")
			if _, err := w.s.RunPresubmitProducer(context.Background(), next, nativePresubmitSuccessfulReport); err != nil {
				t.Errorf("prepare delay %s: successor presubmit was not admitted: %v", delay, err)
			}
			if err := w.sameRepositoryFullCheck(""); err != nil {
				t.Errorf("prepare delay %s: same-repository full check was not admitted: %v", delay, err)
			}
			if record, ok := w.slot(); ok && strings.HasPrefix(record.Holder, "proof:presubmit:") {
				t.Logf("prepare delay %s: slot still names %s", delay, record.Holder)
			}
		})
	}
}
