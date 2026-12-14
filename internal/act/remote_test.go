package act

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"compound/internal/envelope"
	"compound/internal/eventstore"
	"compound/internal/finding"
	"compound/internal/policy"
)

type fakeRemoteRunner struct {
	files map[string][]byte
	ops   []RemoteOp

	applied            bool
	failReadAfterApply bool
	failApply          bool
	failRestore        bool
}

func newFakeRunner() *fakeRemoteRunner { return &fakeRemoteRunner{files: map[string][]byte{}} }

func (f *fakeRemoteRunner) Run(_ RemoteEndpoint, op RemoteOp) ([]byte, error) {
	f.ops = append(f.ops, op)
	switch op.Kind {
	case RemoteOpRead:
		if f.applied && f.failReadAfterApply {
			return nil, fmt.Errorf("fake: forced post-write read failure")
		}
		return append([]byte(nil), f.files[op.Path]...), nil
	case RemoteOpApply:
		if f.failApply {
			return nil, fmt.Errorf("fake: forced apply failure")
		}
		f.applied = true
		f.files[op.Path] = append(f.files[op.Path], op.Payload...)
		return nil, nil
	case RemoteOpRestore:
		if f.failRestore {
			return nil, fmt.Errorf("fake: forced restore failure")
		}
		f.files[op.Path] = append([]byte(nil), op.Payload...)
		return nil, nil
	default:
		return nil, fmt.Errorf("fake: unknown op kind %q", op.Kind)
	}
}

func (f *fakeRemoteRunner) opKinds() []string {
	out := make([]string, 0, len(f.ops))
	for _, o := range f.ops {
		out = append(out, o.Kind)
	}
	return out
}

func (f *fakeRemoteRunner) countKind(kind string) int {
	n := 0
	for _, o := range f.ops {
		if o.Kind == kind {
			n++
		}
	}
	return n
}

func testEndpoint() RemoteEndpoint {
	return RemoteEndpoint{User: "root", Host: "example-router.invalid", Port: 22}
}

func mkRemoteIntent(t *testing.T, workID, capability, kind, path, id string) envelope.ActionIntent {
	t.Helper()
	ai := envelope.ActionIntent{
		Header: envelope.Header{
			SchemaVersion: envelope.SVActionIntent,
			ID:            "act_" + sha256Hex(strings.Join([]string{workID, capability, path, id}, "|"))[:12],
			CreatedAt:     "2026-07-22T09:00:00Z",
			Producer:      envelope.Producer{Kind: "cli", Name: "compound"},
			IDs:           envelope.IDs{WorkID: workID},
			Authority:     envelope.Authority{SourceClass: "runtime", Status: "current"},
			Privacy:       "private",
			Risk:          "tier1",
			EvidenceRefs:  []string{},
			Uncertainty:   envelope.Uncertainty{Level: "known"},
		},
		Actor:         "operator",
		Capability:    capability,
		Action:        "create_" + kind,
		Target:        envelope.ActionTarget{Kind: kind, ID: id, Path: path},
		MutationClass: "external_side_effect",
		Reversibility: "easy",
		BlastRadius:   "local",
		Preview:       "add " + kind + " " + id,
		RollbackPlan:  "remove the added " + kind + " " + id + " from " + path + " (restore captured pre-image)",
	}
	if err := ai.Validate(); err != nil {
		t.Fatalf("remote intent invalid: %v", err)
	}
	return ai
}

func remoteGrantConfig(ai envelope.ActionIntent) policy.Config {
	cfg := policy.DefaultConfig()
	cfg.StandingGrants = append(cfg.StandingGrants, policy.StandingGrant{
		ID:                   "grant_" + ai.Capability,
		Capability:           ai.Capability,
		MutationClass:        "external_side_effect",
		ReversibilityCeiling: "easy",
		BlastRadius:          "local",
		TargetPath:           ai.Target.Path,
	})
	return cfg
}

