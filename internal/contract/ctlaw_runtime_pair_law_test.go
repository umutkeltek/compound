package contract

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"compound/internal/envelope"
)

func (c ctlawRun) files(root string) map[string]string {
	c.t.Helper()
	result := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		result[relative] = string(c.read(path))
		return nil
	})
	if err != nil {
		c.fail("snapshot files: %v", err)
	}
	return result
}

func TestLaw_RuntimePair_PublicationRollsBackEveryFailedStep(t *testing.T) {
	c := ctlawStart(t)
	home, cwd := c.dir(), c.dir()
	t.Setenv("COMPOUND_HOME", home)
	policy := DefaultPolicy()
	in := Input{Harness: "codex", Cwd: cwd, Task: "inspect fixtures", RepoKind: "control-plane", Mode: "plan"}
	base := RuntimeMaterialization{EffectiveContract: Compile(in, policy, fixedNow), ContextPack: Pack(in, policy, fixedNow)}
	revision := envelope.SourceRev{Source: "installed-entrypoint://codex", Rev: ctlawDigest("fixture binary")}
	base.EffectiveContract.SourceRevisions = append(base.EffectiveContract.SourceRevisions, revision)
	base.ContextPack.SourceRevisions = append(base.ContextPack.SourceRevisions, revision)
	injected := errors.New("injected publication failure")

	for trial := 0; trial < c.cases(2); trial++ {
		if trial%2 == 1 {
			base.EffectiveContract.ContextKey = ctlawDigest(fmt.Sprint(trial))[7:]
		} else {
			base.EffectiveContract.ContextKey = ""
		}
		baseline := sealForRecord(t, base)
		if _, err := RecordRuntimeMaterialization(home, baseline); err != nil {
			c.fail("trial %d: establish baseline: %v", trial, err)
		}
		candidate := base
		change := fmt.Sprintf("fixture generation %d value %d", trial, c.rng.IntN(1000))
		candidate.EffectiveContract.Unknowns = []string{change}
		candidate.ContextPack.SummaryMD += "\n" + change
		candidate = sealForRecord(t, candidate)
		count := 3
		if candidate.EffectiveContract.ContextKey != "" {
			count++
		}
		expected := c.files(home)
		for _, phase := range []string{"stage", "commit"} {
			for _, failureIndex := range c.rng.Perm(count) {
				staged, committed := 0, 0
				_, err := recordRuntimeMaterializationWithFS(home, candidate, runtimeMaterializationFS{
					createTemp: func(dir, pattern string) (*os.File, error) {
						index := staged
						staged++
						if phase == "stage" && index == failureIndex {
							return nil, injected
						}
						return os.CreateTemp(dir, pattern)
					},
					rename: func(from, to string) error {
						if staged != count {
							c.fail("trial %d: commit started after staging %d of %d artifacts", trial, staged, count)
						}
						index := committed
						isLatest := filepath.Base(to) == "latest.json"
						if isLatest != (index >= 2) || (index == count-1 && to != filepath.Join(home, "contracts", "effective", "latest.json")) {
							c.fail("trial %d: commit step %d published %s out of order", trial, index, to)
						}
						committed++
						if phase == "commit" && index == failureIndex {
							return injected
						}
						return os.Rename(from, to)
					},
				})
				if !errors.Is(err, injected) {
					c.fail("trial %d %s step %d: got %v, want injected failure", trial, phase, failureIndex, err)
				}
				if got := c.files(home); !maps.Equal(got, expected) {
					for path, body := range got {
						if prior, exists := expected[path]; !exists || prior != body {
							c.fail("trial %d %s step %d: rollback left new or changed file at %s", trial, phase, failureIndex, path)
						}
					}
					c.fail("trial %d %s step %d: rollback lost preimages", trial, phase, failureIndex)
				}
			}
		}
		skew := candidate
		skew.ContextPack.SourceRevisions = append([]envelope.SourceRev(nil), candidate.ContextPack.SourceRevisions...)
		skew.ContextPack.SourceRevisions[len(skew.ContextPack.SourceRevisions)-1].Rev = ctlawDigest(change)
		skew = sealForRecord(t, skew)
		if _, err := RecordRuntimeMaterialization(home, skew); err == nil || !maps.Equal(c.files(home), expected) {
			c.fail("trial %d: mismatched entrypoint evidence was accepted or changed files: %v", trial, err)
		}
		paths, err := RecordRuntimeMaterialization(home, candidate)
		if err != nil {
			c.fail("trial %d: retry after failed writes: %v", trial, err)
		}
		loaded, err := ReadContextPackContract(home, candidate.ContextPack.ID)
		if err != nil || loaded.EffectiveContract.ID != candidate.EffectiveContract.ID {
			c.fail("trial %d: retry did not publish a readable pair: %v", trial, err)
		}
		if dated := c.read(paths.ContractPath); !bytes.Equal(dated, c.read(paths.LatestPath)) ||
			(paths.ScopedLatestPath != "" && !bytes.Equal(dated, c.read(paths.ScopedLatestPath))) {
			c.fail("trial %d: current projections do not match committed contract", trial)
		}
		committed := c.files(home)
		if _, err := RecordRuntimeMaterialization(home, candidate); err != nil || !maps.Equal(c.files(home), committed) {
			c.fail("trial %d: repeating a committed pair changed its file bytes: %v", trial, err)
		}
	}
}
