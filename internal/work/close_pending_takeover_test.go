package work

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/landlease"
	"compound/internal/runattempt"
)

type takeoverProbe struct {
	run, delegate, land bool
	err                 error
}

func (p takeoverProbe) LiveRunAttempt(string) (bool, error) { return p.run, p.err }
func (p takeoverProbe) LiveDelegate(string) (bool, error)   { return p.delegate, p.err }
func (p takeoverProbe) LeaseHeld(string) (bool, error)      { return p.land, p.err }

func freezeAbandonedSchedulerClose(t *testing.T, s *Store, owner string, sweepClaim bool) (string, string, CloseInput, time.Time) {
	t.Helper()
	workID, attempts := closeTerminalizeWork(t, s, owner, fixedNow)
	if len(attempts) != 1 {
		t.Fatalf("setup attempts = %v, want one claim reservation", attempts)
	}
	input := CloseInput{Outcome: "completed", MoveType: "audit_only", Actor: "codex", Summary: "scheduled tick finished", ProofRefs: []string{"ver_" + workID}}
	closeAt := fixedNow.Add(5 * time.Minute)
	previous := prepareRunAttemptTerminalization
	t.Cleanup(func() { prepareRunAttemptTerminalization = previous })
	prepareRunAttemptTerminalization = func(*runattempt.Store, string, runattempt.TerminalizationIntent) (runattempt.RunAttempt, error) {
		panic("scheduler process killed mid-close")
	}
	crashed := false
	func() {
		defer func() { crashed = recover() != nil }()
		_, _ = s.Close(workID, input, closeAt)
	}()
	prepareRunAttemptTerminalization = previous
	if !crashed {
		t.Fatal("close did not reach the injected crash")
	}
	if _, present, err := s.loadClosePending(workID); err != nil || !present {
		t.Fatalf("frozen close frame present=%v err=%v", present, err)
	}
	if sweepClaim {
		report, err := runattempt.Open(s.home).SweepStale(30*time.Minute, closeAt.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if report.AutoClosed != 1 {
			t.Fatalf("sweep report = %+v, want the claim reservation abandoned", report)
		}
	}
	return workID, attempts[0], input, closeAt
}

func takeoverRecords(t *testing.T, s *Store, workID string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(s.home, "work", "close-pending-takeovers", workID, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func TestCloseTakeoverFinishesFrozenCloseWhoseHolderIsGone(t *testing.T) {
	s := newStore(t)
	workID, attemptID, _, closeAt := freezeAbandonedSchedulerClose(t, s, "takeover-finish", false)
	frameBefore, err := os.ReadFile(s.closePendingPath(workID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Close(workID, CloseInput{Outcome: "completed", MoveType: "audit_only", Actor: "claude_code:c486", Steal: true, StealReason: "holder gone"}, closeAt.Add(48*time.Hour)); err == nil || !strings.Contains(err.Error(), "differs from frozen input") {
		t.Fatalf("ordinary steal close error = %v, want the frozen-input refusal", err)
	}

	later := closeAt.Add(48 * time.Hour)
	in := ClosePendingTakeoverInput{Actor: "claude_code:c486", Reason: "scheduler died mid-close; its run succeeded", Probe: takeoverProbe{}}
	plan, err := s.TakeOverClosePending(workID, in, later)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if plan.Mode != ClosePendingTakeoverFinish || plan.FrozenActor != "codex" || len(plan.Drifted) != 0 {
		t.Fatalf("dry run plan = %+v, want finish of the codex close", plan)
	}
	if got := takeoverRecords(t, s, workID); len(got) != 0 {
		t.Fatalf("dry run wrote records %v", got)
	}

	in.Apply, in.FrameSHA256, in.Mode = true, plan.FrameSHA256, plan.Mode
	result, err := s.TakeOverClosePending(workID, in, later)
	if err != nil {
		t.Fatalf("takeover finish: %v", err)
	}
	if !result.Applied || result.FinalState != "completed" {
		t.Fatalf("takeover result = %+v, want applied completed", result)
	}
	closed, err := s.Get(workID)
	if err != nil {
		t.Fatal(err)
	}
	if closed.State != "completed" {
		t.Fatalf("work state = %q, want completed", closed.State)
	}
	if _, err := os.Stat(s.closePendingPath(workID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("frozen close frame after finish: %v", err)
	}
	if _, err := os.Stat(s.leasePath(workID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lease after finish: %v", err)
	}
	attempt, err := runattempt.Open(s.home).Get(attemptID)
	if err != nil {
		t.Fatal(err)
	}
	if attempt.Status != runattempt.StatusSucceeded {
		t.Fatalf("claim attempt status = %q, want succeeded", attempt.Status)
	}
	records := takeoverRecords(t, s, workID)
	if len(records) != 2 {
		t.Fatalf("takeover records = %v, want the record and its result", records)
	}
	if archives, _ := filepath.Glob(filepath.Join(s.home, "work", "close-pending-takeovers", workID, "*.close-pending")); len(archives) != 1 {
		t.Fatalf("frame archives = %v, want one", archives)
	}
	body, err := os.ReadFile(result.RecordPath)
	if err != nil {
		t.Fatal(err)
	}
	var record ClosePendingTakeover
	if err := json.Unmarshal(body, &record); err != nil {
		t.Fatal(err)
	}
	archived, err := os.ReadFile(record.FrameArchivePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(archived, frameBefore) || record.Actor != in.Actor || record.Reason != in.Reason || record.PolicyDecisionID == "" {
		t.Fatalf("takeover record does not keep the frame, who and why: %+v", record)
	}
	_, events, err := s.Show(workID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range events {
		if event.By == in.Actor && strings.Contains(event.Note, "close takeover (finish)") && strings.Contains(event.Note, in.Reason) {
			found = len(event.Attached) == 2 && event.Attached[0] == record.ActionIntentID && event.Attached[1] == record.PolicyDecisionID
		}
	}
	if !found {
		t.Fatalf("work log lacks the takeover event with its intent and decision: %+v", events)
	}
	if events[len(events)-1].To != "completed" {
		t.Fatalf("last event = %+v, want the frozen completed close", events[len(events)-1])
	}
}

func TestCloseTakeoverHandsOverFrozenCloseWhoseAttemptWasSwept(t *testing.T) {
	s := newStore(t)
	workID, _, input, closeAt := freezeAbandonedSchedulerClose(t, s, "takeover-handover", true)
	frameBefore, err := os.ReadFile(s.closePendingPath(workID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Close(workID, input, closeAt.Add(2*time.Hour)); err == nil || !strings.Contains(err.Error(), "recovery_required") {
		t.Fatalf("exact holder retry error = %v, want recovery_required", err)
	}
	if _, err := os.Stat(s.closePendingPath(workID)); err != nil {
		t.Fatalf("frame after failed exact retry: %v", err)
	}

	later := closeAt.Add(72 * time.Hour)
	in := ClosePendingTakeoverInput{Actor: "claude_code:c486", Reason: "sweep abandoned the frozen claim reservation", Probe: takeoverProbe{}}
	plan, err := s.TakeOverClosePending(workID, in, later)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if plan.Mode != ClosePendingTakeoverHandover || len(plan.Drifted) != 1 || !strings.Contains(plan.Drifted[0], "abandoned") {
		t.Fatalf("dry run plan = %+v, want handover for the swept attempt", plan)
	}
	in.Apply, in.FrameSHA256, in.Mode = true, plan.FrameSHA256, plan.Mode
	result, err := s.TakeOverClosePending(workID, in, later)
	if err != nil {
		t.Fatalf("takeover handover: %v", err)
	}
	if !result.Applied || result.FinalState != "verifying" {
		t.Fatalf("handover result = %+v", result)
	}
	if _, err := os.Stat(s.closePendingPath(workID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("frame after handover: %v", err)
	}
	moved, _ := filepath.Glob(filepath.Join(s.home, "work", "close-pending-takeovers", workID, "*.handed-over"))
	if len(moved) != 1 {
		t.Fatalf("handed-over frames = %v, want one", moved)
	}
	if movedBytes, err := os.ReadFile(moved[0]); err != nil || !bytes.Equal(movedBytes, frameBefore) {
		t.Fatalf("handed-over frame differs from the frozen frame: %v", err)
	}
	var record ClosePendingTakeover
	body, err := os.ReadFile(result.RecordPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &record); err != nil {
		t.Fatal(err)
	}
	archived, err := os.ReadFile(record.FrameArchivePath)
	if err != nil || !bytes.Equal(archived, frameBefore) {
		t.Fatalf("handover record does not archive the whole frame: %v", err)
	}

	closed, err := s.Close(workID, CloseInput{
		Outcome: "completed", MoveType: "audit_only", Actor: "claude_code:c486", Summary: "scheduled tick finished",
		ProofRefs: []string{"ver_" + workID}, Steal: true, StealReason: "holder codex gone; frozen close handed over",
	}, later.Add(time.Minute))
	if err != nil {
		t.Fatalf("ordinary close after handover: %v", err)
	}
	if closed.Work.State != "completed" {
		t.Fatalf("state after handover close = %q", closed.Work.State)
	}
}

func TestCloseTakeoverProtectsFreshOrLiveFrozenClose(t *testing.T) {
	for _, tc := range []struct {
		name      string
		age       time.Duration
		probe     takeoverProbe
		lease     bool
		heartbeat bool
		want      string
	}{
		{name: "fresh", age: 10 * time.Minute, want: "under the"},
		{name: "live_attempt", age: 72 * time.Hour, probe: takeoverProbe{run: true}, want: "may be live"},
		{name: "live_delegate", age: 72 * time.Hour, probe: takeoverProbe{delegate: true}, want: "may be live"},
		{name: "probe_error", age: 72 * time.Hour, probe: takeoverProbe{err: errors.New("tmux unreadable")}, want: "cannot prove"},
		{name: "lease_renewed", age: 72 * time.Hour, lease: true, want: "changed after its close froze"},
		{name: "recent_heartbeat", age: 72 * time.Hour, heartbeat: true, want: "was active"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(t)
			workID, attemptID, _, closeAt := freezeAbandonedSchedulerClose(t, s, "takeover-protect-"+tc.name, false)
			if tc.lease {
				body, err := os.ReadFile(s.leasePath(workID))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(s.leasePath(workID), bytes.Replace(body, []byte(`"by": "codex"`), []byte(`"by":"codex"`), 1), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.heartbeat {
				if _, err := runattempt.Open(s.home).Heartbeat(attemptID, closeAt.Add(tc.age-time.Minute)); err != nil {
					t.Fatal(err)
				}
			}
			frameBefore, err := os.ReadFile(s.closePendingPath(workID))
			if err != nil {
				t.Fatal(err)
			}
			pending, _, err := s.loadClosePending(workID)
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.TakeOverClosePending(workID, ClosePendingTakeoverInput{
				Actor: "claude_code:c486", Reason: "try to take a live close", Probe: tc.probe,
				Apply: true, FrameSHA256: pending.FrameSHA256, Mode: ClosePendingTakeoverFinish,
			}, closeAt.Add(tc.age))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("takeover error = %v, want %q", err, tc.want)
			}
			frameAfter, err := os.ReadFile(s.closePendingPath(workID))
			if err != nil || !bytes.Equal(frameAfter, frameBefore) {
				t.Fatalf("refused takeover changed the frame: %v", err)
			}
			if got := takeoverRecords(t, s, workID); len(got) != 0 {
				t.Fatalf("refused takeover wrote records %v", got)
			}
			current, err := s.Get(workID)
			if err != nil || current.State != "verifying" {
				t.Fatalf("refused takeover changed work: state=%q err=%v", current.State, err)
			}
		})
	}
}

func TestCloseTakeoverRefusesUnreviewedFrameAndLowLimit(t *testing.T) {
	s := newStore(t)
	workID, _, _, closeAt := freezeAbandonedSchedulerClose(t, s, "takeover-input", false)
	later := closeAt.Add(72 * time.Hour)
	base := ClosePendingTakeoverInput{Actor: "claude_code:c486", Reason: "holder gone", Probe: takeoverProbe{}}
	wrong := base
	wrong.Apply, wrong.FrameSHA256, wrong.Mode = true, "sha256:"+strings.Repeat("0", 64), ClosePendingTakeoverFinish
	if _, err := s.TakeOverClosePending(workID, wrong, later); err == nil || !strings.Contains(err.Error(), "not the reviewed") {
		t.Fatalf("wrong frame digest error = %v", err)
	}
	pending, _, err := s.loadClosePending(workID)
	if err != nil {
		t.Fatal(err)
	}
	wrongMode := base
	wrongMode.Apply, wrongMode.FrameSHA256, wrongMode.Mode = true, pending.FrameSHA256, ClosePendingTakeoverHandover
	if _, err := s.TakeOverClosePending(workID, wrongMode, later); err == nil || !strings.Contains(err.Error(), "not the reviewed handover") {
		t.Fatalf("wrong mode error = %v", err)
	}
	noMode := base
	noMode.Apply, noMode.FrameSHA256 = true, pending.FrameSHA256
	if _, err := s.TakeOverClosePending(workID, noMode, later); err == nil || !strings.Contains(err.Error(), "mode") {
		t.Fatalf("missing mode error = %v", err)
	}
	missing := base
	missing.Apply, missing.Mode = true, ClosePendingTakeoverFinish
	if _, err := s.TakeOverClosePending(workID, missing, later); err == nil || !strings.Contains(err.Error(), "frame digest") {
		t.Fatalf("missing frame digest error = %v", err)
	}
	low := base
	low.MinAge = time.Minute
	if _, err := s.TakeOverClosePending(workID, low, later); err == nil || !strings.Contains(err.Error(), "floor") {
		t.Fatalf("low min age error = %v", err)
	}
	if _, err := s.TakeOverClosePending("work_*", base, later); err == nil {
		t.Fatal("takeover accepted a work id with a pattern character")
	}
	noReason := base
	noReason.Reason = " "
	if _, err := s.TakeOverClosePending(workID, noReason, later); err == nil {
		t.Fatal("takeover without a reason was accepted")
	}
	if _, err := os.Stat(s.closePendingPath(workID)); err != nil {
		t.Fatalf("refused takeovers removed the frame: %v", err)
	}
}

func TestClosePendingTakeoverCLIArgs(t *testing.T) {
	parsed, err := parseClosePendingTakeoverCLIArgs([]string{"work_x", "--actor", "a", "--reason", "r", "--min-age", "48h", "--yes", "--frame", "sha256:" + strings.Repeat("a", 64), "--mode", "finish"})
	if err != nil || parsed.workID != "work_x" || !parsed.input.Apply || parsed.input.MinAge != 48*time.Hour || parsed.input.Mode != "finish" {
		t.Fatalf("parsed = %+v err = %v", parsed, err)
	}
	if !ClosePendingTakeoverCLIRequiresWritableStore([]string{"work_x", "--actor", "a", "--reason", "r", "--yes"}) {
		t.Fatal("--yes must open a writable store")
	}
	if ClosePendingTakeoverCLIRequiresWritableStore([]string{"work_x", "--actor", "a", "--reason", "r"}) {
		t.Fatal("dry run must not open a writable store")
	}
	for _, args := range [][]string{{"work_x", "--frame", "sha256:x"}, {"work_x", "--mode", "finish"}, {"work_x", "--yes", "--dry-run"}, {}, {"work_x", "work_y"}, {"work_x", "--reason"}} {
		if _, err := parseClosePendingTakeoverCLIArgs(args); err == nil {
			t.Fatalf("args %v accepted", args)
		}
	}
}

func TestCloseTakeoverAfterTerminalPublicationKeepsOriginalReceipt(t *testing.T) {
	s := newStore(t)
	workID, _ := closeTerminalizeWork(t, s, "takeover-after-publication", fixedNow)
	input := CloseInput{Outcome: "completed", MoveType: "audit_only", Actor: "codex", Summary: "scheduled tick finished", ProofRefs: []string{"ver_" + workID}}
	closeAt := fixedNow.Add(5 * time.Minute)
	previous := closeBeforeLeaseRelease
	t.Cleanup(func() { closeBeforeLeaseRelease = previous })
	closeBeforeLeaseRelease = func() { panic("scheduler process killed before lease release") }
	func() {
		defer func() { _ = recover() }()
		_, _ = s.Close(workID, input, closeAt)
	}()
	closeBeforeLeaseRelease = previous
	pending, present, err := s.loadClosePending(workID)
	if err != nil || !present {
		t.Fatalf("frame present=%v err=%v", present, err)
	}
	later := closeAt.Add(48 * time.Hour)
	in := ClosePendingTakeoverInput{Actor: "claude_code:c486", Reason: "scheduler died before lease release", Probe: takeoverProbe{}}
	plan, err := s.TakeOverClosePending(workID, in, later)
	if err != nil || plan.Mode != ClosePendingTakeoverFinish {
		t.Fatalf("plan = %+v err = %v", plan, err)
	}
	in.Apply, in.FrameSHA256, in.Mode = true, plan.FrameSHA256, plan.Mode
	result, err := s.TakeOverClosePending(workID, in, later)
	if err != nil || !result.Applied || result.LogEvent {
		t.Fatalf("takeover result = %+v err = %v, want applied without a terminal-state event", result, err)
	}
	_, events, err := s.Show(workID)
	if err != nil {
		t.Fatal(err)
	}
	if last := events[len(events)-1]; !sameCanonicalCloseJSON(last, pending.Event) {
		t.Fatalf("last event = %+v, want the original close event", last)
	}
	again, err := s.Close(workID, CloseInput{Outcome: "completed", MoveType: "audit_only", Actor: "codex"}, later.Add(time.Minute))
	if err != nil {
		t.Fatalf("repeat close: %v", err)
	}
	if again.Receipt.ID != pending.Receipt.ID || again.Transition.ID != pending.Transition.ID {
		t.Fatalf("repeat close receipt/transition = %s/%s, want original %s/%s", again.Receipt.ID, again.Transition.ID, pending.Receipt.ID, pending.Transition.ID)
	}
}

func TestCloseTakeoverFinishesFrozenLeaseSteal(t *testing.T) {
	s := newStore(t)
	workID, _ := closeTerminalizeWork(t, s, "takeover-frozen-steal", fixedNow)
	input := CloseInput{Outcome: "completed", MoveType: "audit_only", Actor: "actor-b", Steal: true, StealReason: "the original executor is unavailable", ProofRefs: []string{"ver_" + workID}}
	closeAt := fixedNow.Add(5 * time.Minute)
	previous := prepareRunAttemptTerminalization
	t.Cleanup(func() { prepareRunAttemptTerminalization = previous })
	prepareRunAttemptTerminalization = func(*runattempt.Store, string, runattempt.TerminalizationIntent) (runattempt.RunAttempt, error) {
		panic("stealing closer killed mid-close")
	}
	func() {
		defer func() { _ = recover() }()
		_, _ = s.Close(workID, input, closeAt)
	}()
	prepareRunAttemptTerminalization = previous
	pending, present, err := s.loadClosePending(workID)
	if err != nil || !present || !pending.LeaseStolen {
		t.Fatalf("frame present=%v stolen=%v err=%v", present, pending.LeaseStolen, err)
	}
	later := closeAt.Add(48 * time.Hour)
	in := ClosePendingTakeoverInput{Actor: "claude_code:c486", Reason: "stealing closer died", Probe: takeoverProbe{}}
	plan, err := s.TakeOverClosePending(workID, in, later)
	if err != nil || plan.Mode != ClosePendingTakeoverFinish {
		t.Fatalf("plan = %+v err = %v", plan, err)
	}
	in.Apply, in.FrameSHA256, in.Mode = true, plan.FrameSHA256, plan.Mode
	if result, err := s.TakeOverClosePending(workID, in, later); err != nil || result.FinalState != "completed" {
		t.Fatalf("takeover result = %+v err = %v", result, err)
	}
}

func TestCloseTakeoverReportsAnInterruptedTakeoverAsUnknown(t *testing.T) {
	s := newStore(t)
	workID, _, _, closeAt := freezeAbandonedSchedulerClose(t, s, "takeover-interrupted-result", true)
	later := closeAt.Add(72 * time.Hour)
	in := ClosePendingTakeoverInput{Actor: "claude_code:c486", Reason: "sweep abandoned the frozen claim", Probe: takeoverProbe{}}
	plan, err := s.TakeOverClosePending(workID, in, later)
	if err != nil {
		t.Fatal(err)
	}
	in.Apply, in.FrameSHA256, in.Mode = true, plan.FrameSHA256, plan.Mode
	result, err := s.TakeOverClosePending(workID, in, later)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(strings.TrimSuffix(result.RecordPath, ".json")+"-result.json", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	retry, err := s.TakeOverClosePending(workID, in, later.Add(time.Hour))
	if err == nil || !strings.Contains(err.Error(), "outcome is unknown") || !strings.Contains(err.Error(), result.RecordPath) || retry.Applied {
		t.Fatalf("retry after interrupted takeover = %+v err = %v", retry, err)
	}
}

func freezeZeroPlanClose(t *testing.T, s *Store, owner string) (string, string, time.Time) {
	t.Helper()
	workID, attempts := closeTerminalizeWork(t, s, owner, fixedNow)
	if _, err := runattempt.Open(s.home).Complete(attempts[0], runattempt.StatusSucceeded, fixedNow.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	closeAt := fixedNow.Add(5 * time.Minute)
	previous := closeAfterTerminalizationPrepare
	t.Cleanup(func() { closeAfterTerminalizationPrepare = previous })
	closeAfterTerminalizationPrepare = func() { panic("scheduler process killed mid-close") }
	func() {
		defer func() { _ = recover() }()
		_, _ = s.Close(workID, CloseInput{Outcome: "completed", MoveType: "audit_only", Actor: "codex", Summary: "tick", ProofRefs: []string{"ver_" + workID}}, closeAt)
	}()
	closeAfterTerminalizationPrepare = previous
	pending, present, err := s.loadClosePending(workID)
	if err != nil || !present || len(pending.RunAttempts) != 0 {
		t.Fatalf("zero-plan frame present=%v plans=%d err=%v", present, len(pending.RunAttempts), err)
	}
	return workID, attempts[0], closeAt
}

func TestCloseTakeoverDoesNotFinishWithoutItsRunAttemptRecords(t *testing.T) {
	s := newStore(t)
	workID, attemptID, closeAt := freezeZeroPlanClose(t, s, "takeover-missing-attempt")
	if err := os.Remove(filepath.Join(s.home, "run_attempts", attemptID+".json")); err != nil {
		t.Fatal(err)
	}
	plan, err := s.TakeOverClosePending(workID, ClosePendingTakeoverInput{Actor: "claude_code:c486", Reason: "holder gone", Probe: takeoverProbe{}}, closeAt.Add(48*time.Hour))
	if err != nil || plan.Mode != ClosePendingTakeoverHandover {
		t.Fatalf("plan = %+v err = %v, want handover for a missing run attempt record", plan, err)
	}
}

func TestCloseTakeoverHandsOverWhenAnotherAttemptAppeared(t *testing.T) {
	s := newStore(t)
	workID, _, closeAt := freezeZeroPlanClose(t, s, "takeover-extra-attempt")
	current, err := s.Get(workID)
	if err != nil {
		t.Fatal(err)
	}
	attempts := runattempt.Open(s.home)
	extra, err := attempts.MintWithActionIntent(workID, "codex", "os-harness-entrypoints", latestActionIntentID(current), closeAt.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := attempts.Complete(extra.ID, runattempt.StatusFailed, closeAt.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	frameBefore, err := os.ReadFile(s.closePendingPath(workID))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.TakeOverClosePending(workID, ClosePendingTakeoverInput{Actor: "claude_code:c486", Reason: "holder gone", Probe: takeoverProbe{}}, closeAt.Add(48*time.Hour))
	if err != nil || plan.Mode != ClosePendingTakeoverHandover {
		t.Fatalf("plan = %+v err = %v, want handover after another attempt appeared", plan, err)
	}
	frameAfter, err := os.ReadFile(s.closePendingPath(workID))
	if err != nil || !bytes.Equal(frameAfter, frameBefore) {
		t.Fatalf("planning changed the frame: %v", err)
	}
}

func TestCloseTakeoverDoesNotFinishWhenAnAttemptLostItsAuthority(t *testing.T) {
	s := newStore(t)
	workID, attemptID, closeAt := freezeZeroPlanClose(t, s, "takeover-lost-authority")
	attemptPath := filepath.Join(s.home, "run_attempts", attemptID+".json")
	body, err := os.ReadFile(attemptPath)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	fields["origin"] = runattempt.OriginHarnessExecution
	fields["action_intent_id"] = "act_missing_takeover"
	fields["execution_posture"] = map[string]any{"permission_mode": "plan", "policy_decision_id": "pol_missing_takeover"}
	rewritten, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(attemptPath, rewritten, 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := s.TakeOverClosePending(workID, ClosePendingTakeoverInput{Actor: "claude_code:c486", Reason: "holder gone", Probe: takeoverProbe{}}, closeAt.Add(48*time.Hour))
	if err != nil || plan.Mode != ClosePendingTakeoverHandover || !strings.Contains(strings.Join(plan.Drifted, ";"), "authority") {
		t.Fatalf("plan = %+v err = %v, want handover for lost authority", plan, err)
	}
}

func TestCloseTakeoverRechecksProofLeaseAtAdmission(t *testing.T) {
	s := newStore(t)
	id, _, _, at := freezeAbandonedSchedulerClose(t, s, "takeover-lease", false)
	now := at.Add(48 * time.Hour)
	probe := NewDefaultSweepStaleProbe(s.home)
	probe.Now = func() time.Time { return now }
	in := ClosePendingTakeoverInput{Actor: "codex", Reason: "scheduler stopped", Probe: probe}
	plan, err := s.TakeOverClosePending(id, in, now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = landlease.ProofResource(s.home).Acquire("codex:test:"+id, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	in.Apply, in.Mode, in.FrameSHA256 = true, plan.Mode, plan.FrameSHA256
	result, err := s.TakeOverClosePending(id, in, now)
	if err == nil || !strings.Contains(err.Error(), "held land lease") || result.Applied {
		t.Fatalf("takeover with newly held proof lease = %+v, err = %v", result, err)
	}
	if _, present, err := s.loadClosePending(id); err != nil || !present {
		t.Fatalf("frozen frame present=%v err=%v", present, err)
	}
}

func TestCloseTakeoverRejectsUnsafeRecordDirectory(t *testing.T) {
	for _, kind := range []string{"missing", "file", "symlink", "parent", "unreadable"} {
		t.Run(kind, func(t *testing.T) {
			s := newStore(t)
			id := "work_retry"
			base := filepath.Join(s.home, "work", "close-pending-takeovers")
			dir := filepath.Join(base, id)
			other := filepath.Join(s.home, "other")
			if err := os.MkdirAll(other, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(other, "foreign.json"), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			var err error
			if kind != "parent" {
				err = os.MkdirAll(base, 0o700)
			}
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "file":
				err = os.WriteFile(dir, nil, 0o600)
			case "symlink":
				err = os.Symlink(other, dir)
			case "parent":
				err = os.Symlink(other, base)
			case "unreadable":
				if os.Geteuid() == 0 {
					t.Skip("root can list unreadable directories")
				}
				err = os.Mkdir(dir, 0o100)
				defer os.Chmod(dir, 0o700)
			}
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.TakeOverClosePending(id, ClosePendingTakeoverInput{Actor: "codex", Reason: "retry", Probe: takeoverProbe{}}, fixedNow)
			if kind == "missing" {
				if !errors.Is(err, errNoFrozenClose) {
					t.Fatalf("missing directory: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "foreign.json") || errors.Is(err, errNoFrozenClose) {
				t.Fatalf("unsafe directory %s: %v", dir, err)
			}
		})
	}
}
