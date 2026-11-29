package main

import (
	"path/filepath"
	"testing"
)

func TestLaw_CLIWorkExecution_InvalidRequestsWriteNothing(t *testing.T) {
	root := t.TempDir()
	const actor = "codex"
	const id = "work_law_execute"
	c := clawStart(t)
	file := filepath.Join(root, "file")
	c.write(file, []byte("regular file"))
	for _, scenario := range []string{"workspace", "timeout", "empty-timeout", "space-timeout", "harness", "target", "parent-context", "unknown-work", "stale-revision"} {
		t.Run(scenario, func(t *testing.T) {
			c := clawStart(t)
			home := initializedTestHome(t)
			t.Setenv("COMPOUND_HOME", home)
			c.createWork(home, id)
			c.claimWork(home, id)
			before := c.snapshot(home)
			for i := range c.iterations(5) {
				workID, to := id, "running"
				harness, workspace := "os-harness-entrypoints", root
				var options []string
				switch scenario {
				case "workspace":
					workspace = filepath.Join(root, "missing-"+c.token())
					if i%2 == 1 {
						workspace = file
					}
				case "timeout":
					raw := []string{"-1ns", "bad-" + c.token(), "999999999" + "9h"}[i%3]
					options = []string{"--timeout", raw}
				case "empty-timeout":
					options = []string{"--timeout", ""}
				case "space-timeout":
					options = []string{"--timeout", []string{" ", "\t", "\n"}[i%3]}
				case "harness":
					harness = "unregistered-" + c.token()
				case "target":
					to = []string{"verifying", "claimed", " ", "unknown-" + c.token()}[i%4]
				case "parent-context":
					options = []string{"--context-pack", "ctx_" + c.token()}
				case "unknown-work":
					workID = "work_missing_" + c.token()
				case "stale-revision":
					options = []string{"--expected-work-revision", c.token()}
				}
				args := []string{"advance", workID, "--to", to, "--by", actor, "--execute", "--harness", harness, "--workspace", workspace}
				args = append(args, options...)
				args = append(args, "--", "true")
				var out string
				var code int
				command := append([]string{"work"}, args...)
				stderr := captureStderr(t, func() { out, code = runExecuteCapturingExit(t, args) })
				c.refused(home, before, command, code, out+stderr)
			}
		})
	}
}
