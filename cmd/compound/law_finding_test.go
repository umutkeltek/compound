package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLaw_CLIFindingRecord_InvalidBodySourcesNeverWrite(t *testing.T) {
	const limit = 1 << 20
	for _, source := range []string{"--body-file", "--stdin", "--body"} {
		t.Run(source, func(t *testing.T) {
			c := clawStart(t)
			for i := range c.iterations(8) {
				home := initializedTestHome(t)
				path := filepath.Join(t.TempDir(), "body.txt")
				topic := "finding-" + c.token()
				body := c.token()
				mode := i % 8
				if source != "--body" && mode < 4 {
					size := []int{limit - 1, limit, limit + 1, limit + 2 + c.rng.IntN(128)}[mode]
					body = strings.Repeat(body, size/len(body)+1)[:size]
				}
				args := []string{"finding", "record", "--topic", topic, "--json", source}
				if source == "--body-file" {
					c.write(path, []byte(body))
					args = append(args, path)
				}
				if source == "--body" {
					args = append(args, body)
				}
				switch mode {
				case 4:
					args = args[:5]
				case 5:
					args = append(args, "--body", c.token())
				case 6:
					args[3] = " "
				case 7:
					args = append(args, "--unknown-"+c.token())
				}
				before := c.snapshot(home)
				code, out := c.cliWithInput(home, strings.NewReader(body), args...)
				switch {
				case mode >= 4:
					c.refused(home, before, args, code, out)
				case len(body) > limit:
					c.refused(home, before, args, code, out)
					if !strings.Contains(out, "finding_body_bound") || !strings.Contains(out, source) {
						c.fail("%q missed the source-specific body limit refusal\n%s", args, out)
					}
				default:
					if code != 0 || !strings.Contains(out, `"privacy": "private"`) {
						c.fail("%q valid %d-byte body exit=%d, want a private finding\n%s", args, len(body), code, out)
					}
					if len(clawChanges(before, c.snapshot(home))) == 0 {
						c.fail("%q valid body was never persisted", args)
					}
				}
			}
		})
	}
}
