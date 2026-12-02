package harness

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/envelope"
)

type hnlawApplyCall struct {
	approved  PermissionRender
	action    envelope.ActionIntent
	decision  envelope.PolicyDecision
	authorize PermissionApplyAuthorization
	nilHook   string
}

type hnlawRefusal struct {
	name  string
	apply func(c *hnlawCase, homePath, targetPath string, call *hnlawApplyCall)
}

func hnlawPermissionRefusals() []hnlawRefusal {
	actionField := func(name string, set func(c *hnlawCase, a *envelope.ActionIntent)) hnlawRefusal {
		return hnlawRefusal{name: name, apply: func(c *hnlawCase, _, _ string, call *hnlawApplyCall) { set(c, &call.action) }}
	}
	decisionField := func(name string, set func(c *hnlawCase, d *envelope.PolicyDecision)) hnlawRefusal {
		return hnlawRefusal{name: name, apply: func(c *hnlawCase, _, _ string, call *hnlawApplyCall) { set(c, &call.decision) }}
	}
	return []hnlawRefusal{
		{name: "authorization refused at reservation", apply: func(_ *hnlawCase, _, _ string, call *hnlawApplyCall) {
			call.authorize = func(envelope.ActionIntent, envelope.PolicyDecision, time.Time) error {
				return errors.New("grant expired")
			}
		}},
		{name: "target is not JSON", apply: func(c *hnlawCase, _, targetPath string, _ *hnlawApplyCall) {
			hnlawWriteFile(c, targetPath, c.pick("{", "not json", "[1,", "{\"permissions\":"))
		}},
		{name: "target changed after approval", apply: func(c *hnlawCase, _, targetPath string, _ *hnlawApplyCall) {
			hnlawWriteFile(c, targetPath, "{\n  \"manual_"+c.token(1, 5)+"\": true\n}\n")
		}},
		{name: "target emptied to whitespace after approval", apply: func(c *hnlawCase, _, targetPath string, _ *hnlawApplyCall) {
			hnlawWriteFile(c, targetPath, c.pick(" ", "\n", "\t \n"))
		}},
		{name: "authority revised after approval", apply: func(c *hnlawCase, homePath, targetPath string, _ *hnlawApplyCall) {
			writePermissionFixture(c.t, homePath, targetPath, permissionFixture([]string{"Read", "Write", "Tool_" + c.token(1, 4)}))
		}},
		actionField("capability", func(c *hnlawCase, a *envelope.ActionIntent) {
			a.Capability = c.pick("harness.permissions.apply ", "Harness.permissions.apply", "harness.permissions", "")
		}),
		actionField("action name", func(c *hnlawCase, a *envelope.ActionIntent) {
			a.Action = c.pick("reconcile_harness_permissions ", "Reconcile_harness_permissions", "reconcile")
		}),
		actionField("target kind", func(c *hnlawCase, a *envelope.ActionIntent) { a.Target.Kind = c.pick("harness_setting", "file", "") }),
		actionField("target id", func(c *hnlawCase, a *envelope.ActionIntent) {
			a.Target.ID = c.pick("Claude_code", "claude_code ", "codex")
		}),
		actionField("target path", func(c *hnlawCase, a *envelope.ActionIntent) {
			a.Target.Path = a.Target.Path + c.pick("/", ".other", " ")
		}),
		actionField("mutation class", func(c *hnlawCase, a *envelope.ActionIntent) {
			a.MutationClass = c.pick("local_reversible", "Security", "security ")
		}),
		actionField("reversibility", func(c *hnlawCase, a *envelope.ActionIntent) { a.Reversibility = c.pick("hard", "Easy", "irreversible") }),
		actionField("blast radius", func(c *hnlawCase, a *envelope.ActionIntent) { a.BlastRadius = c.pick("global", "Local", "external") }),
		actionField("actor without operator provenance", func(c *hnlawCase, a *envelope.ActionIntent) {
			a.Actor = c.pick("agent:test", "operatorx", "system:operator", "codex:operator")
		}),
		decisionField("decision outcome", func(c *hnlawCase, d *envelope.PolicyDecision) {
			d.Outcome = c.pick("hold", "deny", "Allow", "allow ")
		}),
		decisionField("standing grant", func(c *hnlawCase, d *envelope.PolicyDecision) { d.StandingGrantID = c.pick("", " ", "\t") }),
		decisionField("decision binds another action", func(c *hnlawCase, d *envelope.PolicyDecision) { d.ActionIntentID = "act_" + c.token(1, 6) }),
		decisionField("decision binds another work", func(c *hnlawCase, d *envelope.PolicyDecision) { d.IDs.WorkID = "work_" + c.token(1, 6) }),
		{name: "content tampered", apply: func(c *hnlawCase, _, _ string, call *hnlawApplyCall) {
			call.approved.Content = append(append([]byte(nil), call.approved.Content...), c.pick(" ", "\n", "x")...)
		}},
		{name: "artifact path differs from target", apply: func(c *hnlawCase, _, _ string, call *hnlawApplyCall) {
			call.approved.Artifact.Path = call.approved.Artifact.Path + c.pick("/", ".bak")
		}},
		{name: "harness is not a local leaf", apply: func(c *hnlawCase, _, _ string, call *hnlawApplyCall) {
			call.approved.Artifact.Harness = c.pick("../claude_code", "claude_code/..", "a/claude_code", ".", " ")
		}},
		{name: "missing hook", apply: func(c *hnlawCase, _, _ string, call *hnlawApplyCall) {
			call.nilHook = c.pick("authorize", "reserve", "abort", "finalize")
		}},
	}
}

