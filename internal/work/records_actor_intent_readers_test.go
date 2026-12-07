package work

import (
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"compound/internal/envelope"
)

func governSweepStalePendingForTest(t *testing.T, s *Store, pending sweepStalePending) sweepStalePending {
	t.Helper()
	frozenAt, err := parseLifecycleTS(pending.FrozenAt)
	if err != nil {
		t.Fatal(err)
	}
	action := s.leaseGateActionIntent(pending.SourceWork, "sweep-stale", "work.sweep_stale",
		"sweep_stale_to_"+pending.FinalWork.State, frozenAt)
	decision := envelope.PolicyDecision{
		Header: newHeader(envelope.SVPolicyDecision, idFor("pol_", action.ID, "standing-rule"), frozenAt,
			pending.WorkID, pending.SourceWork.IDs.ContextPackID, pending.SourceWork.Privacy, pending.SourceWork.Risk),
		ActionIntentID: action.ID,
		Outcome:        "allow",
		Reasons:        []string{"standing rule: stale work is reclaimed so dead jobs never hold leases"},
		Obligations:    []string{},
	}
	pending.SchemaVersion = sweepStalePendingSchemaVersionGoverned
	pending.Action = &action
	pending.Decision = &decision
	pending.Event.Attached = []string{action.ID, decision.ID}
	return resealSweepStalePendingForTest(t, pending)
}

func resealSweepStalePendingForTest(t *testing.T, pending sweepStalePending) sweepStalePending {
	t.Helper()
	var err error
	pending.FrameSHA256, err = sweepStalePendingDigest(pending)
	if err != nil {
		t.Fatal(err)
	}
	return pending
}

func TestSweepStalePendingRecoversHandMadeGovernedFrame(t *testing.T) {
	s := newStore(t)
	w, pending := freezeSweepStalePendingForTest(t, s, "test-fixture")
	pending = governSweepStalePendingForTest(t, s, pending)
	if err := s.writeJSON(s.sweepStalePendingPath(w.ID), &pending); err != nil {
		t.Fatal(err)
	}
	loaded, present, err := s.loadSweepStalePending(w.ID)
	if err != nil || !present || loaded.SchemaVersion != sweepStalePendingSchemaVersionGoverned {
		t.Fatalf("load governed frame: present=%v schema=%q err=%v", present, loaded.SchemaVersion, err)
	}
	before, err := s.eventsFor(w.ID)
	if err != nil {
		t.Fatal(err)
	}
	report, err := s.SweepStaleApply(72*time.Hour, newFakeProbe(), fixedNow.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if report.Reclaimed != 1 || len(report.Candidates) != 1 || !report.Candidates[0].Reclaimed {
		t.Fatalf("recovery report = %+v, want one completed reclaim", report)
	}
	after, err := s.eventsFor(w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before)+1 {
		t.Fatalf("events after recovery = %d, want %d", len(after), len(before)+1)
	}
	last := after[len(after)-1]
	want := []string{pending.Action.ID, pending.Decision.ID}
	if last.By != "sweep-stale" || !slices.Equal(last.Attached, want) {
		t.Fatalf("sweep event by=%q attached=%v, want sweep-stale %v", last.By, last.Attached, want)
	}
	var action envelope.ActionIntent
	if err := s.readEventJSON(pending.Action.ID, &action); err != nil || !reflect.DeepEqual(action, *pending.Action) {
		t.Fatalf("recorded sweep intent = %+v err=%v", action, err)
	}
	var decision envelope.PolicyDecision
	if err := s.readEventJSON(pending.Decision.ID, &decision); err != nil || !reflect.DeepEqual(decision, *pending.Decision) {
		t.Fatalf("recorded sweep decision = %+v err=%v", decision, err)
	}
	if _, err := os.Stat(s.sweepStalePendingPath(w.ID)); !os.IsNotExist(err) {
		t.Fatalf("pending frame after recovery: %v", err)
	}
}

func TestSweepStalePendingRefusesBrokenGovernedFrame(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*sweepStalePending)
	}{
		{"governed frame without a decision", func(p *sweepStalePending) { p.Decision = nil }},
		{"governed frame without an intent", func(p *sweepStalePending) { p.Action = nil }},
		{"old frame carrying an intent", func(p *sweepStalePending) { p.SchemaVersion = sweepStalePendingSchemaVersion }},
		{"event not attaching the pair", func(p *sweepStalePending) { p.Event.Attached = nil }},
		{"event attaching the pair reversed", func(p *sweepStalePending) {
			p.Event.Attached = []string{p.Decision.ID, p.Action.ID}
		}},
		{"decision that holds", func(p *sweepStalePending) { p.Decision.Outcome = "hold" }},
		{"decision citing another intent", func(p *sweepStalePending) { p.Decision.ActionIntentID = "act_other" }},
		{"decision citing no rule", func(p *sweepStalePending) { p.Decision.Reasons = nil }},
		{"intent by another actor", func(p *sweepStalePending) { p.Action.Actor = "codex" }},
		{"intent for another work", func(p *sweepStalePending) { p.Action.Target.ID = "work_other" }},
		{"unknown schema", func(p *sweepStalePending) { p.SchemaVersion = "compound.work.sweep_stale_pending.v0.9" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newStore(t)
			w, pending := freezeSweepStalePendingForTest(t, s, "test-fixture")
			pending = governSweepStalePendingForTest(t, s, pending)
			action, decision := *pending.Action, *pending.Decision
			pending.Action, pending.Decision = &action, &decision
			tt.mutate(&pending)
			pending = resealSweepStalePendingForTest(t, pending)
			if err := s.writeJSON(s.sweepStalePendingPath(w.ID), &pending); err != nil {
				t.Fatal(err)
			}
			if _, present, err := s.loadSweepStalePending(w.ID); err == nil || !present {
				t.Fatalf("load broken governed frame: present=%v err=%v, want refusal", present, err)
			}
			current, err := s.Get(w.ID)
			if err != nil {
				t.Fatal(err)
			}
			if current.State != "claimed" {
				t.Fatalf("broken frame moved work to %q", current.State)
			}
		})
	}
}

