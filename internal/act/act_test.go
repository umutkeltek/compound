package act

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/envelope"
	"compound/internal/eventstore"
	"compound/internal/finding"
	"compound/internal/policy"
)

func fixedNow() time.Time { return time.Date(2026, 7, 14, 9, 0, 0, 0, time.UTC) }

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func mkIntent(t *testing.T, workID, capability, path, key string, now time.Time) envelope.ActionIntent {
	t.Helper()
	sum := sha256Hex(strings.Join([]string{workID, capability, path, key}, "|"))
	ai := envelope.ActionIntent{
		Header: envelope.Header{
			SchemaVersion: envelope.SVActionIntent,
			ID:            "act_" + sum[:12],
			CreatedAt:     now.UTC().Format(time.RFC3339),
			Producer:      envelope.Producer{Kind: "cli", Name: "compound"},
			IDs:           envelope.IDs{WorkID: workID},
			Authority:     envelope.Authority{SourceClass: "runtime", Status: "current"},
			Privacy:       "private",
			Risk:          "tier1",
			EvidenceRefs:  []string{},
			Uncertainty:   envelope.Uncertainty{Level: "known"},
		},
		Actor:         "codex",
		Capability:    capability,
		Action:        "repoint_config_key",
		Target:        envelope.ActionTarget{Kind: "config_key", ID: key, Path: path},
		MutationClass: "external_side_effect",
		Reversibility: "easy",
		BlastRadius:   "local",
		Preview:       "repoint " + key,
		RollbackPlan:  "restore the captured pre-image of " + key,
	}
	if err := ai.Validate(); err != nil {
		t.Fatalf("test intent invalid: %v", err)
	}
	return ai
}

func grantConfig(ai envelope.ActionIntent) policy.Config {
	cfg := policy.DefaultConfig()
	cfg.StandingGrants = append(cfg.StandingGrants, policy.StandingGrant{
		ID:                   "grant_outbound_config_key",
		Capability:           ai.Capability,
		MutationClass:        "external_side_effect",
		ReversibilityCeiling: "easy",
		BlastRadius:          "local",
		TargetPath:           ai.Target.Path,
	})
	return cfg
}

func scratch(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write scratch %s: %v", name, err)
	}
	return path
}

func newStore(t *testing.T) *ArtifactStore {
	t.Helper()
	store, err := NewArtifactStore(t.TempDir())
	if err != nil {
		t.Fatalf("new artifact store: %v", err)
	}
	return store
}

func mustRead(t *testing.T, adapter Adapter, target envelope.ActionTarget) string {
	t.Helper()
	v, err := adapter.ReadCurrent(target)
	if err != nil {
		t.Fatalf("read current: %v", err)
	}
	return string(v)
}

func TestExecuteRefusesWithoutPolicyDecision(t *testing.T) {
	now := fixedNow()
	path := scratch(t, "switchback.yaml", "egress:\n  auto/judge: providerA\n")
	adapter := NewConfigKeyAdapter()
	ai := mkIntent(t, "work_gate", "outbound.config_key.write", path, "egress.auto/judge", now)
	before, _ := os.ReadFile(path)

	_, err := Execute(newStore(t), adapter, ai, envelope.PolicyDecision{}, []byte("providerB"), now)
	if err == nil {
		t.Fatal("expected refusal when handed no valid PolicyDecision")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatalf("config mutated despite refusal:\nbefore=%q\nafter=%q", before, after)
	}
	if got := mustRead(t, adapter, ai.Target); got != "providerA" {
		t.Fatalf("value changed by a refused write: %q", got)
	}
}

func TestExecuteRefusesMismatchedDecision(t *testing.T) {
	now := fixedNow()
	path := scratch(t, "switchback.yaml", "egress:\n  auto/judge: providerA\n")
	adapter := NewConfigKeyAdapter()
	ai := mkIntent(t, "work_mismatch", "outbound.config_key.write", path, "egress.auto/judge", now)
	other := mkIntent(t, "work_other", "outbound.config_key.write", path, "egress.auto/judge", now)
	otherPD := policy.Evaluate(other, grantConfig(other), now)
	if !policy.Allowed(otherPD) {
		t.Fatalf("precondition: other decision should allow, got %s", otherPD.Outcome)
	}
	if otherPD.ActionIntentID == ai.ID {
		t.Fatal("precondition: the two intents must have distinct ids")
	}
	before, _ := os.ReadFile(path)
	if _, err := Execute(newStore(t), adapter, ai, otherPD, []byte("providerB"), now); err == nil {
		t.Fatal("expected refusal when the decision authorizes a different intent")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("config mutated despite a mismatched decision")
	}
}