func hnlawWriteFile(c *hnlawCase, path, body string) {
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		c.t.Fatal(err)
	}
}

func hnlawStoredFiles(t *testing.T, homePath, targetDir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	lockRel, err := filepath.Rel(homePath, permissionApplyLockPath(homePath))
	if err != nil {
		t.Fatal(err)
	}
	for rel, sum := range hnlawTreeDigest(t, homePath) {
		if !strings.HasSuffix(rel, "/") && rel != lockRel {
			out["home/"+rel] = sum
		}
	}
	for rel, sum := range hnlawTreeDigest(t, targetDir) {
		if !strings.HasSuffix(rel, "/") {
			out["target/"+rel] = sum
		}
	}
	return out
}

func TestLaw_PermissionApply_RefusalChangesNoStoredByte(t *testing.T) {
	c := hnlawStart(t)
	refusals := hnlawPermissionRefusals()
	for iter := 0; iter < c.iterations(len(refusals)+4); iter++ {
		homePath := t.TempDir()
		targetDir := t.TempDir()
		targetPath := filepath.Join(targetDir, "settings.json")
		preExisted := c.rng.IntN(4) != 0
		if preExisted {
			hnlawPermissionFixtureTarget(c, targetPath)
		}
		writePermissionFixture(t, homePath, targetPath, permissionFixture(c.subset([]string{"Read", "Edit", "Grep"})))
		if c.coin() {
			if _, err := applyGovernedPermissions(t, homePath, "claude_code"); err != nil {
				c.fatalf("iter %d: setup apply: %v", iter, err)
			}
			writePermissionFixture(t, homePath, targetPath, permissionFixture([]string{"Read", "Glob"}))
		}
		approved, action, decision := governedPermissionApproval(t, homePath, "claude_code")
		call := hnlawApplyCall{approved: approved, action: action, decision: decision, authorize: allowPermissionApply}
		var applied []string
		if iter < len(refusals) {
			refusals[iter].apply(c, homePath, targetPath, &call)
			applied = append(applied, refusals[iter].name)
		}
		if iter >= len(refusals) {
			first := refusals[c.rng.IntN(len(refusals))]
			first.apply(c, homePath, targetPath, &call)
			applied = append(applied, first.name)
			extra := refusals[c.rng.IntN(len(refusals))]
			extra.apply(c, homePath, targetPath, &call)
			applied = append(applied, extra.name)
		}
		before := hnlawStoredFiles(t, homePath, targetDir)
		ledger := &hnlawLedger{state: map[string]string{}, finalized: map[string]PermissionApplyOutcome{}}
		authorize, reserve, abort, finalize := call.authorize, ledger.reserve(""), ledger.abort(""), ledger.finalize("")
		switch call.nilHook {
		case "authorize":
			authorize = nil
		case "reserve":
			reserve = nil
		case "abort":
			abort = nil
		case "finalize":
			finalize = nil
		}
		_, err := ApplyPermissions(homePath, call.approved, call.action, call.decision, authorize, reserve, abort, finalize, unreservedPermissionApply)
		if err == nil {
			c.fatalf("iter %d: apply with %v succeeded, want a refusal", iter, applied)
		}
		if diff := hnlawTreeDiff(before, hnlawStoredFiles(t, homePath, targetDir)); len(diff) > 0 {
			c.fatalf("iter %d: refused apply (%v, err=%v) changed stored files: %v", iter, applied, err, diff)
		}
		if ledger.finalizedCount() > 0 || len(ledger.open()) > 0 || len(ledger.violations) > 0 {
			c.fatalf("iter %d: refused apply (%v) left ledger %v violations %v", iter, applied, ledger.state, ledger.violations)
		}
	}
	for iter := 0; iter < 2; iter++ {
		homePath := t.TempDir()
		targetPath := filepath.Join(t.TempDir(), "settings.json")
		hnlawPermissionFixtureTarget(c, targetPath)
		writePermissionFixture(t, homePath, targetPath, permissionFixture(c.subset([]string{"Read", "Edit", "Grep"})))
		approved, action, decision := governedPermissionApproval(t, homePath, "claude_code")
		action.Actor = c.pick("operator", "operator:test", "Operator-test", "human:test")
		if _, err := applyPermissionsForTest(homePath, approved, action, decision, allowPermissionApply, finalizePermissionApply); err != nil {
			c.fatalf("control %d: unrefused apply with actor %q failed: %v", iter, action.Actor, err)
		}
		body, err := os.ReadFile(targetPath)
		if err != nil || !bytes.Equal(body, approved.Content) {
			c.fatalf("control %d: unrefused apply did not publish the approved content (err=%v)", iter, err)
		}
	}
}