func TestDNSRecordGovernedAppend(t *testing.T) {
	now := fixedNow()
	home := t.TempDir()
	store, err := NewArtifactStore(home)
	if err != nil {
		t.Fatalf("artifact store: %v", err)
	}
	runner := newFakeRunner()
	path := "/etc/dnsmasq.d/compound.conf"
	adapter := NewDNSRecordAdapter(runner, testEndpoint(), path, "")
	ai := mkRemoteIntent(t, "work_dns", "outbound.dns_record.write", "dns_record", path, "example-host.invalid")
	pd := policy.Evaluate(ai, remoteGrantConfig(ai), now)
	if !policy.Allowed(pd) {
		t.Fatalf("granted decision must allow, got %s", pd.Outcome)
	}

	res, err := Execute(store, adapter, ai, pd, DNSRecordForwardValue("example-host.invalid", "test-address.invalid"), now)
	if err != nil {
		t.Fatalf("governed dns write failed: %v", err)
	}

	got := string(runner.files[path])
	if !strings.Contains(got, "address=/example-host.invalid/test-address.invalid") {
		t.Fatalf("dns record not appended: %q", got)
	}
	if runner.countKind(RemoteOpApply) != 1 {
		t.Fatalf("want exactly one apply op, got %d (%v)", runner.countKind(RemoteOpApply), runner.opKinds())
	}
	kinds := runner.opKinds()
	firstApply := indexOf(kinds, RemoteOpApply)
	if firstApply < 0 || indexOf(kinds[:firstApply], RemoteOpRead) < 0 {
		t.Fatalf("expected a pre-image read before the apply, got %v", kinds)
	}
	if indexOf(kinds[firstApply+1:], RemoteOpRead) < 0 {
		t.Fatalf("expected a post-image read after the apply, got %v", kinds)
	}
	for _, k := range kinds {
		if k == RemoteOpRestore {
			t.Fatalf("no restore should run on the success path, got %v", kinds)
		}
	}
	applyCmd := runner.ops[firstApply].Command
	if !strings.Contains(applyCmd, path) || !strings.Contains(applyCmd, "address=/example-host.invalid/test-address.invalid") {
		t.Fatalf("apply command missing path or record: %q", applyCmd)
	}

	if res.PreImageRef == "" || res.PostImageRef == "" {
		t.Fatalf("missing pre/post refs: %+v", res)
	}
	events, err := eventstore.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{res.Receipt.ID, res.Transition.ID} {
		if _, err := events.Read(id); err != nil {
			t.Fatalf("event %s must resolve in the canonical store: %v", id, err)
		}
	}
	if !containsRef(res.Receipt.ProofRefs, res.PreImageRef) || !containsRef(res.Receipt.ProofRefs, res.PostImageRef) {
		t.Fatalf("receipt proof_refs missing pre/post: %v", res.Receipt.ProofRefs)
	}
}

func TestVhostGovernedAppend(t *testing.T) {
	now := fixedNow()
	home := t.TempDir()
	store, err := NewArtifactStore(home)
	if err != nil {
		t.Fatalf("artifact store: %v", err)
	}
	runner := newFakeRunner()
	path := "/data/nginx/custom/compound.conf"
	adapter := NewVhostAdapter(runner, RemoteEndpoint{User: "root", Host: "example-apps.invalid", Port: 22}, path, "")
	ai := mkRemoteIntent(t, "work_vhost", "outbound.vhost.write", "vhost", path, "example-app.invalid")
	pd := policy.Evaluate(ai, remoteGrantConfig(ai), now)
	if !policy.Allowed(pd) {
		t.Fatalf("granted decision must allow, got %s", pd.Outcome)
	}

	res, err := Execute(store, adapter, ai, pd, VhostForwardValue("example-app.invalid", "https://upstream.invalid:8080"), now)
	if err != nil {
		t.Fatalf("governed vhost write failed: %v", err)
	}
	got := string(runner.files[path])
	if !strings.Contains(got, "server_name example-app.invalid;") || !strings.Contains(got, "https://upstream.invalid:8080") {
		t.Fatalf("vhost block not appended: %q", got)
	}
	if runner.countKind(RemoteOpApply) != 1 {
		t.Fatalf("want exactly one apply op, got %d", runner.countKind(RemoteOpApply))
	}
	events, err := eventstore.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := events.Read(res.Receipt.ID); err != nil {
		t.Fatalf("vhost receipt must resolve: %v", err)
	}
}