func TestClosePendingRecoversFrameWhoseEventNamesTheActor(t *testing.T) {
	s := newStore(t)
	workID, _ := closeTerminalizeWork(t, s, "close-frame-actor", fixedNow)
	in := CloseInput{
		Outcome:   "completed",
		MoveType:  "control_plane_repair",
		Actor:     "codex",
		Summary:   "close names its actor",
		ProofRefs: []string{"check:close-frame-actor"},
	}
	pending := freezeClosePendingAfterPrepare(t, s, workID, in, fixedNow.Add(5*time.Minute))
	if pending.Event.By != "" {
		t.Fatalf("frozen close event by=%q, want the current unnamed writer", pending.Event.By)
	}
	pending.Event.By = "codex"
	var err error
	pending.FrameSHA256, err = closePendingFrameSHA256(pending)
	if err != nil {
		t.Fatal(err)
	}
	body, err := canonicalCloseJSON(&pending)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.closePendingPath(workID), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, present, err := s.loadClosePending(workID); err != nil || !present {
		t.Fatalf("load close frame naming its actor: present=%v err=%v", present, err)
	}
	if _, err := s.Close(workID, in, fixedNow.Add(6*time.Minute)); err != nil {
		t.Fatalf("recover close frame naming its actor: %v", err)
	}
	events, err := s.eventsFor(workID)
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	if last.To != "completed" || last.By != "codex" {
		t.Fatalf("closing event to=%q by=%q, want completed by codex", last.To, last.By)
	}
}

func TestClosePendingRefusesFrameWhoseEventNamesAnotherActor(t *testing.T) {
	s := newStore(t)
	workID, _ := closeTerminalizeWork(t, s, "close-frame-other-actor", fixedNow)
	pending := freezeClosePendingAfterPrepare(t, s, workID, CloseInput{
		Outcome:   "completed",
		MoveType:  "control_plane_repair",
		Actor:     "codex",
		Summary:   "close names only its own actor",
		ProofRefs: []string{"check:close-frame-other-actor"},
	}, fixedNow.Add(5*time.Minute))
	pending.Event.By = "someone-else"
	writeTamperedClosePending(t, s, pending, true)
	assertClosePendingFrameRejected(t, s, workID)
}

func TestPresenceSkipsCreateEventsThatNameTheirActor(t *testing.T) {
	s := newStore(t)
	for _, event := range []Event{
		{TS: ts(fixedNow), WorkID: "work_presence_create", From: "", To: "ready", By: "creator-x", Note: "created"},
		{TS: ts(fixedNow), WorkID: "work_presence_create", From: "ready", To: "claimed", By: "worker-y"},
	} {
		if err := s.appendEvent(event); err != nil {
			t.Fatal(err)
		}
	}
	projection, err := s.PresenceProjectionFor(fixedNow.Add(time.Minute), PresenceOptions{IncludeStale: true})
	if err != nil {
		t.Fatal(err)
	}
	var actors []string
	for _, row := range projection.Present {
		actors = append(actors, row.Actor)
	}
	if !slices.Equal(actors, []string{"worker-y"}) {
		t.Fatalf("present actors = %v, want only worker-y; a create event must not make its creator present", actors)
	}
}
