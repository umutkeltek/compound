package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"compound/internal/envelope"
	"compound/internal/eventstore"
	"compound/internal/work"
)

func hnlawSameStrings(a, b []string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

func hnlawSameOutcome(a, b PermissionApplyOutcome) bool {
	return hnlawSameRender(a.Render, b.Render) &&
		reflect.DeepEqual(a.Action, b.Action) && reflect.DeepEqual(a.Decision, b.Decision) &&
		a.AuthorizedAt == b.AuthorizedAt && a.TargetChanged == b.TargetChanged &&
		a.ManifestChanged == b.ManifestChanged && a.Changed == b.Changed &&
		hnlawSameStrings(a.FilesChanged, b.FilesChanged)
}

func hnlawSameRender(a, b PermissionRender) bool {
	return a.TargetPath == b.TargetPath && a.Changed == b.Changed && a.PreExisted == b.PreExisted &&
		bytes.Equal(a.Content, b.Content) && bytes.Equal(a.Preimage, b.Preimage) &&
		reflect.DeepEqual(a.Artifact, b.Artifact) && hnlawSameStrings(a.Details, b.Details)
}

func TestLaw_PermissionPending_RecordRoundTripsThroughItsValidator(t *testing.T) {
	c := hnlawStart(t)
	for iter := 0; iter < c.iterations(16); iter++ {
		homePath := t.TempDir()
		targetPath := filepath.Join(t.TempDir(), "settings.json")
		preExisted := iter%2 == 0
		if preExisted {
			hnlawPermissionFixtureTarget(c, targetPath)
		}
		writePermissionFixture(t, homePath, targetPath, permissionFixture(c.subset([]string{"Read", "Edit", "Grep"})))
		render, err := RenderPermissions(homePath, "claude_code")
		if err != nil {
			c.fatalf("iter %d render: %v", iter, err)
		}
		targetChanged := (iter/2)%2 == 0
		if !targetChanged {
			if err := os.WriteFile(targetPath, render.Content, 0o644); err != nil {
				c.t.Fatal(err)
			}
			if render, err = RenderPermissions(homePath, "claude_code"); err != nil {
				c.fatalf("iter %d re-render: %v", iter, err)
			}
			if render.Changed {
				c.fatalf("iter %d: render of the intended content still reports a change", iter)
			}
		}
		manifestChanged := (iter/4)%2 == 0
		_, action, decision := governedPermissionApproval(t, homePath, "claude_code")
		authorizedAt := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC).Add(time.Duration(c.rng.IntN(86400)) * time.Second).Add(time.Duration(c.rng.IntN(1000)) * time.Millisecond)
		if c.coin() {
			decision.ExpiresAt = authorizedAt.Add(time.Duration(1+c.rng.IntN(3600)) * time.Second).Format(time.RFC3339)
		}
		outcome := newPermissionApplyOutcome(homePath, render, action, decision, authorizedAt, manifestChanged)
		body, err := json.MarshalIndent(newPermissionApplyPending(outcome), "", "  ")
		if err != nil {
			c.fatalf("iter %d marshal: %v", iter, err)
		}
		again, err := json.MarshalIndent(newPermissionApplyPending(outcome), "", "  ")
		if err != nil || !bytes.Equal(body, again) {
			c.fatalf("iter %d: pending record encoding is not stable (err=%v)", iter, err)
		}
		var decoded permissionApplyPending
		if err := json.Unmarshal(body, &decoded); err != nil {
			c.fatalf("iter %d unmarshal: %v", iter, err)
		}
		if decoded.FilesChanged == nil {
			c.fatalf("iter %d: new records must store an empty file list as []", iter)
		}
		recovered, err := validatePermissionApplyPending(homePath, "claude_code", decoded)
		if err != nil {
			c.fatalf("iter %d: the pending record written for a legal outcome is refused by its own validator: %v\npreExisted=%v targetChanged=%v manifestChanged=%v\nrecord=%s", iter, err, preExisted, outcome.TargetChanged, manifestChanged, body)
		}
		if !hnlawSameOutcome(recovered, outcome) {
			c.fatalf("iter %d: recovered outcome differs from the written outcome\nwritten=%+v\nrecovered=%+v", iter, outcome, recovered)
		}
	}
}