func TestExecuteRefusesUngranted(t *testing.T) {
	now := fixedNow()
	path := scratch(t, "switchback.yaml", "egress:\n  auto/judge: providerA\n")
	adapter := NewConfigKeyAdapter()
	ai := mkIntent(t, "work_hold", "outbound.config_key.write", path, "egress.auto/judge", now)

	pd := policy.Evaluate(ai, policy.DefaultConfig(), now)
	if policy.Allowed(pd) {
		t.Fatalf("precondition: ungranted external_side_effect must hold, got %s", pd.Outcome)
	}
	if pd.Outcome != "hold" {
		t.Fatalf("precondition: want hold, got %s", pd.Outcome)
	}
	before, _ := os.ReadFile(path)
	if _, err := Execute(newStore(t), adapter, ai, pd, []byte("providerB"), now); err == nil {
		t.Fatal("expected refusal on a hold decision")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("config mutated despite a hold decision")
	}
}

func TestExecuteRejectsRevertIntentOnForwardPath(t *testing.T) {
	now := fixedNow()
	path := scratch(t, "switchback.yaml", "egress:\n  auto/judge: providerA\n")
	store := newStore(t)
	adapter := NewConfigKeyAdapter()
	ai := mkIntent(t, "work_revert_boundary", "outbound.config_key.write", path, "egress.auto/judge", now)
	cfg := grantConfig(ai)
	pd := policy.Evaluate(ai, cfg, now)
	res, err := Execute(store, adapter, ai, pd, []byte("providerB"), now)
	if err != nil {
		t.Fatalf("forward write failed: %v", err)
	}
	preImage, err := store.Get(res.PreImageRef)
	if err != nil {
		t.Fatal(err)
	}
	revertAt := now.Add(time.Second)
	revert := RevertIntent(ai, res, revertAt)
	revertPD := policy.Evaluate(revert, cfg, revertAt)

	if _, err := Execute(store, adapter, revert, revertPD, preImage, revertAt); err == nil {
		t.Fatal("forward Execute accepted a revert intent instead of requiring ExecuteRevert")
	} else if !strings.Contains(err.Error(), "ExecuteRevert") {
		t.Fatalf("error = %q, want ExecuteRevert redirect", err)
	}
	if got := mustRead(t, adapter, ai.Target); got != "providerB" {
		t.Fatalf("refused forward-path revert mutated target: %q", got)
	}
}

