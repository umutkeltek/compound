package harness

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var hnlawRulePool = []string{
	"Read", "Grep", "Bash(ls:*)", "Edit(/srv/ci/a/**)", "Write(/srv/ci/a/**)", "MultiEdit(/srv/ci/a/**)",
	"Write(/srv/ci/b)", "Edit(/srv/ci/b)", " Write(/srv/ci/c) ", "MultiEdit(/srv/ci/c)", "WebFetch", "write(/srv/ci/d)",
}

var hnlawDesiredRulePool = []string{
	"Read", "Grep", "Bash(ls:*)", "Edit(/srv/ci/a/**)", "Edit(/srv/ci/b)", "Edit(/srv/ci/c)", "WebFetch", "write(/srv/ci/d)",
}

func hnlawCanonicalFileEdit(rule string, previouslyManaged map[string]bool) string {
	if previouslyManaged[rule] {
		return rule
	}
	trimmed := strings.TrimSpace(rule)
	for _, legacy := range []string{"Write(", "MultiEdit("} {
		if strings.HasPrefix(trimmed, legacy) && strings.HasSuffix(trimmed, ")") {
			return "Edit(" + strings.TrimPrefix(trimmed, legacy)
		}
	}
	return rule
}

func hnlawExpectedAllow(current, previousManaged, desired []string) []string {
	previous := map[string]bool{}
	for _, rule := range previousManaged {
		previous[rule] = true
	}
	managed := map[string]bool{}
	for _, rule := range append(append([]string(nil), previousManaged...), desired...) {
		managed[rule] = true
	}
	out, seen := []string{}, map[string]bool{}
	for _, rule := range current {
		canonical := hnlawCanonicalFileEdit(rule, previous)
		if managed[canonical] || seen[canonical] {
			continue
		}
		seen[canonical] = true
		out = append(out, canonical)
	}
	for _, rule := range desired {
		if !seen[rule] {
			seen[rule] = true
			out = append(out, rule)
		}
	}
	return out
}

func hnlawReadAllow(c *hnlawCase, targetPath string) (map[string]any, []string) {
	body, err := os.ReadFile(targetPath)
	if os.IsNotExist(err) {
		return map[string]any{}, nil
	}
	if err != nil {
		c.t.Fatal(err)
	}
	settings := map[string]any{}
	if err := json.Unmarshal(body, &settings); err != nil {
		c.fatalf("target is not JSON: %v", err)
	}
	return settings, stringSlice(objectAt(settings, "permissions")["allow"])
}

func hnlawManualAllowEdit(c *hnlawCase, targetPath string) {
	settings, allow := hnlawReadAllow(c, targetPath)
	for n := c.rng.IntN(4); n > 0; n-- {
		switch {
		case len(allow) > 0 && c.rng.IntN(3) == 0:
			i := c.rng.IntN(len(allow))
			allow = append(allow[:i], allow[i+1:]...)
		case len(allow) > 0 && c.rng.IntN(3) == 0:
			allow = append(allow, allow[c.rng.IntN(len(allow))])
		default:
			at := c.rng.IntN(len(allow) + 1)
			allow = append(allow[:at], append([]string{hnlawRulePool[c.rng.IntN(len(hnlawRulePool))]}, allow[at:]...)...)
		}
	}
	permissions := objectAt(settings, "permissions")
	permissions["allow"] = allow
	settings["permissions"] = permissions
	writeTestJSON(c.t, targetPath, settings)
}

func TestLaw_PermissionRules_ReconcileMatchesReferenceAndIsAFixpoint(t *testing.T) {
	c := hnlawStart(t)
	for iter := 0; iter < c.iterations(6); iter++ {
		homePath := t.TempDir()
		targetPath := filepath.Join(t.TempDir(), "settings.json")
		if iter == 0 {
			hnlawWriteFile(c, targetPath, `{"permissions":{"allow":["MultiEdit(/srv/ci/legacy)"]}}`)
		}
		var previousManaged []string
		var history []string
		for step := 0; step < 4; step++ {
			if step == 0 && iter > 0 || step > 0 && c.coin() {
				hnlawManualAllowEdit(c, targetPath)
			}
			chosen := c.subset(hnlawDesiredRulePool)
			c.rng.Shuffle(len(chosen), func(i, j int) { chosen[i], chosen[j] = chosen[j], chosen[i] })
			desired := sortedRules(chosen)
			writePermissionFixture(t, homePath, targetPath, permissionFixture(chosen))
			_, current := hnlawReadAllow(c, targetPath)
			history = append(history, "current="+strings.Join(current, "|")+" desired="+strings.Join(desired, "|"))
			render, err := RenderPermissions(homePath, "claude_code")
			if err != nil {
				c.fatalf("iter %d step %d render: %v\nhistory=%v", iter, step, err, history)
			}
			if err := os.WriteFile(targetPath, render.Content, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := WriteHarnessArtifactManifest(homePath, []HarnessArtifact{render.Artifact}); err != nil {
				t.Fatal(err)
			}
			_, got := hnlawReadAllow(c, targetPath)
			want := hnlawExpectedAllow(current, previousManaged, desired)
			if !(len(got) == 0 && len(want) == 0) && !reflect.DeepEqual(got, want) {
				c.fatalf("iter %d step %d: reconciled allow = %q, want %q\nprevious managed=%q\nhistory=%v", iter, step, got, want, previousManaged, history)
			}
			again, err := RenderPermissions(homePath, "claude_code")
			if err != nil || again.Changed || !bytes.Equal(again.Content, render.Content) {
				c.fatalf("iter %d step %d: render after apply is not a fixpoint (changed=%v err=%v)\nfirst=%s\nagain=%s\nhistory=%v", iter, step, again.Changed, err, render.Content, again.Content, history)
			}
			reordered := append([]string(nil), chosen...)
			c.rng.Shuffle(len(reordered), func(i, j int) { reordered[i], reordered[j] = reordered[j], reordered[i] })
			for i := range reordered {
				if c.rng.IntN(4) == 0 {
					reordered[i] = c.pick(" ", "\t") + reordered[i] + c.pick("", " ")
				}
			}
			writePermissionFixture(t, homePath, targetPath, permissionFixture(reordered))
			permuted, err := RenderPermissions(homePath, "claude_code")
			if err != nil || !bytes.Equal(permuted.Content, again.Content) || !reflect.DeepEqual(permuted.Artifact.ManagedEntries, again.Artifact.ManagedEntries) {
				c.fatalf("iter %d step %d: authority %q and its reordering %q render differently (err=%v)\n%s\n%s", iter, step, chosen, reordered, err, again.Content, permuted.Content)
			}
			report, err := PermissionDrift(homePath, "claude_code")
			if err != nil || report.Drifted {
				c.fatalf("iter %d step %d: drift right after apply = %+v err=%v\nhistory=%v", iter, step, report, err, history)
			}
			if claimed := render.Artifact.ManagedEntries["permissions.allow"]; !(len(claimed) == 0 && len(desired) == 0) && !reflect.DeepEqual(claimed, desired) {
				c.fatalf("iter %d step %d: manifest claims %q as managed, want %q", iter, step, render.Artifact.ManagedEntries["permissions.allow"], desired)
			}
			previousManaged = desired
		}
	}
}