func TestPermissionApplyRecoversLegacyNullFilesChanged(t *testing.T) {
	homePath, targetPath := t.TempDir(), filepath.Join(t.TempDir(), "settings.json")
	writePermissionFixture(t, homePath, targetPath, permissionFixture([]string{"Read"}))
	if _, err := applyGovernedPermissions(t, homePath, "claude_code"); err != nil {
		t.Fatal(err)
	}

	render, action, decision := governedPermissionApproval(t, homePath, "claude_code")
	store, err := work.Open(homePath)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	previousNow := permissionApplyNow
	permissionApplyNow = func() time.Time { return now.Add(3 * time.Second) }
	t.Cleanup(func() { permissionApplyNow = previousNow })
	w, err := store.Create(work.CreateInput{
		Owner: action.Actor, Actor: action.Actor, SuccessPredicate: "record permission outcome", State: "ready",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim(w.ID, action.Actor, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Advance(w.ID, work.AdvanceInput{To: "running", Actor: action.Actor}, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	action.IDs.WorkID, decision.IDs.WorkID = w.ID, w.ID
	inputFor := func(outcome PermissionApplyOutcome) work.ReceiptedActionInput {
		return work.ReceiptedActionInput{
			Action: outcome.Action, PreEvaluatedDecision: &outcome.Decision, ExpectedWorkState: "running",
			Outcome: "no_op", Summary: "permission activation no_op", MoveType: "control_plane_repair",
		}
	}
	reserve := func(outcome PermissionApplyOutcome, authorize PermissionApplyAuthorization) error {
		at := mustPermissionAuthorizedAt(t, outcome)
		return store.ReserveReceiptedAction(w.ID, inputFor(outcome), at, func() error {
			return authorize(outcome.Action, outcome.Decision, at)
		})
	}
	abort := func(outcome PermissionApplyOutcome) error {
		return store.AbortReceiptedActionReservation(w.ID, outcome.Action.ID)
	}
	checkReservation := func(outcome PermissionApplyOutcome) (bool, error) {
		return store.CheckReceiptedActionReservationOrCompletion(w.ID, inputFor(outcome), mustPermissionAuthorizedAt(t, outcome))
	}
	injected := errors.New("interrupt no-op finalization")
	var attempted PermissionApplyOutcome
	_, err = ApplyPermissions(homePath, render, action, decision, allowPermissionApply, reserve, abort, func(outcome PermissionApplyOutcome) error {
		attempted = outcome
		return injected
	}, checkReservation)
	if !errors.Is(err, injected) || attempted.Changed {
		t.Fatalf("no-op apply: changed=%v, err=%v", attempted.Changed, err)
	}
	pendingPath := PermissionApplyPendingPath(homePath, "claude_code")
	pending := newPermissionApplyPending(attempted)
	pending.FilesChanged = nil
	writeTestJSON(t, pendingPath, pending)
	readErr := errors.New("store temporarily unavailable")
	before, err := os.ReadFile(pendingPath)
	if err != nil {
		t.Fatal(err)
	}
	_, recovered, err := recoverPermissionApplyPending(homePath, "claude_code", abort, func(PermissionApplyOutcome) error {
		t.Fatal("interrupted lookup reached the finalizer")
		return nil
	}, func(PermissionApplyOutcome) (bool, error) { return false, readErr })
	if recovered || !errors.Is(err, readErr) || !IsPermissionApplyFinalizationPending(err) {
		t.Fatalf("interrupted lookup lost its pending disposition: recovered=%t err=%v", recovered, err)
	}
	after, err := os.ReadFile(pendingPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("interrupted lookup changed its pending record: %v", err)
	}
	store, err = work.Open(homePath)
	if err != nil {
		t.Fatal(err)
	}
	var receiptID string
	for _, phase := range []string{"reserved", "already finalized"} {
		writeTestJSON(t, pendingPath, pending)
		completed := false
		_, err = ApplyPermissions(homePath, render, action, decision,
			func(envelope.ActionIntent, envelope.PolicyDecision, time.Time) error {
				return errors.New("authorize new action before legacy recovery")
			},
			reserve, abort,
			func(outcome PermissionApplyOutcome) error {
				if !hnlawSameOutcome(outcome, attempted) {
					t.Fatalf("completed outcome differs from legacy record: got %+v, want %+v", outcome, attempted)
				}
				recorded, err := store.RecordReservedReceiptedAction(w.ID, inputFor(outcome), mustPermissionAuthorizedAt(t, outcome))
				if err != nil {
					return err
				}
				if receiptID != "" && receiptID != recorded.Receipt.ID {
					t.Fatalf("replayed receipt = %q, want %q", recorded.Receipt.ID, receiptID)
				}
				receiptID = recorded.Receipt.ID
				completed = true
				return nil
			},
			checkReservation,
		)
		if err != nil || !completed {
			t.Fatalf("legacy no-op completion (%s): completed=%v, err=%v", phase, completed, err)
		}
		if _, err := os.Stat(pendingPath); !os.IsNotExist(err) {
			t.Fatalf("legacy pending record remains after finalization (%s): %v", phase, err)
		}
	}

	pending.Action.ID = "act_permission_refused"
	pending.Decision.ID = "pol_permission_refused"
	pending.Decision.ActionIntentID = pending.Action.ID
	events, err := eventstore.Open(homePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := events.PutJSON(pending.Action.ID, pending.Action, ""); err != nil {
		t.Fatal(err)
	}
	writeTestJSON(t, pendingPath, pending)
	_, recovered, err = recoverPermissionApplyPending(homePath, "claude_code", func(PermissionApplyOutcome) error {
		t.Fatal("unreserved outcome reached the abort hook")
		return nil
	}, func(PermissionApplyOutcome) error {
		t.Fatal("unreserved outcome reached the finalizer")
		return nil
	}, checkReservation)
	if err != nil || recovered {
		t.Fatalf("unreserved outcome recovery: recovered=%v, err=%v", recovered, err)
	}
	if _, err := os.Stat(pendingPath); !os.IsNotExist(err) {
		t.Fatalf("unreserved pending record remains: %v", err)
	}
}
