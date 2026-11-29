package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestLaw_CLIPolicyImports_InvalidSourcesNeverWrite(t *testing.T) {
	for _, verb := range []string{"import-standing-grants", "import-placement-rules", "import-operator-state", "import-operator-prompts", "import-operator-approval-frontier", "import-release-goal-holds"} {
		t.Run(verb, func(t *testing.T) {
			c := clawStart(t)
			path := filepath.Join(t.TempDir(), "source.json")
			for i := range c.iterations(5) {
				home := initializedTestHome(t)
				args := []string{"policy", verb}
				switch i % 5 {
				case 0:
					args = append(args, filepath.Join(t.TempDir(), "missing"))
				case 1:
					c.write(path, []byte("{"+c.token()))
					args = append(args, path)
				case 2:
					args = append(args, " ")
				case 3:
					args = append(args, path, "--unknown-"+c.token())
				case 4:
				}
				before := c.snapshot(home)
				code, out := c.cli(home, args...)
				c.refused(home, before, args, code, out)
			}
		})
	}
	t.Run("standing-grant-provenance", func(t *testing.T) {
		c := clawStart(t)
		home := initializedTestHome(t)
		path := filepath.Join(t.TempDir(), "grants.json")
		args := []string{"policy", "import-standing-grants", path}
		write := func(reviewer, decision string) {
			c.t.Helper()
			body, err := json.Marshal(map[string]any{
				"authority": map[string]string{"reviewed_by": reviewer, "decision_ref": decision},
				"grants": []map[string]any{{
					"grant_id": "grant_" + c.token(), "capabilities": []string{"review.finding"},
					"target_scope": "state/runs/*", "reversibility_ceiling": "reversible",
				}},
			})
			if err != nil {
				c.fail("marshal grant source: %v", err)
			}
			c.write(path, body)
		}
		write("operator:fixture", "grant:fixture")
		if code, out := c.cli(home, args...); code != 0 {
			c.fail("setup import exit=%d\n%s", code, out)
		}
		before := c.snapshot(home)
		for i := range c.iterations(6) {
			reviewer, decision := "operator:fixture", "grant:"+c.token()
			if i%2 == 0 {
				reviewer = []string{"", " \t", "executor:" + c.token()}[(i/2)%3]
			} else {
				decision = c.blank(i / 2)
			}
			write(reviewer, decision)
			code, out := c.cli(home, args...)
			c.refused(home, before, args, code, out)
		}
	})
}
