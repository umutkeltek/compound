package work

import (
	"testing"
	"time"

	"compound/internal/runattempt"
)

func TestRetryLineageCountsCommittedVerifiedFastProofAsExecuted(t *testing.T) {
	t.Parallel()
	fixture := newSourceBoundProofCompletionFixture(t, fixedNow)
	completed, err := fixture.store.CompleteProofResource(fixture.item.ID, ProofResourceCompleteInput{
		Actor:             proofActorAlpha,
		ReservationID:     fixture.reserved.Reservation.ID,
		ReportArtifactRef: fixture.reportRef,
		ProducerExitKnown: true,
		ProducerExitCode:  0,
	}, fixedNow.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := fixture.store.runAttempts().Get(completed.Result.RunAttemptID)
	if err != nil {
		t.Fatal(err)
	}
	if attempt.Status != runattempt.StatusSucceeded || runAttemptHasExecuted(attempt) {
		t.Fatalf("fixture must model a verified proof that finished before its first heartbeat: %+v", attempt)
	}
	w, err := fixture.store.Get(fixture.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	executed := fixture.store.retryLineageExecuted(w)
	if !executed(attempt) {
		t.Fatal("committed verified proof RunAttempt must count as executed for retry lineage")
	}

	failed := runattempt.RunAttempt{ID: "ratt_20261212T000000Z_aaaaaaaa", Status: runattempt.StatusFailed, CreatedAt: attempt.CreatedAt.Add(-time.Minute)}
	retry := attempt
	retry.PredecessorID = failed.ID
	ids := []string{failed.ID, retry.ID}
	attempts := map[string]runattempt.RunAttempt{failed.ID: failed, retry.ID: retry}
	heartbeatOnly, err := buildAttachedRunAttemptHistory(ids, attempts, nil)
	if err != nil || heartbeatOnly.SuccessfulRetryPredecessors[failed.ID] {
		t.Fatalf("heartbeat-only lineage = %+v %v, want the fast proof not counted", heartbeatOnly, err)
	}
	verified, err := buildAttachedRunAttemptHistory(ids, attempts, executed)
	if err != nil || !verified.SuccessfulRetryPredecessors[failed.ID] {
		t.Fatalf("verified lineage = %+v %v, want the failed predecessor superseded", verified, err)
	}

	forged, err := fixture.store.runAttempts().Mint(w.ID, proofActorAlpha, proofResourceHarness, fixedNow.Add(4*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.store.runAttempts().SetOrigin(forged.ID, runattempt.OriginHarnessExecution); err != nil {
		t.Fatal(err)
	}
	forged, err = fixture.store.runAttempts().Complete(forged.ID, runattempt.StatusSucceeded, fixedNow.Add(5*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if executed(forged) {
		t.Fatal("a proof-shaped succeeded attempt without a committed finalizer must not count as executed")
	}
}