func runGovernedRoundTrip(t *testing.T, path, key, from, to string) {
	t.Helper()
	now := fixedNow()
	store := newStore(t)
	adapter := NewConfigKeyAdapter()
	ai := mkIntent(t, "work_"+key, "outbound.config_key.write", path, key, now)
	cfg := grantConfig(ai)

	pd := policy.Evaluate(ai, cfg, now)
	if !policy.Allowed(pd) {
		t.Fatalf("granted decision must allow, got %s (%v)", pd.Outcome, pd.Reasons)
	}
	if pd.Outcome != "allow_with_obligations" {
		t.Fatalf("granted non-read write must be allow_with_obligations, got %s", pd.Outcome)
	}
	if len(pd.Obligations) == 0 {
		t.Fatal("allow_with_obligations must carry obligations")
	}
	res, err := Execute(store, adapter, ai, pd, []byte(to), now)
	if err != nil {
		t.Fatalf("granted write failed: %v", err)
	}
	if got := mustRead(t, adapter, ai.Target); got != to {
		t.Fatalf("forward write did not apply: key=%q got %q want %q", key, got, to)
	}
	if res.Receipt.MoveType != "outward_delta" || res.Receipt.Outcome != "completed" {
		t.Fatalf("forward receipt shape wrong: move=%s outcome=%s", res.Receipt.MoveType, res.Receipt.Outcome)
	}
	if !res.Receipt.StateDelta.Changed {
		t.Fatal("forward receipt must set state_delta.changed=true")
	}
	if err := res.Receipt.Validate(); err != nil {
		t.Fatalf("forward receipt invalid: %v", err)
	}
	if err := res.Transition.Validate(); err != nil {
		t.Fatalf("forward transition invalid: %v", err)
	}
	assertProof(t, res, from, to)

	later := now.Add(time.Second)
	revert := RevertIntent(ai, res, later)
	if revert.ID == ai.ID {
		t.Fatal("revert must be a distinct intent")
	}
	revertPD := policy.Evaluate(revert, cfg, later)
	if !policy.Allowed(revertPD) {
		t.Fatalf("revert must be governed the same way, got %s", revertPD.Outcome)
	}
	preImage, err := store.Get(res.PreImageRef)
	if err != nil {
		t.Fatalf("load pre-image artifact: %v", err)
	}
	if string(preImage) != from {
		t.Fatalf("pre-image artifact wrong: got %q want %q", preImage, from)
	}
	revRes, err := ExecuteRevert(store, adapter, revert, revertPD, preImage, later)
	if err != nil {
		t.Fatalf("revert write failed: %v", err)
	}
	if got := mustRead(t, adapter, ai.Target); got != from {
		t.Fatalf("revert did not restore: key=%q got %q want %q", key, got, from)
	}
	if revRes.Receipt.MoveType != "outward_delta" {
		t.Fatalf("revert receipt must be outward_delta, got %s", revRes.Receipt.MoveType)
	}
	if err := revRes.Receipt.Validate(); err != nil {
		t.Fatalf("revert receipt invalid: %v", err)
	}
}

func assertProof(t *testing.T, res Result, from, to string) {
	t.Helper()
	if res.PreImageRef == "" || res.PostImageRef == "" {
		t.Fatal("result must carry pre and post image refs")
	}
	if !containsRef(res.Receipt.ProofRefs, res.PreImageRef) || !containsRef(res.Receipt.ProofRefs, res.PostImageRef) {
		t.Fatalf("receipt proof_refs must carry both artifact refs, got %v", res.Receipt.ProofRefs)
	}
	if len(res.Transition.BeforeRefs) != 1 || res.Transition.BeforeRefs[0] != res.PreImageRef {
		t.Fatalf("transition before_refs must be [pre], got %v", res.Transition.BeforeRefs)
	}
	if len(res.Transition.AfterRefs) != 1 || res.Transition.AfterRefs[0] != res.PostImageRef {
		t.Fatalf("transition after_refs must be [post], got %v", res.Transition.AfterRefs)
	}
	if string(res.PreImage) != from {
		t.Fatalf("captured pre-image wrong: got %q want %q", res.PreImage, from)
	}
	if string(res.PostImage) != to {
		t.Fatalf("captured post-image wrong: got %q want %q", res.PostImage, to)
	}
}

func containsRef(refs []string, want string) bool {
	for _, r := range refs {
		if r == want {
			return true
		}
	}
	return false
}

func TestExecutePersistsReceiptAndTransitionToEvents(t *testing.T) {
	now := fixedNow()
	home := t.TempDir()
	store, err := NewArtifactStore(home)
	if err != nil {
		t.Fatalf("new artifact store: %v", err)
	}
	path := scratch(t, "switchback.yaml", "egress:\n  auto/judge: providerA\n")
	adapter := NewConfigKeyAdapter()
	ai := mkIntent(t, "work_persist", "outbound.config_key.write", path, "egress.auto/judge", now)
	pd := policy.Evaluate(ai, grantConfig(ai), now)
	if !policy.Allowed(pd) {
		t.Fatalf("precondition: granted decision must allow, got %s", pd.Outcome)
	}

	res, err := Execute(store, adapter, ai, pd, []byte("providerB"), now)
	if err != nil {
		t.Fatalf("governed write failed: %v", err)
	}

	events, err := eventstore.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		kind    string
		id      string
		payload any
	}{
		{"receipt", res.Receipt.ID, res.Receipt},
		{"transition", res.Transition.ID, res.Transition},
	} {
		record, err := events.Read(tc.id)
		if err != nil {
			t.Fatalf("%s must resolve through the canonical event store: %v", tc.kind, err)
		}
		data := record.Bytes
		want, err := json.Marshal(tc.payload)
		if err != nil {
			t.Fatalf("marshal expected %s: %v", tc.kind, err)
		}
		want = append(want, '\n')
		if !bytes.Equal(data, want) {
			t.Fatalf("recorded %s bytes changed\ngot:  %q\nwant: %q", tc.kind, data, want)
		}
		var probe struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(data, &probe); err != nil {
			t.Fatalf("recorded %s is not valid JSON: %v", tc.kind, err)
		}
		if probe.ID != tc.id {
			t.Fatalf("recorded %s id mismatch: file has %q, result has %q", tc.kind, probe.ID, tc.id)
		}
	}

	recRecord, err := events.Read(res.Receipt.ID)
	if err != nil {
		t.Fatalf("read recorded receipt: %v", err)
	}
	recData := recRecord.Bytes
	var rec envelope.Receipt
	if err := json.Unmarshal(recData, &rec); err != nil {
		t.Fatalf("recorded receipt unmarshal: %v", err)
	}
	if err := rec.Validate(); err != nil {
		t.Fatalf("recorded receipt invalid: %v", err)
	}
}

