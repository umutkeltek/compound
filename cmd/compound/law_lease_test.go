package main

import (
	"path/filepath"
	"strconv"
	"testing"
)

func TestLaw_CLILandLease_RefusalsPreserveTheHolderAndHome(t *testing.T) {
	c := clawStart(t)
	home := initializedTestHome(t)
	t.Setenv("COMPOUND_HOME", home)
	holder := "holder:" + c.token()
	if out, stderr, code := runLandLeaseCLI(t, "acquire", "--holder", holder); code != 0 {
		c.fail("setup lease exit=%d\n%s%s", code, out, stderr)
	}
	for _, scenario := range []string{"contention", "release", "steal", "ttl", "holder", "corrupt-state", "duplicate-holder"} {
		t.Run(scenario, func(t *testing.T) {
			c := clawStart(t)
			home := home
			if scenario == "corrupt-state" {
				home = initializedTestHome(t)
				t.Setenv("COMPOUND_HOME", home)
				if out, stderr, code := runLandLeaseCLI(t, "acquire", "--holder", holder); code != 0 {
					c.fail("setup lease exit=%d\n%s%s", code, out, stderr)
				}
				c.write(filepath.Join(home, "state", "land-lease.json"), []byte("{"+c.token()))
			}
			before := c.snapshot(home)
			for i := range c.iterations(4) {
				other := "other:" + c.token()
				var args []string
				switch scenario {
				case "contention":
					args = []string{"acquire", "--holder", other}
				case "release":
					args = []string{"release", "--holder", other}
				case "steal":
					args = []string{"steal", "--holder", other}
					if i%4 != 0 {
						args = append(args, "--reason", c.blank(i-1))
					}
				case "ttl":
					ttl := []string{"0", "-1", strconv.Itoa(-2 - c.rng.IntN(100)), "invalid-" + c.token()}[i%4]
					args = []string{"acquire", "--holder", holder, "--ttl", ttl}
				case "holder":
					args = []string{"acquire"}
					if i%4 != 0 {
						args = append(args, "--holder", c.blank(i-1))
					}
				case "duplicate-holder":
					args = []string{"acquire", "--holder", holder, "--holder", holder}
				case "corrupt-state":
					args = [][]string{
						{"acquire", "--holder", other},
						{"release", "--holder", holder},
						{"steal", "--holder", other, "--reason", "fixture"},
					}[i%3]
				}
				if i%2 == 1 {
					args = append(args, "--json")
				}
				out, stderr, code := runLandLeaseCLI(t, args...)
				c.refused(home, before, append([]string{"land-lease"}, args...), code, out+stderr)
			}
		})
	}
}