func TestRemoteAdapterEmptyRollbackPlanRefused(t *testing.T) {
	now := fixedNow()
	store, err := NewArtifactStore(t.TempDir())
	if err != nil {
		t.Fatalf("artifact store: %v", err)
	}
	runner := newFakeRunner()
	path := "/etc/dnsmasq.d/compound.conf"
	adapter := NewDNSRecordAdapter(runner, testEndpoint(), path, "")
	ai := mkRemoteIntent(t, "work_norollback", "outbound.dns_record.write", "dns_record", path, "example-host.invalid")
	ai.RollbackPlan = ""
	pd := policy.Evaluate(ai, remoteGrantConfig(ai), now)

	if _, err := Execute(store, adapter, ai, pd, DNSRecordForwardValue("example-host.invalid", "test-address.invalid"), now); err == nil {
		t.Fatal("expected the gate to refuse an empty rollback_plan")
	}
	if len(runner.ops) != 0 {
		t.Fatalf("no client op may run when the gate refuses; got %v", runner.opKinds())
	}
}

func TestRemoteAdapterAlreadyExistsConflict(t *testing.T) {
	now := fixedNow()
	store, err := NewArtifactStore(t.TempDir())
	if err != nil {
		t.Fatalf("artifact store: %v", err)
	}
	runner := newFakeRunner()
	path := "/etc/dnsmasq.d/compound.conf"
	runner.files[path] = []byte("address=/example-host.invalid/legacy-address.invalid\n")
	adapter := NewDNSRecordAdapter(runner, testEndpoint(), path, "")
	ai := mkRemoteIntent(t, "work_conflict", "outbound.dns_record.write", "dns_record", path, "example-host.invalid")
	pd := policy.Evaluate(ai, remoteGrantConfig(ai), now)

	_, err = Execute(store, adapter, ai, pd, DNSRecordForwardValue("example-host.invalid", "test-address.invalid"), now)
	if err == nil {
		t.Fatal("expected a conflict refusal when the record already exists")
	}
	if !strings.Contains(err.Error(), "already") {
		t.Fatalf("error should name the already-present conflict, got: %v", err)
	}
	if runner.countKind(RemoteOpApply) != 0 {
		t.Fatalf("no apply may run on a conflict; got %v", runner.opKinds())
	}
	if string(runner.files[path]) != "address=/example-host.invalid/legacy-address.invalid\n" {
		t.Fatalf("remote file mutated on a refused conflict: %q", runner.files[path])
	}
}

func TestRemoteAdapterRollbackFindingOnWriteFailure(t *testing.T) {
	now := fixedNow()
	home := t.TempDir()
	store, err := NewArtifactStore(home)
	if err != nil {
		t.Fatalf("artifact store: %v", err)
	}
	runner := newFakeRunner()
	runner.failReadAfterApply = true
	runner.failRestore = true
	path := "/etc/dnsmasq.d/compound.conf"
	adapter := NewDNSRecordAdapter(runner, testEndpoint(), path, "")
	ai := mkRemoteIntent(t, "work_recovery", "outbound.dns_record.write", "dns_record", path, "example-host.invalid")
	pd := policy.Evaluate(ai, remoteGrantConfig(ai), now)

	_, err = Execute(store, adapter, ai, pd, DNSRecordForwardValue("example-host.invalid", "test-address.invalid"), now)
	if err == nil {
		t.Fatal("expected an error when both the post-write read and the rollback fail")
	}
	findings, ferr := finding.List(home, "act-recovery")
	if ferr != nil {
		t.Fatalf("list findings: %v", ferr)
	}
	if len(findings) != 1 {
		t.Fatalf("want exactly one act-recovery finding, got %d", len(findings))
	}
	f := findings[0]
	if f.ProducedBy != "internal/act" {
		t.Fatalf("recovery finding ProducedBy must be internal/act, got %q", f.ProducedBy)
	}
	if !strings.Contains(err.Error(), f.ID) {
		t.Fatalf("error must name the recovery finding id %q, got: %v", f.ID, err)
	}
}

