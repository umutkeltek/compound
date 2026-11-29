package main

import (
	"slices"
	"strings"
	"testing"
)

func TestLaw_CLIWorkRefusals_LeaveWorkHomeUnchanged(t *testing.T) {
	for _, verb := range []string{"create", "claim", "advance", "close", "land-check"} {
		t.Run(verb, func(t *testing.T) {
			t.Run("fresh", func(t *testing.T) {
				c := clawStart(t)
				for i := range c.iterations(3) {
					home := initializedTestHome(t)
					args := []string{"work", verb}
					if i%3 == 1 {
						args = append(args, "--unknown-"+c.token())
					} else if i%3 == 2 {
						args = append(args, "--unknown-"+c.token(), c.blank(i/3))
					}
					before := c.snapshot(home)
					code, out := c.cli(home, args...)
					c.refused(home, before, args, code, out)
				}
			})
			for _, scenario := range []string{"unknown-flag", "missing-value", "blank-value", "wrong-state", "unknown-id", "duplicate", "foreign-actor", "blank-acknowledgement"} {
				if scenario == "blank-acknowledgement" && verb != "close" {
					continue
				}
				if verb == "create" && (scenario == "foreign-actor" || scenario == "unknown-id") {
					continue
				}
				if (verb == "claim" || verb == "close" || verb == "land-check") && scenario == "blank-value" {
					continue
				}
				if verb == "land-check" && (scenario == "wrong-state" || scenario == "foreign-actor") {
					continue
				}
				t.Run(scenario, func(t *testing.T) {
					c := clawStart(t)
					home := initializedTestHome(t)
					id := "work_law_" + c.token()
					c.createWork(home, id)
					requiresLease := verb == "close" ||
						(verb == "claim" && (scenario == "foreign-actor" || scenario == "wrong-state")) ||
						(verb == "advance" && scenario != "wrong-state")
					if requiresLease {
						c.claimWork(home, id)
					}
					if verb == "close" {
						args := []string{"work", "advance", id, "--to", "running", "--by", "codex"}
						if code, out := c.cli(home, args...); code != 0 {
							c.fail("setup %q exit=%d\n%s", args, code, out)
						}
					}
					samples := 2
					if scenario == "blank-value" || scenario == "blank-acknowledgement" {
						samples = 3
					}
					for i := range c.iterations(samples) {
						base, singleton := clawWorkRefusalArgs(c, verb, scenario, id)
						args := []string{"work", verb}
						valueIndex := slices.Index(base, singleton) + 1
						switch scenario {
						case "unknown-flag":
							base = append(base, "--unknown-"+c.token())
						case "missing-value":
							base = append(base, singleton)
						case "blank-value":
							base[valueIndex] = c.blank(i)
						case "duplicate":
							base = append(base, singleton, base[valueIndex])
						case "blank-acknowledgement":
							base = append(base, "--acknowledge-abandoned", "ratt_"+c.token(), "--reason", c.blank(i))
						}
						args = append(args, base...)
						before := c.snapshot(home)
						var audit map[string][]byte
						if scenario == "foreign-actor" && (verb == "advance" || verb == "close") {
							audit = c.leaseAuditBefore(home, before)
						}
						code, out := c.cli(home, args...)
						if audit != nil {
							c.expectLeaseDenial(home, before, audit, args, code, out, verb, id, args[len(args)-1])
							continue
						}
						c.refused(home, before, args, code, out)
						if (scenario == "duplicate" || scenario == "missing-value" || scenario == "unknown-flag" || scenario == "blank-acknowledgement") && code != 2 {
							c.fail("%q exit=%d, want usage exit 2\n%s", args, code, out)
						}
					}
				})
			}
		})
	}
}

func clawWorkRefusalArgs(c *clawCase, verb, scenario, id string) ([]string, string) {
	actor := "codex"
	switch scenario {
	case "unknown-id":
		id = "work_missing_" + c.token()
	case "foreign-actor":
		actor = "actor:" + c.token()
	}
	switch verb {
	case "create":
		args := []string{"--owner", actor, "--predicate", "verify " + c.token()}
		if scenario == "wrong-state" {
			args = append(args, "--state", "claimed")
		}
		return args, "--predicate"
	case "claim":
		if scenario == "wrong-state" {
			actor = "actor:" + c.token()
		}
		return []string{id, "--by", actor}, "--by"
	case "advance":
		state := "running"
		if scenario == "wrong-state" {
			state = "verifying"
		}
		return []string{id, "--to", state, "--by", actor}, "--to"
	case "close":
		outcome := "failed"
		if scenario == "wrong-state" {
			outcome = "running"
		}
		return []string{id, "--outcome", outcome, "--move-type", "audit_only", "--by", actor}, "--outcome"
	case "land-check":
		return []string{id, "--tip", strings.Repeat("a", 40)}, "--tip"
	default:
		c.fail("unknown fixture verb %q", verb)
		return nil, ""
	}
}
