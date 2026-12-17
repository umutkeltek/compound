package work

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/landlease"
)

func psrReplaceSlotHolder(t *testing.T, w *psrWorld, holder string) []byte {
	t.Helper()
	body, err := os.ReadFile(w.slotPath)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err = json.Unmarshal(body, &record); err != nil {
		t.Fatal(err)
	}
	record["holder"] = holder
	foreign, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	foreign = append(foreign, '\n')
	if err = os.WriteFile(w.slotPath, foreign, 0o600); err != nil {
		t.Fatal(err)
	}
	return foreign
}

func TestLaw_ProofSlot_RunReleasesItsOwnExpiredHold(t *testing.T) {
	cases := []struct {
		name    string
		after   time.Duration
		foreign bool
	}{
		{"inside-hold", presubmitLeaseTTL - time.Second, false},
		{"at-expiry", presubmitLeaseTTL, false},
		{"one-second-late", presubmitLeaseTTL + time.Second, false},
		{"an-hour-late", time.Hour, false},
		{"late-and-replaced-by-another-holder", presubmitLeaseTTL + time.Second, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := psrPresubmitWorld(t)
			clock := &psrClock{start: psrStart}
			clock.install(t)
			var foreign []byte
			result, runErr := w.s.RunPresubmitProducer(context.Background(), w.request, func(ctx context.Context, r PresubmitExecutionRequest) (ProofCheckReport, error) {
				clock.pin(psrStart.Add(tc.after))
				if tc.foreign {
					const other = "proof:presubmit:ratt_20260105T060708Z_0a0b0c0d:work_fixture_other:fixture-other-owner"
					foreign = psrReplaceSlotHolder(t, w, other)
					sum := sha256.Sum256([]byte(other))
					barrier := filepath.Join(filepath.Dir(filepath.Dir(w.slotPath)), "lock", "land-lease-execution", "lleb_"+hex.EncodeToString(sum[:12])+".lock")
					if err := os.MkdirAll(filepath.Dir(barrier), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(barrier, nil, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				return ProofCheckReport{}, errors.New("synthetic gate failure after the hold aged")
			})
			if runErr == nil {
				t.Fatal("synthetic failing run succeeded")
			}
			if tc.foreign {
				after, err := os.ReadFile(w.slotPath)
				if err != nil || !bytes.Equal(after, foreign) {
					t.Fatalf("run changed another holder's record: %v\nbefore %s\nafter  %s", err, foreign, after)
				}
				if result.Released {
					t.Fatalf("run reported releasing a record that names another holder: %+v", result)
				}
				return
			}
			if record, ok := w.slot(); ok {
				t.Fatalf("run ended %s after its stamp and the slot is not empty (holder %s, expires %s): err=%v", tc.after, record.Holder, record.ExpiresAt, runErr)
			}
			if !result.LeasePrepared || !result.Quiescent || !result.Released {
				t.Fatalf("journal does not record the release: prepared=%v quiescent=%v released=%v err=%v", result.LeasePrepared, result.Quiescent, result.Released, runErr)
			}
			journal, err := w.s.readPresubmitExecution(result.RunAttemptID)
			if err != nil || !journal.Released || !journal.Quiescent {
				t.Fatalf("persisted journal does not record the release: %+v %v", journal, err)
			}
		})
	}
}

func TestLaw_ProofSlot_LateRunRefusalsKeepTheRecord(t *testing.T) {
	late := psrStart.Add(presubmitLeaseTTL + time.Second)
	failingProducer := func(clock *psrClock) PresubmitProducer {
		return func(context.Context, PresubmitExecutionRequest) (ProofCheckReport, error) {
			clock.pin(late)
			return ProofCheckReport{}, errors.New("synthetic gate failure after the hold aged")
		}
	}
	t.Run("barrier-proof-fails", func(t *testing.T) {
		w := psrPresubmitWorld(t)
		clock := &psrClock{start: psrStart}
		clock.install(t)
		sentinel := errors.New("synthetic barrier proof failure")
		var before []byte
		prior := presubmitAttestExecution
		presubmitAttestExecution = func(*landlease.Resource, string) error {
			body, err := os.ReadFile(w.slotPath)
			if err != nil {
				t.Fatal(err)
			}
			before = body
			return sentinel
		}
		t.Cleanup(func() { presubmitAttestExecution = prior })
		result, runErr := w.s.RunPresubmitProducer(context.Background(), w.request, failingProducer(clock))
		if !errors.Is(runErr, sentinel) {
			t.Fatalf("barrier proof failure did not reach the caller: %v", runErr)
		}
		if result.Quiescent || result.Released {
			t.Fatalf("run claimed quiescence or release without a barrier proof: quiescent=%v released=%v", result.Quiescent, result.Released)
		}
		if after, err := os.ReadFile(w.slotPath); err != nil || before == nil || !bytes.Equal(after, before) {
			t.Fatalf("run changed the slot after its barrier proof failed: %v\nbefore %s\nafter  %s", err, before, after)
		}
	})
	t.Run("record-changes-after-the-read", func(t *testing.T) {
		w := psrPresubmitWorld(t)
		clock := &psrClock{start: psrStart}
		clock.install(t)
		var changed []byte
		prior := presubmitAttestExecution
		presubmitAttestExecution = func(resource *landlease.Resource, holder string) error {
			err := prior(resource, holder)
			if _, requestErr := resource.RequestExecutionTermination(holder, "fixture-requester", "fixture termination request", late); requestErr != nil {
				t.Fatal(requestErr)
			}
			body, readErr := os.ReadFile(w.slotPath)
			if readErr != nil {
				t.Fatal(readErr)
			}
			changed = body
			return err
		}
		t.Cleanup(func() { presubmitAttestExecution = prior })
		result, runErr := w.s.RunPresubmitProducer(context.Background(), w.request, failingProducer(clock))
		if runErr == nil || !strings.Contains(runErr.Error(), "land-lease record changed after expired holder") {
			t.Fatalf("re-arm of a record changed after the read was not refused: %v", runErr)
		}
		if !result.Quiescent || result.Released {
			t.Fatalf("journal after a refused re-arm: quiescent=%v released=%v", result.Quiescent, result.Released)
		}
		if after, err := os.ReadFile(w.slotPath); err != nil || changed == nil || !bytes.Equal(after, changed) {
			t.Fatalf("run changed the slot after the re-arm was refused: %v\nchanged %s\nafter   %s", err, changed, after)
		}
	})
}
