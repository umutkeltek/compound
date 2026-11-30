package contract

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/harness"
)

func TestLaw_InstructionScope_OnlySelectedRequestMovesBinding(t *testing.T) {
	c := ctlawStart(t)
	home, workspace, sibling := c.dir(), c.dir(), c.dir()
	t.Setenv("COMPOUND_HOME", home)
	alias := filepath.Join(home, "workspace-link")
	if err := os.Symlink(workspace, alias); err != nil {
		c.fail("make workspace alias: %v", err)
	}
	base := Input{Harness: "codex", Cwd: workspace, Task: "inspect fixtures", Mode: "review", RepoKind: "control-plane", RepoKindVia: "default", Topic: "architecture"}
	base.TaskContract.SuccessPredicate = "record the fixture status"
	alternatives := []struct {
		field string
		edit  func(*Input)
	}{
		{"topic", func(in *Input) { in.Topic = "" }},
		{"task", func(in *Input) { in.Task += " and annotate" }},
		{"workspace", func(in *Input) { in.Cwd = sibling }},
		{"harness", func(in *Input) { in.Harness = "hermes" }},
		{"mode", func(in *Input) { in.Mode = "plan" }},
		{"explicit kind", func(in *Input) { in.RepoKindVia = "flag" }},
		{"success predicate", func(in *Input) { in.TaskContract.SuccessPredicate += " accurately" }},
		{"desired outcome", func(in *Input) { in.TaskContract.DesiredOutcome = "a fixture summary" }},
		{"proof medium", func(in *Input) { in.TaskContract.ProofMedium = "cli" }},
		{"non-goal", func(in *Input) { in.TaskContract.NonGoals = []string{"rename fixtures"} }},
	}

	for trial := 0; trial < c.cases(48); trial++ {
		in := base
		in.Task += fmt.Sprintf(" for fixture %d", c.rng.IntN(1000))
		originalKey := runtimeContextKey(in)
		equivalent := in
		equivalent.Harness = " codex "
		equivalent.Cwd = alias + string(filepath.Separator)
		equivalent.Task = "\t" + in.Task + " "
		equivalent.Topic = " " + in.Topic
		equivalent.TaskContract.NonGoals = []string{"", " \t"}
		equivalent.RepoKind, equivalent.RepoKindVia = "product", "classified"
		equivalent.ReadOnlyRetrieval = true
		if got := runtimeContextKey(equivalent); got != originalKey {
			c.fail("trial %d: equivalent request changed scope key %s to %s", trial, originalKey, got)
		}
		for _, variant := range alternatives {
			other := in
			variant.edit(&other)
			if got := runtimeContextKey(other); got == originalKey {
				c.fail("trial %d: changing %s collided with the selected request", trial, variant.field)
			}
		}
	}

	record := func(in Input, decision string, step int) (RuntimeMaterialization, RuntimeMaterializationArtifactPaths) {
		t.Helper()
		now := fixedNow.Add(time.Duration(step) * time.Second)
		policy := DefaultPolicy()
		runtime := RuntimeMaterialization{EffectiveContract: Compile(in, policy, now), ContextPack: Pack(in, policy, now)}
		runtime.EffectiveContract.ActiveDecisions = []string{decision}
		runtime = sealForRecord(t, runtime)
		paths, err := RecordRuntimeMaterialization(home, runtime)
		if err != nil {
			c.fail("step %d: publish request: %v", step, err)
		}
		return runtime, paths
	}
	original, paths := record(base, "decision://fixture-original", 0)
	if _, err := RenderInstructionPackForContext(home, "codex", "", original.ContextPack.ID, fixedNow); err != nil {
		c.fail("select original request: %v", err)
	}
	profile := harness.InstructionPackPath(home, "codex", "")
	bound, own := c.read(profile), c.read(paths.ScopedLatestPath)
	for step, index := range c.rng.Perm(len(alternatives)) {
		other := base
		alternatives[index].edit(&other)
		record(other, "decision://fixture-unrelated", step+1)
		result, err := harness.InstructionPackDrift(home, "codex", "", fixedNow)
		if err != nil || result.Drifted || !bytes.Equal(own, c.read(paths.ScopedLatestPath)) || !bytes.Equal(bound, c.read(profile)) {
			c.fail("step %d: unrelated %s moved the selected scope: %v, %v", step, alternatives[index].field, result.Details, err)
		}
	}
	record(base, "decision://fixture-updated", len(alternatives)+1)
	result, err := harness.InstructionPackDrift(home, "codex", "", fixedNow)
	if err != nil || !result.Drifted || !strings.Contains(strings.Join(result.Details, " "), "effective_contract layer drifted") {
		c.fail("selected authority change did not produce drift: %v, %v", result.Details, err)
	}
	after, err := ReadContextPackContract(home, original.ContextPack.ID)
	if err != nil || after.EffectiveContract.ID != original.EffectiveContract.ID || !bytes.Equal(bound, c.read(profile)) {
		c.fail("drift check changed its installed binding or immutable selector: %v", err)
	}
}