func TestRemoteAdapterRevertRestoresPreImage(t *testing.T) {
	now := fixedNow()
	store, err := NewArtifactStore(t.TempDir())
	if err != nil {
		t.Fatalf("artifact store: %v", err)
	}
	runner := newFakeRunner()
	path := "/etc/dnsmasq.d/compound.conf"
	runner.files[path] = []byte("address=/example-existing.invalid/legacy-address.invalid\n")
	before := append([]byte(nil), runner.files[path]...)
	adapter := NewDNSRecordAdapter(runner, testEndpoint(), path, "")
	ai := mkRemoteIntent(t, "work_revert", "outbound.dns_record.write", "dns_record", path, "example-host.invalid")
	pd := policy.Evaluate(ai, remoteGrantConfig(ai), now)

	res, err := Execute(store, adapter, ai, pd, DNSRecordForwardValue("example-host.invalid", "test-address.invalid"), now)
	if err != nil {
		t.Fatalf("forward write failed: %v", err)
	}
	if bytes.Equal(runner.files[path], before) {
		t.Fatal("forward write did not change the remote file")
	}

	pre, err := store.Get(res.PreImageRef)
	if err != nil {
		t.Fatalf("get pre-image: %v", err)
	}
	revert := RevertIntent(ai, res, now)
	revPD := policy.Evaluate(revert, remoteGrantConfig(revert), now)
	if _, err := ExecuteRevert(store, adapter, revert, revPD, pre, now); err != nil {
		t.Fatalf("governed revert failed: %v", err)
	}
	if !bytes.Equal(runner.files[path], before) {
		t.Fatalf("revert did not restore the pre-image:\nwant %q\ngot  %q", before, runner.files[path])
	}
}

func TestRemoteAdapterRestoreDelimiterNeverCollidesWithContent(t *testing.T) {
	now := fixedNow()
	store, err := NewArtifactStore(t.TempDir())
	if err != nil {
		t.Fatalf("artifact store: %v", err)
	}
	runner := newFakeRunner()
	path := "/etc/dnsmasq.d/compound.conf"
	adapter := NewDNSRecordAdapter(runner, testEndpoint(), path, "")
	ai := mkRemoteIntent(t, "work_injection", "outbound.dns_record.write", "dns_record", path, "example-host.invalid")
	pd := policy.Evaluate(ai, remoteGrantConfig(ai), now)
	if !policy.Allowed(pd) {
		t.Fatalf("granted decision must allow, got %s", pd.Outcome)
	}

	malicious := []byte("address=/existing.invalid/legacy-address.invalid\n" +
		"COMPOUND_RESTORE_EOF\n" +
		"rm -rf / #injected-by-preimage\n")

	revert := RevertIntent(ai, Result{}, now)
	revertPD := policy.Evaluate(revert, remoteGrantConfig(revert), now)
	if _, err := ExecuteRevert(store, adapter, revert, revertPD, encodeRemotePreImage(malicious), now); err != nil {
		t.Fatalf("governed restore failed: %v", err)
	}

	restoreIdx := -1
	for i, op := range runner.ops {
		if op.Kind == RemoteOpRestore {
			restoreIdx = i
		}
	}
	if restoreIdx < 0 {
		t.Fatalf("expected a restore op, got %v", runner.opKinds())
	}
	cmd := runner.ops[restoreIdx].Command
	delim := heredocTerminator(t, cmd)
	for _, line := range strings.Split(string(malicious), "\n") {
		if line == delim {
			t.Fatalf("heredoc delimiter %q collides with a content line — command injection surface: %s", delim, cmd)
		}
	}
}

func heredocTerminator(t *testing.T, cmd string) string {
	t.Helper()
	const marker = "<<'"
	idx := strings.Index(cmd, marker)
	if idx < 0 {
		t.Fatalf("command has no heredoc operator: %q", cmd)
	}
	rest := cmd[idx+len(marker):]
	end := strings.IndexByte(rest, '\'')
	if end < 0 {
		t.Fatalf("command has an unterminated heredoc delimiter: %q", cmd)
	}
	return rest[:end]
}

func indexOf(hay []string, needle string) int {
	for i, v := range hay {
		if v == needle {
			return i
		}
	}
	return -1
}