func TestGovernedWriteSwitchbackShape(t *testing.T) {
	path := scratch(t, "switchback.yaml", "egress:\n  auto/judge: providerA\n")
	runGovernedRoundTrip(t, path, "egress.auto/judge", "providerA", "providerB")
}

func TestGovernedWriteHeadroomShape(t *testing.T) {
	path := scratch(t, "headroom.yaml", "memory:\n  inject: true\n")
	runGovernedRoundTrip(t, path, "memory.inject", "true", "false")
}

func wedgeEventStore(t *testing.T, home string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "events"), []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("wedge event store: %v", err)
	}
}

func TestExecutePreflightAbortsWhenEventStoreUnwritable(t *testing.T) {
	now := fixedNow()
	home := t.TempDir()
	store, err := NewArtifactStore(home)
	if err != nil {
		t.Fatalf("new artifact store: %v", err)
	}
	wedgeEventStore(t, home)
	path := scratch(t, "switchback.yaml", "egress:\n  auto/judge: providerA\n")
	adapter := NewConfigKeyAdapter()
	ai := mkIntent(t, "work_preflight", "outbound.config_key.write", path, "egress.auto/judge", now)
	pd := policy.Evaluate(ai, grantConfig(ai), now)
	if !policy.Allowed(pd) {
		t.Fatalf("precondition: granted decision must allow, got %s", pd.Outcome)
	}
	before, _ := os.ReadFile(path)

	if _, err := Execute(store, adapter, ai, pd, []byte("providerB"), now); err == nil {
		t.Fatal("expected a preflight abort when the event store is unwritable")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatalf("target mutated despite a preflight abort:\nbefore=%q\nafter=%q", before, after)
	}
	if got := mustRead(t, adapter, ai.Target); got != "providerA" {
		t.Fatalf("value changed by an aborted write: %q", got)
	}
}

func TestExecuteRollsBackWhenRecordFails(t *testing.T) {
	now := fixedNow()
	home := t.TempDir()
	store, err := NewArtifactStore(home)
	if err != nil {
		t.Fatalf("new artifact store: %v", err)
	}
	path := scratch(t, "switchback.yaml", "egress:\n  auto/judge: providerA\n")
	adapter := NewConfigKeyAdapter()
	ai := mkIntent(t, "work_rollback", "outbound.config_key.write", path, "egress.auto/judge", now)
	pd := policy.Evaluate(ai, grantConfig(ai), now)
	if !policy.Allowed(pd) {
		t.Fatalf("precondition: granted decision must allow, got %s", pd.Outcome)
	}

	orig := recordEnvelopeFn
	recordEnvelopeFn = func(string, string, any) error {
		return fmt.Errorf("simulated event-store persistence failure")
	}
	defer func() { recordEnvelopeFn = orig }()

	_, err = Execute(store, adapter, ai, pd, []byte("providerB"), now)
	if err == nil {
		t.Fatal("expected an error when record persistence fails after the write")
	}
	if got := mustRead(t, adapter, ai.Target); got != "providerA" {
		t.Fatalf("target not rolled back to the pre-image value: got %q want %q", got, "providerA")
	}
	preRef, perr := store.Put([]byte("providerA"))
	if perr != nil {
		t.Fatalf("compute pre-image ref: %v", perr)
	}
	if !strings.Contains(err.Error(), "roll") {
		t.Fatalf("error must mention the rollback, got: %v", err)
	}
	if !strings.Contains(err.Error(), preRef) {
		t.Fatalf("error must name the pre-image ref %q, got: %v", preRef, err)
	}
	entries, _ := os.ReadDir(filepath.Join(home, "events"))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			t.Fatalf("dangling event file after rollback: %s", e.Name())
		}
	}
}

