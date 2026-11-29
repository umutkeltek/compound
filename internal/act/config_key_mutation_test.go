package act

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/policy"
)

func TestConfigKeyRestoresExactBytesAndModeAfterProofFailure(t *testing.T) {
	now := fixedNow()
	store := newStore(t)
	before := "egress: { routing: 'original' }\n# keep this comment\n"
	path := scratch(t, "routing.yaml", before)
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	ai := mkIntent(t, "work_config_rollback", "outbound.config_key.write", path, "egress.routing", now)
	pd := policy.Evaluate(ai, grantConfig(ai), now)
	original := recordEnvelopeFn
	t.Cleanup(func() { recordEnvelopeFn = original })
	recordEnvelopeFn = func(string, string, any) error {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o640 {
			t.Fatalf("applied file changed permissions: info=%v err=%v", info, err)
		}
		return errors.New("proof sink unavailable")
	}
	_, err := Execute(store, NewConfigKeyAdapter(), ai, pd, []byte("updated"), now)
	if err == nil || !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("expected rollback, got %v", err)
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != before {
		t.Fatalf("original file was not restored: %q, %v", body, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("rollback changed permissions: info=%v err=%v", info, err)
	}
	entries, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".compound-config-*"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("rollback left an active recovery file: %v, %v", entries, err)
	}
}

func TestConfigKeyRefusesRacedPreimage(t *testing.T) {
	now := fixedNow()
	path := scratch(t, "routing.json", "{\"routing\":\"original\",\"unrelated\":0}\n")
	ai := mkIntent(t, "work_config_stale", "outbound.config_key.write", path, "routing", now)
	mutation, err := openConfigKeyMutation(ai.Target)
	if err != nil {
		t.Fatal(err)
	}
	defer mutation.close()
	if _, err := mutation.ReadCurrent(ai.Target); err != nil {
		t.Fatal(err)
	}
	want := "{\"routing\":\"original\",\"unrelated\":1}\n"
	if err := os.WriteFile(path, []byte(want), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := mutation.write(ai.Target, []byte("updated")); err == nil || !strings.Contains(err.Error(), "preimage changed") {
		t.Fatalf("expected stale preimage refusal, got %v", err)
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != want {
		t.Fatalf("raced writer was overwritten: %q, %v", body, err)
	}
}

func TestConfigKeyRollbackDoesNotOverwriteNewerPostimage(t *testing.T) {
	now := fixedNow()
	store := newStore(t)
	path := scratch(t, "routing.yaml", "routing: original\n")
	ai := mkIntent(t, "work_config_recovery", "outbound.config_key.write", path, "routing", now)
	pd := policy.Evaluate(ai, grantConfig(ai), now)
	original := recordEnvelopeFn
	t.Cleanup(func() { recordEnvelopeFn = original })
	const newer = "routing: newer\n"
	recordEnvelopeFn = func(string, string, any) error {
		if err := os.WriteFile(path, []byte(newer), 0o600); err != nil {
			t.Fatal(err)
		}
		return errors.New("proof sink unavailable")
	}
	_, err := Execute(store, NewConfigKeyAdapter(), ai, pd, []byte("updated"), now)
	var recovery *RecoveryRequiredError
	if !errors.As(err, &recovery) || recovery.FindingID == "" {
		t.Fatalf("expected durable recovery evidence, got %v", err)
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != newer {
		t.Fatalf("raced writer was overwritten: %q, %v", body, err)
	}
}

func TestConfigKeyRejectsNonScalarAndSymlink(t *testing.T) {
	now := fixedNow()
	store := newStore(t)
	before := "routing: original\n"
	path := scratch(t, "routing.yaml", before)
	for _, value := range []string{"[new, route]", "{new: route}"} {
		ai := mkIntent(t, "work_config_scalar", "outbound.config_key.write", path, "routing", now)
		pd := policy.Evaluate(ai, grantConfig(ai), now)
		_, err := Execute(store, NewConfigKeyAdapter(), ai, pd, []byte(value), now)
		if err == nil || !strings.Contains(err.Error(), "must be scalars") {
			t.Fatalf("expected non-scalar %q refusal, got %v", value, err)
		}
	}
	link := filepath.Join(t.TempDir(), "routing.yaml")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	ai := mkIntent(t, "work_config_symlink", "outbound.config_key.write", link, "routing", now)
	pd := policy.Evaluate(ai, grantConfig(ai), now)
	if _, err := Execute(store, NewConfigKeyAdapter(), ai, pd, []byte("updated"), now); err == nil {
		t.Fatal("config writer accepted a symbolic-link target")
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != before {
		t.Fatalf("refusal changed target: %q, %v", body, err)
	}
}
