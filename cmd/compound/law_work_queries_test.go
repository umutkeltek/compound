package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestLaw_CLIWorkQueries_NeverWrite(t *testing.T) {
	for _, verb := range []string{"list", "show"} {
		t.Run(verb, func(t *testing.T) {
			for _, habitat := range []string{"initialized", "fresh", "absent", "populated"} {
				t.Run(habitat, func(t *testing.T) {
					c := clawStart(t)
					home := t.TempDir()
					id := "work_law_" + c.token()
					switch habitat {
					case "initialized":
						home = initializedTestHome(t)
					case "absent":
						home = filepath.Join(home, "absent")
					case "populated":
						home = initializedTestHome(t)
						c.createWork(home, id)
					}
					before := c.snapshot(home)
					for i := range c.iterations(4) {
						args := []string{"work", verb}
						if verb == "show" && (habitat != "initialized" || i%4 != 0) {
							args = append(args, id)
						}
						if i%4 != 0 {
							args = append(args, "--json")
						}
						if i%4 == 2 {
							args = append(args, "--unknown-"+c.token())
						}
						if verb == "show" && i%4 == 3 {
							args[2], args[3] = args[3], args[2]
						}
						code, out := c.cli(home, args...)
						c.unchanged(home, before, args, code, out)
						if i%4 == 2 {
							if habitat == "populated" && (code != 2 || !strings.Contains(out, "unknown flag") || (verb == "list" && !strings.Contains(out, "valid flags: --json"))) {
								c.fail("%q exit=%d did not report the unknown flag\n%s", args, code, out)
							}
							continue
						}
						if habitat == "populated" {
							if code != 0 || !strings.Contains(out, id) || (i%4 != 0 && !json.Valid([]byte(out))) {
								c.fail("%q exit=%d did not return the existing work in the requested format\n%s", args, code, out)
							}
						} else if habitat == "initialized" && (code == 0) != (verb == "list") {
							c.fail("%q unexpected exit=%d\n%s", args, code, out)
						}
					}
				})
			}
		})
	}
}
