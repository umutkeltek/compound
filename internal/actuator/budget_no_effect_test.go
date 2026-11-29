package actuator

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"compound/internal/act"
	"compound/internal/envelope"
	"compound/internal/policy"
)

func TestSwitchbackReleasesOnlyConfirmedNoEffectReservation(t *testing.T) {
	for _, uncertain := range []bool{false, true} {
		name := "known no effect"
		if uncertain {
			name = "unknown effect"
		}
		t.Run(name, func(t *testing.T) {
			homePath := t.TempDir()
			workspace := t.TempDir()
			createKnownActuatorWork(t, homePath, "work_switch_budget_release")
			profile := ProjectProfile{
				SchemaVersion: ProfileSchemaVersion,
				ID:            "prof_budget_release",
				Slug:          "demo",
				Workspace:     workspace,
				Routing: RoutingSpec{
					Harness:     "claude",
					ConfigPath:  filepath.Join(workspace, "missing.yaml"),
					ConfigKey:   "route",
					ConfigValue: "updated",
				},
				CreatedAt: testNow.Format(time.RFC3339),
			}
			if uncertain {
				original := executeSwitchbackStep
				t.Cleanup(func() { executeSwitchbackStep = original })
				executeSwitchbackStep = func(*act.ArtifactStore, act.Adapter, envelope.ActionIntent, envelope.PolicyDecision, []byte, time.Time) (act.Result, error) {
					return act.Result{}, &act.RecoveryRequiredError{ActionIntentID: "act_example"}
				}
			}
			result, err := Switchback(homePath, profile, "work_switch_budget_release", policy.DefaultConfig(), testNow)
			used, ledgerErr := OpenLedger(homePath).Used("", "switchback", testNow.Add(-time.Hour))
			if ledgerErr != nil {
				t.Fatal(ledgerErr)
			}
			if uncertain {
				var recovery *act.RecoveryRequiredError
				if !errors.As(err, &recovery) || used.Actions != 1 || len(used.PendingReservationIDs) != 1 {
					t.Fatalf("unknown effect released budget: result=%+v usage=%+v err=%v", result, used, err)
				}
			} else if err != nil || len(result.Steps) == 0 || !result.Steps[0].Held || used.Actions != 0 || len(used.PendingReservationIDs) != 0 {
				t.Fatalf("confirmed refusal stranded a reservation: result=%+v usage=%+v err=%v", result, used, err)
			}
		})
	}
}

func TestPostReleasesBudgetWhenStagingNeverStarts(t *testing.T) {
	homePath := t.TempDir()
	createKnownActuatorWork(t, homePath, "work_post_budget_release")
	in := PostInput{
		WorkID:    "work_post_budget_release",
		ProductID: "product:demo",
		Channel:   "distribution",
		Surface:   "feed",
		Content:   "An example release.",
	}
	if err := os.MkdirAll(outboxPath(homePath, in.ProductID, in.Surface, in.Content, testNow), 0o700); err != nil {
		t.Fatal(err)
	}
	result, err := Post(homePath, in, policy.DefaultConfig(), testNow)
	if err == nil || result.Executed {
		t.Fatalf("expected staging to fail before write: result=%+v err=%v", result, err)
	}
	used, err := OpenLedger(homePath).Used(in.ProductID, in.Channel, testNow.Add(-time.Hour))
	if err != nil || used.Actions != 0 || len(used.PendingReservationIDs) != 0 {
		t.Fatalf("failed preimage capture stranded a reservation: usage=%+v err=%v", used, err)
	}
}

func TestBudgetReleaseCannotConsumeAnotherReservation(t *testing.T) {
	homePath := t.TempDir()
	reservation := reserveTestAction(t, homePath, "work_budget_release")
	ledger := OpenLedger(homePath)
	tampered := reservation
	tampered.ActionIntentID = "act_different"
	write := func(l *Ledger, c Consumption) error { return l.Record(c) }
	if err := releaseNoEffectReservation(ledger, tampered, write); err == nil {
		t.Fatal("release changed the original action binding")
	}
	if err := releaseNoEffectReservation(ledger, reservation, write); err != nil {
		t.Fatal(err)
	}
	if err := releaseNoEffectReservation(ledger, reservation, write); err != nil {
		t.Fatalf("exact release should be idempotent: %v", err)
	}
	used, err := ledger.Used("", "execution", testNow.Add(-time.Hour))
	if err != nil || used.Actions != 0 || len(used.PendingReservationIDs) != 0 {
		t.Fatalf("unexpected usage after release: %+v, %v", used, err)
	}
}