type failingRollbackAdapter struct{ writes int }

func (a *failingRollbackAdapter) ReadCurrent(envelope.ActionTarget) ([]byte, error) {
	return []byte("current-value"), nil
}

func (a *failingRollbackAdapter) write(envelope.ActionTarget, []byte) error {
	a.writes++
	if a.writes >= 2 {
		return fmt.Errorf("simulated rollback write failure")
	}
	return nil
}

func TestExecuteRecordsRecoveryFindingWhenRollbackFails(t *testing.T) {
	now := fixedNow()
	home := t.TempDir()
	store, err := NewArtifactStore(home)
	if err != nil {
		t.Fatalf("new artifact store: %v", err)
	}
	path := scratch(t, "switchback.yaml", "egress:\n  auto/judge: providerA\n")
	adapter := &failingRollbackAdapter{}
	ai := mkIntent(t, "work_recovery", "outbound.config_key.write", path, "egress.auto/judge", now)
	pd := policy.Evaluate(ai, grantConfig(ai), now)
	if !policy.Allowed(pd) {
		t.Fatalf("precondition: granted decision must allow, got %s", pd.Outcome)
	}

	orig := recordEnvelopeFn
	recordEnvelopeFn = func(string, string, any) error {
		return fmt.Errorf("simulated event-store persistence failure")
	}
	defer func() { recordEnvelopeFn = orig }()

	_, err = Execute(store, adapter, ai, pd, []byte("providerB"), now)
	if err == nil {
		t.Fatal("expected an error when both persistence and rollback fail")
	}

	preRef, perr := store.Put([]byte("current-value"))
	if perr != nil {
		t.Fatalf("compute pre-image ref: %v", perr)
	}
	findings, ferr := finding.List(home, "act-recovery")
	if ferr != nil {
		t.Fatalf("list findings: %v", ferr)
	}
	if len(findings) != 1 {
		t.Fatalf("want exactly one act-recovery finding, got %d: %+v", len(findings), findings)
	}
	f := findings[0]
	if !containsRef(f.EvidenceRefs, preRef) {
		t.Fatalf("recovery finding must carry the pre-image ref %q in EvidenceRefs, got %v", preRef, f.EvidenceRefs)
	}
	if f.ProducedBy != "internal/act" {
		t.Fatalf("recovery finding ProducedBy must be internal/act, got %q", f.ProducedBy)
	}
	if !strings.Contains(err.Error(), f.ID) {
		t.Fatalf("error must name the recovery finding id %q, got: %v", f.ID, err)
	}
}

func TestRecordEnvelopeRequiresPostWriteStoreRead(t *testing.T) {
	proofErr := errors.New("injected Store.Read persistence proof failure")
	store := &persistenceProofStore{readErr: proofErr}
	if err := recordEnvelopeWithStore(store, "rec_proof", map[string]string{"id": "rec_proof"}); !errors.Is(err, proofErr) {
		t.Fatalf("recordEnvelopeWithStore error = %v, want persistence proof error", err)
	}
	if store.puts != 1 || store.reads != 1 {
		t.Fatalf("put/read calls = %d/%d, want 1/1", store.puts, store.reads)
	}
}

type persistenceProofStore struct {
	puts    int
	reads   int
	readErr error
}

func (s *persistenceProofStore) PutJSON(id string, value any, indent string) (eventstore.PutResult, error) {
	s.puts++
	ref, err := eventstore.ReferenceForID(id)
	return eventstore.PutResult{Reference: ref, Created: true}, err
}

func (s *persistenceProofStore) Read(id string) (eventstore.Record, error) {
	s.reads++
	return eventstore.Record{}, s.readErr
}
