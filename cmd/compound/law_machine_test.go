package main

import (
	"strings"
	"testing"
)

func TestLaw_CLIMachineAdmission_InvalidRequestsNeverWrite(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("PATH", root)
	for _, scenario := range []string{"missing", "blank", "unknown-kind", "malformed-wait", "unknown-flag", "duplicate-kind"} {
		t.Run(scenario, func(t *testing.T) {
			home := initializedTestHome(t)
			c := clawStart(t)
			for i := range c.iterations(3) {
				holder := "holder:" + c.token()
				args := []string{"machine", "admit"}
				switch scenario {
				case "missing":
					if i%3 == 1 {
						args = append(args, "--kind", "build")
					} else if i%3 == 2 {
						args = append(args, "--holder", holder)
					}
				case "blank":
					args = append(args, "--kind", "build", "--holder", c.blank(i))
				case "unknown-kind":
					args = append(args, "--kind", "unknown-"+c.token(), "--holder", holder)
				case "malformed-wait":
					args = append(args, "--kind", "build", "--holder", holder, "--wait", []string{"", "\t", c.token() + "-invalid"}[i%3])
				case "unknown-flag":
					args = append(args, "--kind", "build", "--holder", holder, "--unknown-"+c.token())
				case "duplicate-kind":
					if i%3 == 2 {
						args = append(args, "--kind=build", "--holder", holder, "--kind", "build")
					} else if i%2 == 0 {
						args = append(args, "--kind", "build", "--kind", "build", "--holder", holder)
					} else {
						args = append(args, "--kind", "unknown-"+c.token(), "--kind", "build", "--holder", holder)
					}
				}
				before := c.snapshot(home)
				code, out := c.cli(home, args...)
				c.refused(home, before, args, code, out)
				if code != 2 || !strings.Contains(out, "machine admit") {
					c.fail("%q exit=%d must report a machine-admit usage refusal\n%s", args, code, out)
				}
			}
		})
	}
}
