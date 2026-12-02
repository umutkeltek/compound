package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func hnlawReferenceLeaf(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`) && !filepath.IsAbs(name) && strings.TrimSpace(name) == name
}

type hnlawPendingMutation struct {
	name   string
	mutate func(c *hnlawCase, p *permissionApplyPending)
}

func hnlawPendingMutations() []hnlawPendingMutation {
	badLeaf := func(c *hnlawCase, p *permissionApplyPending) string {
		return c.pick("../"+p.RecoveryName, "sub/"+p.RecoveryName, "/srv/ci/"+p.RecoveryName, ".", "..", filepath.Base(p.TargetPath), p.RecoveryName+"/", "../settings.json")
	}
	return []hnlawPendingMutation{
		{"recovery name not a leaf", func(c *hnlawCase, p *permissionApplyPending) { p.RecoveryName = badLeaf(c, p) }},
		{"rollback name not a leaf", func(c *hnlawCase, p *permissionApplyPending) { p.RollbackName = badLeaf(c, p) }},
		{"recovery aliases rollback", func(_ *hnlawCase, p *permissionApplyPending) { p.RollbackName = p.RecoveryName }},
		{"recovery name dropped", func(_ *hnlawCase, p *permissionApplyPending) { p.RecoveryName = "" }},
		{"target outcome flipped", func(_ *hnlawCase, p *permissionApplyPending) { p.TargetChanged = !p.TargetChanged }},
		{"changed flag flipped", func(_ *hnlawCase, p *permissionApplyPending) { p.Changed = !p.Changed }},
		{"files changed altered", func(c *hnlawCase, p *permissionApplyPending) {
			p.FilesChanged = append(p.FilesChanged, c.pick(p.TargetPath, "/srv/ci/other.json"))
		}},
		{"pre-image digest wrong", func(c *hnlawCase, p *permissionApplyPending) {
			if p.BeforeExisted {
				p.BeforeSHA256 = c.pick("sha256:"+digest([]byte("other")), strings.ToUpper(p.BeforeSHA256))
			} else {
				p.BeforeContent = []byte("{}")
			}
		}},
		{"intended digest wrong", func(c *hnlawCase, p *permissionApplyPending) {
			p.IntendedContent = append(append([]byte(nil), p.IntendedContent...), c.pick(" ", "\n")...)
		}},
		{"harness differs", func(c *hnlawCase, p *permissionApplyPending) { p.Artifact.Harness = c.pick("codex", "Claude_code") }},
		{"artifact path differs", func(c *hnlawCase, p *permissionApplyPending) { p.Artifact.Path = p.TargetPath + c.pick("/", ".bak") }},
		{"artifact source revision differs", func(_ *hnlawCase, p *permissionApplyPending) { p.Artifact.SourceRevision += "-other" }},
		{"authorized at unreadable", func(c *hnlawCase, p *permissionApplyPending) {
			p.AuthorizedAt = c.pick("", "yesterday", "2026-13-01T00:00:00Z")
		}},
		{"decision expired at authorization", func(c *hnlawCase, p *permissionApplyPending) {
			at, _ := time.Parse(time.RFC3339Nano, p.AuthorizedAt)
			p.Decision.ExpiresAt = at.Add(-time.Duration(c.rng.IntN(2)) * time.Second).Format(time.RFC3339)
		}},
		{"governance unbound", func(c *hnlawCase, p *permissionApplyPending) { p.Decision.ActionIntentID = "act_" + c.token(1, 5) }},
		{"schema version", func(c *hnlawCase, p *permissionApplyPending) {
			p.SchemaVersion = c.pick("", p.SchemaVersion+" ", "compound.harness_permission_apply_pending.v0.2")
		}},
	}
}

func TestLaw_PermissionPending_CorruptRecordRefusedBeforeAnyMutation(t *testing.T) {
	c := hnlawStart(t)
	mutations := hnlawPendingMutations()
	for iter := 0; iter < c.iterations(len(mutations)+5); iter++ {
		homePath := t.TempDir()
		parent := t.TempDir()
		targetDir := filepath.Join(parent, "target")
		targetPath := filepath.Join(targetDir, "settings.json")
		mutation := mutations[iter%len(mutations)]
		if iter >= len(mutations) {
			mutation = mutations[c.rng.IntN(len(mutations))]
		}
		preExisted := c.rng.IntN(3) != 0 || iter < len(mutations) && mutation.name == "pre-image digest wrong"
		if preExisted {
			hnlawPermissionFixtureTarget(c, targetPath)
		} else if err := os.MkdirAll(targetDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writePermissionFixture(t, homePath, targetPath, permissionFixture(c.subset([]string{"Read", "Edit", "Grep"})))
		render, action, decision := governedPermissionApproval(t, homePath, "claude_code")
		authorizedAt := time.Date(2026, 7, 15, 12, 0, c.rng.IntN(60), 0, time.UTC)
		pending := newPermissionApplyPending(newPermissionApplyOutcome(homePath, render, action, decision, authorizedAt, true))
		if _, err := validatePermissionApplyPending(homePath, "claude_code", pending); err != nil {
			c.fatalf("iter %d: the unmutated record is refused: %v", iter, err)
		}
		mutation.mutate(c, &pending)
		applied := []string{mutation.name}
		if iter >= len(mutations) && c.rng.IntN(3) == 0 {
			extra := mutations[c.rng.IntN(len(mutations))]
			if extra.name != mutation.name {
				extra.mutate(c, &pending)
				applied = append(applied, extra.name)
			}
		}
		if len(applied) == 1 && (mutation.name == "recovery name not a leaf" || mutation.name == "rollback name not a leaf") {
			name := pending.RecoveryName
			if mutation.name == "rollback name not a leaf" {
				name = pending.RollbackName
			}
			if hnlawReferenceLeaf(name) && name != filepath.Base(pending.TargetPath) {
				c.fatalf("iter %d: generator produced a valid leaf %q for a bad-leaf mutation", iter, name)
			}
		}
		if _, err := validatePermissionApplyPending(homePath, "claude_code", pending); err == nil {
			c.fatalf("iter %d: corrupt record (%v) accepted by validation", iter, applied)
		}
		for _, name := range []string{pending.RecoveryName, pending.RollbackName} {
			if hnlawReferenceLeaf(name) {
				hnlawWriteFile(c, filepath.Join(targetDir, name), string(pending.IntendedContent))
			}
		}
		hnlawWriteFile(c, filepath.Join(parent, "settings.json"), "outside")
		body, err := json.MarshalIndent(pending, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		pendingPath := PermissionApplyPendingPath(homePath, "claude_code")
		if err := os.MkdirAll(filepath.Dir(pendingPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pendingPath, body, 0o600); err != nil {
			t.Fatal(err)
		}
		before := hnlawStoredFiles(t, homePath, parent)
		ledger := &hnlawLedger{state: map[string]string{}, finalized: map[string]PermissionApplyOutcome{}}
		if _, err := ApplyPermissions(homePath, render, action, decision, allowPermissionApply, ledger.reserve(""), ledger.abort(""), ledger.finalize(""), ledger.checkReservation); err == nil {
			c.fatalf("iter %d: apply over a corrupt pending record (%v) succeeded", iter, applied)
		}
		if diff := hnlawTreeDiff(before, hnlawStoredFiles(t, homePath, parent)); len(diff) > 0 {
			c.fatalf("iter %d: recovery of a corrupt pending record (%v) changed files: %v", iter, applied, diff)
		}
		if len(ledger.state) > 0 {
			c.fatalf("iter %d: recovery of a corrupt pending record (%v) touched the reservation ledger: %v", iter, applied, ledger.state)
		}
	}
}
