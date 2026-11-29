package act

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"compound/internal/eventstore"
	"compound/internal/policy"
)

func TestActRecoversProofWithoutRepeatingAdapterWrite(t *testing.T) {
	for _, stage := range []string{"receipt visible despite error", "transition missing", "transition visible despite error"} {
		t.Run(stage, func(t *testing.T) {
			now := fixedNow()
			store := newStore(t)
			path := scratch(t, "config.yaml", "route: original\n")
			ai := mkIntent(t, "work_proof_recovery", "outbound.config_key.write", path, "route", now)
			pd := policy.Evaluate(ai, grantConfig(ai), now)
			original := recordEnvelopeFn
			t.Cleanup(func() { recordEnvelopeFn = original })
			recordEnvelopeFn = func(homePath, id string, value any) error {
				if strings.HasPrefix(id, "tr_") && stage == "transition missing" {
					return errors.New("transition write failed")
				}
				if err := original(homePath, id, value); err != nil {
					return err
				}
				if (strings.HasPrefix(id, "rec_") && stage == "receipt visible despite error") ||
					(strings.HasPrefix(id, "tr_") && stage == "transition visible despite error") {
					return errors.New("publication reported failure after append")
				}
				return nil
			}

			partial, err := Execute(store, NewConfigKeyAdapter(), ai, pd, []byte("updated"), now)
			var recovery *RecoveryRequiredError
			if !errors.As(err, &recovery) || partial.Receipt.ID == "" {
				t.Fatalf("receipt evidence was lost: result=%+v err=%v", partial, err)
			}
			if got := mustRead(t, NewConfigKeyAdapter(), ai.Target); got != "updated" {
				t.Fatalf("published receipt became false after rollback to %q", got)
			}

			recordEnvelopeFn = original
			if err := os.WriteFile(path, []byte("route: newer-owner-edit\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			later := now.Add(time.Minute)
			ai.CreatedAt = later.Format(time.RFC3339)
			pd = policy.Evaluate(ai, grantConfig(ai), later)
			replay, err := Execute(store, NewConfigKeyAdapter(), ai, pd, []byte("updated"), later)
			if err != nil || replay.Receipt.ID != partial.Receipt.ID || replay.Transition.ID == "" {
				t.Fatalf("exact proof was not recovered: replay=%+v err=%v", replay, err)
			}
			if got := mustRead(t, NewConfigKeyAdapter(), ai.Target); got != "newer-owner-edit" {
				t.Fatalf("proof retry wrote the target again: %s", got)
			}
			events, err := eventstore.Open(store.Home())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := events.Read(replay.Transition.ID); err != nil {
				t.Fatalf("transition does not resolve: %v", err)
			}
		})
	}
}

func TestActProofRetryBindsOriginalInputsAndChecksPolicy(t *testing.T) {
	now := fixedNow()
	store := newStore(t)
	path := scratch(t, "config.yaml", "route: original\n")
	ai := mkIntent(t, "work_proof_retry_policy", "outbound.config_key.write", path, "route", now)
	pd := policy.Evaluate(ai, grantConfig(ai), now)
	original := recordEnvelopeFn
	t.Cleanup(func() { recordEnvelopeFn = original })
	recordEnvelopeFn = func(homePath, id string, value any) error {
		if strings.HasPrefix(id, "tr_") {
			return errors.New("transition temporarily unavailable")
		}
		return original(homePath, id, value)
	}
	partial, err := Execute(store, NewConfigKeyAdapter(), ai, pd, []byte("first"), now)
	if err == nil || partial.Receipt.ID == "" {
		t.Fatalf("test did not reach retained proof: %+v, %v", partial, err)
	}

	recordEnvelopeFn = original
	later := now.Add(time.Minute)
	ai.CreatedAt = later.Format(time.RFC3339)
	denied := policy.Evaluate(ai, policy.DefaultConfig(), later)
	if _, err := Execute(store, NewConfigKeyAdapter(), ai, denied, []byte("first"), later); err == nil {
		t.Fatal("disallowed policy finalized the prior operation")
	}
	reviewed := grantConfig(ai)
	reviewed.PolicyEvidenceRefs = []string{"policy:reviewed-example"}
	refreshed := policy.Evaluate(ai, reviewed, later)
	changedProducer := ai
	changedProducer.Producer.Version = "next-version"
	if _, err := Execute(store, NewConfigKeyAdapter(), changedProducer, refreshed, []byte("first"), later); err == nil {
		t.Fatal("a different producer binding finalized the pending request")
	}
	if _, err := Execute(store, NewConfigKeyAdapter(), ai, refreshed, []byte("second"), later); err == nil {
		t.Fatal("a different payload overtook pending proof")
	}

	first, err := Execute(store, NewConfigKeyAdapter(), ai, refreshed, []byte("first"), later)
	if err != nil || first.Receipt.ID != partial.Receipt.ID {
		t.Fatalf("refreshed allowing policy failed to finish retained proof: %+v, %v", first, err)
	}
	second, err := Execute(store, NewConfigKeyAdapter(), ai, refreshed, []byte("second"), later)
	if err != nil || second.Receipt.ID == first.Receipt.ID {
		t.Fatalf("independent request did not create a new proof: %+v, %v", second, err)
	}
	replayed, err := Execute(store, NewConfigKeyAdapter(), ai, refreshed, []byte("first"), later)
	if err != nil || replayed.Receipt.ID != first.Receipt.ID {
		t.Fatalf("exact completed retry did not return original proof: %+v, %v", replayed, err)
	}
	if got := mustRead(t, NewConfigKeyAdapter(), ai.Target); got != "second" {
		t.Fatalf("completed retry reapplied an earlier effect: %s", got)
	}
}
