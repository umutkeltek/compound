package main

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLaw_CLIReadProjections_NeverWrite(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", base)
	for _, test := range []struct {
		command string
		flags   []string
		exit    int
	}{
		{"workbench", []string{"--json"}, 0},
		{"presence", []string{"--json"}, 0},
		{"doctor", []string{"--json", "--base", base}, -1},
		{"attention", []string{"--json"}, 0},
		{"activity status", []string{"--json"}, 0},
		{"executors", []string{"--json"}, 0},
		{"finding list", []string{"--json"}, 0},
		{"schedule list", []string{"--json"}, 2},
		{"land-lease status", []string{"--json"}, 0},
		{"receipt last", []string{"--json"}, 1},
		{"ask --list", []string{"--json"}, 0},
		{"work sweep-stale", []string{"--dry-run", "--json"}, 0},
	} {
		t.Run(test.command, func(t *testing.T) {
			c := clawStart(t)
			for i := range c.iterations(5) {
				home := t.TempDir()
				switch i % 3 {
				case 0:
					home = filepath.Join(home, "absent")
				case 1:
					home = initializedTestHome(t)
				}
				args := strings.Fields(test.command)
				if i != 0 {
					args = append(args, test.flags...)
				}
				unknown := i%5 == 2 || i%5 == 4
				if unknown {
					args = append(args, "--unknown-"+c.token())
				}
				before := c.snapshot(home)
				code, out := c.cli(home, args...)
				c.unchanged(home, before, args, code, out)
				checksUnknown := test.command == "doctor" || test.command == "schedule list" || test.command == "ask --list" ||
					((test.command == "activity status" || test.command == "finding list") && i%3 == 1)
				if unknown && checksUnknown && (code != 2 || !strings.Contains(out, "unknown flag")) {
					c.fail("%q exit=%d, want an unknown flag usage error\n%s", args, code, out)
				}
				if i == 1 && test.command == "activity status" && (code != 0 || !strings.Contains(out, "missing")) {
					c.fail("%q did not report the missing activity configuration\n%s", args, out)
				}
				if i == 1 && test.exit >= 0 && (test.command != "schedule list" || runtime.GOOS != "darwin") && code != test.exit {
					c.fail("%q exit=%d, want %d\n%s", args, code, test.exit, out)
				}
			}
		})
	}
	t.Run("skill-import-preview", func(t *testing.T) {
		c := clawStart(t)
		for i := range c.iterations(4) {
			home := t.TempDir()
			if i%2 == 0 {
				home = filepath.Join(home, "absent")
			}
			recipes := t.TempDir()
			c.write(filepath.Join(recipes, "recipe-"+c.token()+".md"), []byte("# Recipe: Fixture\n\n> TRIGGER: inspect "+c.token()+"\n"))
			args := []string{"capability", "import-skills", "--brain-recipe-dir", recipes, "--dry-run"}
			if i%2 == 1 {
				args = []string{"capability", "import-skills", "--dry-run", "--brain-recipe-dir", recipes}
			}
			before := c.snapshot(home)
			code, out := c.cli(home, args...)
			c.unchanged(home, before, args, code, out)
			if code != 0 || !strings.Contains(out, "- nodes: 1") {
				c.fail("%q exit=%d did not preview the generated recipe\n%s", args, code, out)
			}
		}
	})
}
