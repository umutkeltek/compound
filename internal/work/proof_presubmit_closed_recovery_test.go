package work

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"compound/internal/envelope"
	homepkg "compound/internal/home"
	"compound/internal/landlease"
	"compound/internal/runattempt"
)

const closedRecoveryActor = "closed-holder-recovery-agent"

func expiredFailedPresubmitFixture(t *testing.T, markFailed bool) (*Store, PresubmitExecutionRequest, string, PresubmitExecutionResult) {
	t.Helper()
	s, request := nativePresubmitFixture(t)
	attemptID := lostPresubmitFixture(t, s, request, "pre-child", nil)
	journal, err := s.readPresubmitExecution(attemptID)
	if err != nil {
		t.Fatal(err)
	}
	if !journal.LeasePrepared || journal.Released {
		t.Fatalf("fixture lacks a prepared unreleased holder: %+v", journal)
	}
	if markFailed {
		if _, err = s.runAttempts().CompleteWithReason(attemptID, runattempt.StatusFailed, "presubmit exclusive resource changed or expired; refusing late finalized release", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	s.presubmitRecoveryClock = func() time.Time {
		return time.Now().Add(presubmitLeaseTTL + closedPresubmitHolderQuietPeriod + time.Minute)
	}
	return s, request, attemptID, journal
}

func closeWorkBeforeGuard(t *testing.T, s *Store, workID, state string) {
	t.Helper()
	w, err := s.Get(workID)
	if err != nil {
		t.Fatal(err)
	}
	w.State = state
	if err = s.writeJSON(s.workPath(workID), &w); err != nil {
		t.Fatal(err)
	}
	s.releaseLease(workID)
}

func activeRecoveryWork(t *testing.T, s *Store, actor string) envelope.WorkEnvelope {
	t.Helper()
	w, err := s.Create(CreateInput{Owner: actor, Actor: actor, SuccessPredicate: "stranded presubmit holder is released with audit", Risk: "tier1", Privacy: "private"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if w, err = s.Claim(w.ID, actor, time.Now()); err != nil {
		t.Fatal(err)
	}
	return w
}

func presubmitSlotHolder(t *testing.T, s *Store, journal PresubmitExecutionResult) string {
	t.Helper()
	status, err := landlease.ProofResourceForIdentity(s.home, journal.ProofCoordination).Status(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return status.Holder
}

func readWorkBytes(t *testing.T, s *Store, workID string) string {
	t.Helper()
	body, err := os.ReadFile(s.workPath(workID))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestCloseRefusesWhilePresubmitHolderRemainsThenPassesAfterRecovery(t *testing.T) {
	s, request, attemptID, journal := expiredFailedPresubmitFixture(t, true)
	in := CloseInput{Outcome: "failed", MoveType: "audit_only", Actor: request.Actor, Summary: "presubmit lost its slot lease"}
	_, err := s.Close(request.WorkID, in, time.Now())
	if err == nil || !strings.Contains(err.Error(), PresubmitRecoveryFlag+" "+attemptID) || !strings.Contains(err.Error(), "--work "+request.WorkID) {
		t.Fatalf("close with a stranded presubmit holder must refuse and name its recovery command: %v", err)
	}
	if w, getErr := s.Get(request.WorkID); getErr != nil || w.State != "verifying" {
		t.Fatalf("refused close changed the Work: %+v %v", w, getErr)
	}
	if holder := presubmitSlotHolder(t, s, journal); holder != journal.Holder {
		t.Fatalf("refused close changed the slot: %q", holder)
	}
	result, err := s.RecoverPresubmitProducer(request.WorkID, request.Actor, attemptID, "lease expired under load; producer ended")
	if err != nil || !result.Released {
		t.Fatalf("ordinary recovery: %+v %v", result, err)
	}
	if _, err = s.Close(request.WorkID, in, time.Now()); err != nil {
		t.Fatalf("close after recovery: %v", err)
	}
	if w, getErr := s.Get(request.WorkID); getErr != nil || w.State != "failed" {
		t.Fatalf("close after recovery did not close: %+v %v", w, getErr)
	}
	statuses, err := landlease.ProofResourceStatuses(s.home, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range statuses {
		if row.Status.Holder != "" {
			t.Fatalf("slot not empty after recovery and close: %+v", row)
		}
	}
}

func TestCloseIgnoresForeignPresubmitHolder(t *testing.T) {
	s, _, _, journal := expiredFailedPresubmitFixture(t, true)
	other := activeRecoveryWork(t, s, closedRecoveryActor)
	if _, err := s.Close(other.ID, CloseInput{Outcome: "cancelled", MoveType: "audit_only", Actor: closedRecoveryActor, Summary: "unrelated"}, time.Now()); err != nil {
		t.Fatalf("unrelated close refused: %v", err)
	}
	if holder := presubmitSlotHolder(t, s, journal); holder != journal.Holder {
		t.Fatalf("unrelated close changed the slot: %q", holder)
	}
}

func TestClosedWorkPresubmitHolderRecoveryReleasesWithAudit(t *testing.T) {
	s, request, attemptID, journal := expiredFailedPresubmitFixture(t, true)
	closeWorkBeforeGuard(t, s, request.WorkID, "failed")
	recovery := activeRecoveryWork(t, s, closedRecoveryActor)
	closedBefore := readWorkBytes(t, s, request.WorkID)

	if _, err := s.RecoverPresubmitProducer(request.WorkID, request.Actor, attemptID, "ordinary door"); err == nil || !strings.Contains(err.Error(), "--recovery-work") {
		t.Fatalf("ordinary door must refuse a closed Work and name --recovery-work: %v", err)
	}
	result, err := s.RecoverClosedPresubmitHolder(request.WorkID, recovery.ID, closedRecoveryActor, attemptID, "holder stranded after its Work closed")
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "failed" || !result.Quiescent || !result.Released || result.RecoveryWorkID != recovery.ID {
		t.Fatalf("closed-work recovery is not failed execution-only evidence: %+v", result)
	}
	if holder := presubmitSlotHolder(t, s, journal); holder == journal.Holder {
		t.Fatal("closed-work recovery left the holder")
	}
	if readWorkBytes(t, s, request.WorkID) != closedBefore {
		t.Fatal("closed-work recovery changed the closed Work")
	}
	attempt, err := s.runAttempts().Get(attemptID)
	if err != nil || attempt.Status != runattempt.StatusFailed {
		t.Fatalf("closed attempt changed: %+v %v", attempt, err)
	}
	audit, err := s.Get(recovery.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(audit.ArtifactIDs, result.ArtifactRef) || selectedLastAction(audit) != result.RecoveryActionIntentID || audit.PolicyDecisionID != result.RecoveryPolicyDecisionID {
		t.Fatalf("recovery Work lacks the audit record: %+v result=%+v", audit, result)
	}
	var action envelope.ActionIntent
	if err = s.readEventJSON(result.RecoveryActionIntentID, &action); err != nil {
		t.Fatal(err)
	}
	if action.Action != "recover_noncertifying_presubmit_execution" || action.Capability != "proof.resource" || action.Actor != closedRecoveryActor || action.Target.ID != recovery.ID || !strings.Contains(action.Preview, request.WorkID) {
		t.Fatalf("audit action differs from ordinary recovery: %+v", action)
	}
	recorded, err := s.readPresubmitExecution(attemptID)
	if err != nil || recorded.Released {
		t.Fatalf("terminal attempt journal should stay as the producer left it: %+v %v", recorded, err)
	}
}

func TestClosedWorkPresubmitHolderRecoveryRefusals(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		want  string
		setup func(t *testing.T, s *Store, request PresubmitExecutionRequest, attemptID string) (workID, recoveryID, actor string)
	}{
		{"work still verifying", "failed or cancelled", func(t *testing.T, s *Store, r PresubmitExecutionRequest, _ string) (string, string, string) {
			return r.WorkID, activeRecoveryWork(t, s, closedRecoveryActor).ID, closedRecoveryActor
		}},
		{"work completed", "failed or cancelled", func(t *testing.T, s *Store, r PresubmitExecutionRequest, _ string) (string, string, string) {
			closeWorkBeforeGuard(t, s, r.WorkID, "completed")
			return r.WorkID, activeRecoveryWork(t, s, closedRecoveryActor).ID, closedRecoveryActor
		}},
		{"lease not expired", "lease to have expired", func(t *testing.T, s *Store, r PresubmitExecutionRequest, _ string) (string, string, string) {
			closeWorkBeforeGuard(t, s, r.WorkID, "failed")
			s.presubmitRecoveryClock = time.Now
			return r.WorkID, activeRecoveryWork(t, s, closedRecoveryActor).ID, closedRecoveryActor
		}},
		{"different job", "exact terminal", func(t *testing.T, s *Store, r PresubmitExecutionRequest, _ string) (string, string, string) {
			closeWorkBeforeGuard(t, s, r.WorkID, "failed")
			other := activeRecoveryWork(t, s, "other-owner")
			closeWorkBeforeGuard(t, s, other.ID, "failed")
			return other.ID, activeRecoveryWork(t, s, closedRecoveryActor).ID, closedRecoveryActor
		}},
		{"closed work still claimed by another", "still carries a claim", func(t *testing.T, s *Store, r PresubmitExecutionRequest, _ string) (string, string, string) {
			closeWorkBeforeGuard(t, s, r.WorkID, "failed")
			if err := s.WriteResidualLeaseForTerminalWork(r.WorkID, "residual-claimant", time.Now()); err != nil {
				t.Fatal(err)
			}
			return r.WorkID, activeRecoveryWork(t, s, closedRecoveryActor).ID, closedRecoveryActor
		}},
		{"recovery work not held by caller", "requires work lease held by", func(t *testing.T, s *Store, r PresubmitExecutionRequest, _ string) (string, string, string) {
			closeWorkBeforeGuard(t, s, r.WorkID, "failed")
			return r.WorkID, activeRecoveryWork(t, s, "someone-else").ID, closedRecoveryActor
		}},
		{"recovery work closed", "must be active", func(t *testing.T, s *Store, r PresubmitExecutionRequest, _ string) (string, string, string) {
			closeWorkBeforeGuard(t, s, r.WorkID, "failed")
			recovery := activeRecoveryWork(t, s, closedRecoveryActor)
			closeWorkBeforeGuard(t, s, recovery.ID, "cancelled")
			return r.WorkID, recovery.ID, closedRecoveryActor
		}},
		{"recovery work is the closed work", "must differ", func(t *testing.T, s *Store, r PresubmitExecutionRequest, _ string) (string, string, string) {
			closeWorkBeforeGuard(t, s, r.WorkID, "failed")
			return r.WorkID, r.WorkID, closedRecoveryActor
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, request, attemptID, journal := expiredFailedPresubmitFixture(t, true)
			workID, recoveryID, actor := tc.setup(t, s, request, attemptID)
			assertClosedRecoveryRefused(t, s, journal, workID, recoveryID, actor, attemptID, tc.want)
		})
	}
	t.Run("attempt not terminal", func(t *testing.T) {
		s, request, attemptID, journal := expiredFailedPresubmitFixture(t, false)
		closeWorkBeforeGuard(t, s, request.WorkID, "failed")
		recovery := activeRecoveryWork(t, s, closedRecoveryActor)
		assertClosedRecoveryRefused(t, s, journal, request.WorkID, recovery.ID, closedRecoveryActor, attemptID, "exact terminal")
	})
}

func assertClosedRecoveryRefused(t *testing.T, s *Store, journal PresubmitExecutionResult, workID, recoveryID, actor, attemptID, want string) {
	t.Helper()
	closedBefore := readWorkBytes(t, s, journal.WorkID)
	recoveryBefore := readWorkBytes(t, s, recoveryID)
	result, err := s.RecoverClosedPresubmitHolder(workID, recoveryID, actor, attemptID, "must refuse")
	if err == nil || result.Released || !strings.Contains(err.Error(), want) {
		t.Fatalf("want refusal containing %q, got result=%+v err=%v", want, result, err)
	}
	if holder := presubmitSlotHolder(t, s, journal); holder != journal.Holder {
		t.Fatalf("refusal changed the slot: %q", holder)
	}
	if readWorkBytes(t, s, journal.WorkID) != closedBefore || readWorkBytes(t, s, recoveryID) != recoveryBefore {
		t.Fatal("refusal changed a Work record")
	}
}

func TestClosedWorkPresubmitHolderRecoveryRefusesLiveBarrier(t *testing.T) {
	s, request, attemptID, journal := expiredFailedPresubmitFixture(t, true)
	closeWorkBeforeGuard(t, s, request.WorkID, "failed")
	recovery := activeRecoveryWork(t, s, closedRecoveryActor)
	var locks []*os.File
	err := filepath.WalkDir(s.home, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() || filepath.Base(filepath.Dir(path)) != "land-lease-execution" || !strings.HasSuffix(path, ".lock") {
			return walkErr
		}
		file, openErr := os.OpenFile(path, os.O_RDWR, 0)
		if openErr != nil {
			return openErr
		}
		if lockErr := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); lockErr != nil {
			file.Close()
			return lockErr
		}
		locks = append(locks, file)
		return nil
	})
	if err != nil || len(locks) == 0 {
		t.Fatalf("fixture found no execution barrier to hold: %v", err)
	}
	assertClosedRecoveryRefused(t, s, journal, request.WorkID, recovery.ID, closedRecoveryActor, attemptID, "barrier remains live")
	for _, file := range locks {
		_ = file.Close()
	}
	if result, err := s.RecoverClosedPresubmitHolder(request.WorkID, recovery.ID, closedRecoveryActor, attemptID, "barrier released"); err != nil || !result.Released {
		t.Fatalf("recovery after the barrier cleared: %+v %v", result, err)
	}
}

func TestClosedWorkPresubmitHolderRecoveryRefusesPendingRemoteFence(t *testing.T) {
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
	if err = landlease.MigrateProofDomain(backing, []string{canonical}, func() error { return nil }, nil, landlease.ProofDomainFencedV3); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("synthetic remote request"))
	result, err := s.RunPresubmitProducer(context.Background(), request, func(ctx context.Context, _ PresubmitExecutionRequest) (ProofCheckReport, error) {
		rt := ctx.Value(nativePresubmitRuntimeKey{}).(*presubmitRuntime)
		if prepErr := rt.resource.PrepareRemoteExecution(rt.out.Holder, landlease.RemoteExecutionRequest{ID: "synthetic-remote", Digest: hex.EncodeToString(digest[:])}, func() error { return nil }); prepErr != nil {
			t.Fatalf("fixture remote fence: %v", prepErr)
		}
		return ProofCheckReport{}, errors.New("synthetic transport lost after remote start")
	})
	if err == nil || result.Released || !result.LeasePrepared {
		t.Fatalf("fixture producer released despite a pending remote fence: %+v %v", result, err)
	}
	journal, err := s.readPresubmitExecution(result.RunAttemptID)
	if err != nil {
		t.Fatal(err)
	}
	if attempt, getErr := s.runAttempts().Get(result.RunAttemptID); getErr != nil || !runattempt.IsTerminal(attempt.Status) {
		t.Fatalf("fixture attempt not terminal: %+v %v", attempt, getErr)
	}
	s.presubmitRecoveryClock = func() time.Time {
		return time.Now().Add(presubmitLeaseTTL + closedPresubmitHolderQuietPeriod + time.Minute)
	}
	closeWorkBeforeGuard(t, s, request.WorkID, "failed")
	recovery := activeRecoveryWork(t, s, closedRecoveryActor)
	assertClosedRecoveryRefused(t, s, journal, request.WorkID, recovery.ID, closedRecoveryActor, result.RunAttemptID, "barrier remains live")
}

func TestCanonicalAdmissionNamesPresubmitHolderRecovery(t *testing.T) {
	s := newStore(t)
	holder := "proof:presubmit:ratt_20261202T012318Z_1011926b:work_example_presubmit:claude_code:example-lane"
	_, err := s.proofRecoveryOldestNonterminal(holder)
	if err == nil {
		t.Fatal("presubmit predecessor must still block canonical admission")
	}
	for _, want := range []string{"noncertifying presubmit holder", PresubmitRecoveryFlag + " ratt_20261202T012318Z_1011926b", "--work work_example_presubmit", `--actor "claude_code:example-lane"`, "--recovery-work"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("admission message lacks %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "is invalid") {
		t.Fatalf("presubmit holder still called invalid: %v", err)
	}
	if _, err = s.proofRecoveryOldestNonterminal("proof:unknown-shape"); err == nil || !strings.Contains(err.Error(), "is invalid") {
		t.Fatalf("unknown holder shape must stay invalid: %v", err)
	}
	if _, _, _, ok := parsePresubmitHolder("proof:presubmit:not-a-run:work_x:actor"); ok {
		t.Fatal("malformed presubmit holder parsed")
	}
}

func markPresubmitAttemptFailed(t *testing.T, s *Store, attemptID string) {
	t.Helper()
	if _, err := s.runAttempts().CompleteWithReason(attemptID, runattempt.StatusFailed, "presubmit exclusive resource changed or expired", time.Now()); err != nil {
		t.Fatal(err)
	}
}

func replacePresubmitJournal(t *testing.T, s *Store, attemptID string, mutate func(*PresubmitExecutionResult)) {
	t.Helper()
	journal, err := s.readPresubmitExecution(attemptID)
	if err != nil {
		t.Fatal(err)
	}
	mutate(&journal)
	body, err := json.Marshal(journal)
	if err != nil {
		t.Fatal(err)
	}
	artifacts, err := homepkg.NewArtifactStore(s.home)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := artifacts.PutPrivate(body)
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := s.runAttempts().Get(attemptID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.runAttempts().SetProofRefs(attemptID, append(attempt.ProofRefs, presubmitExecutionRefPrefix+ref)); err != nil {
		t.Fatal(err)
	}
}

func presubmitHolderExpiry(t *testing.T, s *Store, journal PresubmitExecutionResult) time.Time {
	t.Helper()
	status, err := landlease.ProofResourceForIdentity(s.home, journal.ProofCoordination).Status(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	expiresAt, err := time.Parse(time.RFC3339Nano, status.ExpiresAt)
	if err != nil {
		t.Fatal(err)
	}
	return expiresAt
}

const closeGuardHelperEnv = "COMPOUND_SYNTHETIC_CLOSE_GUARD_HELPER"

type closeGuardHelperInput struct {
	Mode         string
	Home         string
	Holder       string
	LockPath     string
	Coordination *landlease.ProofCoordinationIdentity
}

func TestCloseGuardLockHolderHelper(t *testing.T) {
	raw := os.Getenv(closeGuardHelperEnv)
	if raw == "" {
		return
	}
	var input closeGuardHelperInput
	if err := json.Unmarshal([]byte(raw), &input); err != nil {
		os.Exit(2)
	}
	stdin := bufio.NewReader(os.Stdin)
	switch input.Mode {
	case "hold-lock":
		file, err := os.OpenFile(input.LockPath, os.O_RDWR, 0)
		if err != nil || syscall.Flock(int(file.Fd()), syscall.LOCK_EX) != nil {
			os.Exit(3)
		}
		fmt.Println("locked")
		_, _ = io.Copy(io.Discard, stdin)
		os.Exit(0)
	case "release-finalizer":
		s, err := Open(input.Home)
		if err != nil {
			os.Exit(4)
		}
		resource := landlease.ProofResourceForIdentity(s.home, input.Coordination)
		_, err = resource.ReleaseAfter(input.Holder, time.Now(), func() error {
			fmt.Println("inside")
			if _, readErr := stdin.ReadString('\n'); readErr != nil {
				return readErr
			}
			return s.withLifecycleMutation(func() error { return nil })
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(5)
		}
		os.Exit(0)
	}
	os.Exit(6)
}

type closeGuardHelper struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stderr *bytes.Buffer
	done   chan error
}

func startCloseGuardHelper(t *testing.T, input closeGuardHelperInput, ready string) *closeGuardHelper {
	t.Helper()
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCloseGuardLockHolderHelper$", "-test.timeout=60s")
	cmd.Env = append(os.Environ(), closeGuardHelperEnv+"="+string(body))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	helper := &closeGuardHelper{cmd: cmd, stdin: stdin, stderr: &bytes.Buffer{}, done: make(chan error, 1)}
	cmd.Stderr = helper.stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
	})
	seen := make(chan bool, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		found := false
		for scanner.Scan() {
			if !found && scanner.Text() == ready {
				found = true
				seen <- true
			}
		}
		if !found {
			seen <- false
		}
		helper.done <- cmd.Wait()
	}()
	select {
	case ok := <-seen:
		if !ok {
			t.Fatalf("lock helper ended before %q: %s", ready, helper.stderr.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("lock helper never reached %q", ready)
	}
	return helper
}

func legacySlotLockPath(t *testing.T, s *Store) string {
	t.Helper()
	path := filepath.Join(s.home, "lock", "land-lease.lock")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("legacy proof slot lock missing: %v", err)
	}
	return path
}

func TestCloseGuardAndReleaseFinalizerInAnotherProcessBothFinish(t *testing.T) {
	s, request, _, journal := expiredFailedPresubmitFixture(t, true)
	helper := startCloseGuardHelper(t, closeGuardHelperInput{Mode: "release-finalizer", Home: s.home, Holder: journal.Holder, Coordination: journal.ProofCoordination}, "inside")
	var once sync.Once
	closeGuardSlotReadStarted = func() { once.Do(func() { _, _ = io.WriteString(helper.stdin, "go\n") }) }
	t.Cleanup(func() { closeGuardSlotReadStarted = nil })
	closeDone := make(chan error, 1)
	go func() {
		_, err := s.Close(request.WorkID, CloseInput{Outcome: "failed", MoveType: "audit_only", Actor: request.Actor, Summary: "close during release"}, time.Now())
		closeDone <- err
	}()
	var closeErr, releaseErr error
	timeout := time.After(30 * time.Second)
	for pending := 2; pending > 0; pending-- {
		select {
		case closeErr = <-closeDone:
		case releaseErr = <-helper.done:
		case <-timeout:
			t.Fatal("close and a release finalizer in another process waited on each other's locks")
		}
	}
	if closeErr == nil || !strings.Contains(closeErr.Error(), "busy") {
		t.Fatalf("close under a slot lock held by another process must refuse as busy and retryable: %v", closeErr)
	}
	if releaseErr != nil {
		t.Fatalf("release finalizer process: %v %s", releaseErr, helper.stderr.String())
	}
	if holder := presubmitSlotHolder(t, s, journal); holder != "" {
		t.Fatalf("release did not finish: %q", holder)
	}
}

func TestCloseGuardBusySlotUsesRunAttemptIndex(t *testing.T) {
	t.Parallel()
	s, request, attemptID, _ := expiredFailedPresubmitFixture(t, true)
	w, err := s.Get(request.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	w.RunAttemptIDs = slices.DeleteFunc(w.RunAttemptIDs, func(id string) bool { return id == attemptID })
	if err = s.writeJSON(s.workPath(w.ID), &w); err != nil {
		t.Fatal(err)
	}
	other := activeRecoveryWork(t, s, closedRecoveryActor)
	helper := startCloseGuardHelper(t, closeGuardHelperInput{Mode: "hold-lock", LockPath: legacySlotLockPath(t, s)}, "locked")
	_, err = s.Close(request.WorkID, CloseInput{Outcome: "failed", MoveType: "audit_only", Actor: request.Actor, Summary: "busy slot, unlinked presubmit attempt"}, time.Now())
	if err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("busy slot with a presubmit attempt only in the run-attempt index must refuse: %v", err)
	}
	if _, err = s.Close(other.ID, CloseInput{Outcome: "cancelled", MoveType: "audit_only", Actor: closedRecoveryActor, Summary: "never ran a presubmit"}, time.Now()); err != nil {
		t.Fatalf("work with no presubmit attempt anywhere must close while the slot is busy: %v", err)
	}
	_ = helper.stdin.Close()
	select {
	case <-helper.done:
	case <-time.After(30 * time.Second):
		t.Fatal("lock helper did not exit")
	}
}

func TestCloseGuardMatchesSlotHolderNotLinkedAttempts(t *testing.T) {
	s, request, attemptID, _ := expiredFailedPresubmitFixture(t, true)
	w, err := s.Get(request.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	w.RunAttemptIDs = slices.DeleteFunc(w.RunAttemptIDs, func(id string) bool { return id == attemptID })
	if err = s.writeJSON(s.workPath(w.ID), &w); err != nil {
		t.Fatal(err)
	}
	_, err = s.Close(request.WorkID, CloseInput{Outcome: "failed", MoveType: "audit_only", Actor: request.Actor, Summary: "unlinked presubmit attempt"}, time.Now())
	if err == nil || !strings.Contains(err.Error(), PresubmitRecoveryFlag+" "+attemptID) {
		t.Fatalf("holder of an unlinked attempt must still refuse close: %v", err)
	}
}

func TestCloseGuardSlotReadFailure(t *testing.T) {
	s, request, _, _ := expiredFailedPresubmitFixture(t, true)
	removed := 0
	err := filepath.WalkDir(s.home, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() || !strings.HasSuffix(path, filepath.Join("lock", "land-lease.lock")) {
			return walkErr
		}
		if _, statErr := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(path)), "state", "land-lease.json")); statErr != nil {
			return nil
		}
		removed++
		return os.Remove(path)
	})
	if err != nil || removed == 0 {
		t.Fatalf("fixture could not break the slot read: removed=%d err=%v", removed, err)
	}
	_, err = s.Close(request.WorkID, CloseInput{Outcome: "failed", MoveType: "audit_only", Actor: request.Actor, Summary: "slot unreadable"}, time.Now())
	if err == nil || !strings.Contains(err.Error(), "read proof slots") {
		t.Fatalf("presubmit work must not close while its slot cannot be read: %v", err)
	}
	other := activeRecoveryWork(t, s, closedRecoveryActor)
	if _, err = s.Close(other.ID, CloseInput{Outcome: "cancelled", MoveType: "audit_only", Actor: closedRecoveryActor, Summary: "never ran a presubmit"}, time.Now()); err != nil {
		t.Fatalf("work that never ran a presubmit must still close: %v", err)
	}
}

func TestCloseAndClosedRecoveryRefuseHolderNeedingManualRecovery(t *testing.T) {
	cases := []struct {
		name, recoveryWant string
		mutate             func(*PresubmitExecutionResult)
	}{
		{"containment uncertain", "containment uncertainty", func(j *PresubmitExecutionResult) { j.ContainmentUncertain = true }},
		{"unregistered launch", "unregistered or ambiguous", func(j *PresubmitExecutionResult) {
			j.Checkpoints = append(j.Checkpoints,
				PresubmitCheckpoint{CommandSequence: 1, Gate: "gate-a", Status: "started", At: time.Now()},
				PresubmitCheckpoint{CommandSequence: 2, Gate: "gate-b", Status: "started", At: time.Now()})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, request, attemptID, journal := expiredFailedPresubmitFixture(t, false)
			replacePresubmitJournal(t, s, attemptID, tc.mutate)
			markPresubmitAttemptFailed(t, s, attemptID)
			_, err := s.Close(request.WorkID, CloseInput{Outcome: "failed", MoveType: "audit_only", Actor: request.Actor, Summary: "needs manual recovery"}, time.Now())
			if err == nil || !strings.Contains(err.Error(), "manual recovery") || strings.Contains(err.Error(), PresubmitRecoveryFlag) {
				t.Fatalf("close must say plainly that no recovery command can release this holder: %v", err)
			}
			closeWorkBeforeGuard(t, s, request.WorkID, "failed")
			recovery := activeRecoveryWork(t, s, closedRecoveryActor)
			assertClosedRecoveryRefused(t, s, journal, request.WorkID, recovery.ID, closedRecoveryActor, attemptID, tc.recoveryWant)
		})
	}
}

func TestClosedWorkRecoveryWaitsForQuietPeriodAfterExpiry(t *testing.T) {
	s, request, attemptID, journal := expiredFailedPresubmitFixture(t, true)
	expiresAt := presubmitHolderExpiry(t, s, journal)
	closeWorkBeforeGuard(t, s, request.WorkID, "failed")
	recovery := activeRecoveryWork(t, s, closedRecoveryActor)
	s.presubmitRecoveryClock = func() time.Time { return expiresAt.Add(closedPresubmitHolderQuietPeriod - time.Second) }
	assertClosedRecoveryRefused(t, s, journal, request.WorkID, recovery.ID, closedRecoveryActor, attemptID, "waits until the holder lease has been expired")
	s.presubmitRecoveryClock = func() time.Time { return expiresAt.Add(closedPresubmitHolderQuietPeriod) }
	if result, err := s.RecoverClosedPresubmitHolder(request.WorkID, recovery.ID, closedRecoveryActor, attemptID, "quiet period over"); err != nil || !result.Released {
		t.Fatalf("recovery at the end of the quiet period: %+v %v", result, err)
	}
}

func TestClosedWorkRecoveryByAttemptActorRespectsClaims(t *testing.T) {
	t.Run("claim held by another refuses", func(t *testing.T) {
		s, request, attemptID, journal := expiredFailedPresubmitFixture(t, true)
		closeWorkBeforeGuard(t, s, request.WorkID, "failed")
		if err := s.WriteResidualLeaseForTerminalWork(request.WorkID, "residual-claimant", time.Now()); err != nil {
			t.Fatal(err)
		}
		recovery := activeRecoveryWork(t, s, request.Actor)
		assertClosedRecoveryRefused(t, s, journal, request.WorkID, recovery.ID, request.Actor, attemptID, "still carries a claim")
	})
	t.Run("own claim passes", func(t *testing.T) {
		s, request, attemptID, _ := expiredFailedPresubmitFixture(t, true)
		closeWorkBeforeGuard(t, s, request.WorkID, "failed")
		if err := s.WriteResidualLeaseForTerminalWork(request.WorkID, request.Actor, time.Now()); err != nil {
			t.Fatal(err)
		}
		recovery := activeRecoveryWork(t, s, request.Actor)
		if result, err := s.RecoverClosedPresubmitHolder(request.WorkID, recovery.ID, request.Actor, attemptID, "own residual claim"); err != nil || !result.Released {
			t.Fatalf("attempt actor holding the residual claim: %+v %v", result, err)
		}
	})
}
