package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/envelope"
	"compound/internal/eventstore"
	"compound/internal/policy"
	"compound/internal/routeevidence"
)

func TestLaw_ReadCommands_NeverIgnoreAFlag(t *testing.T) {
	catalog := firstPartyCommandCatalog()
	for _, test := range []struct {
		command string
		args    string
	}{
		{"ask --list", ""},
		{"attention", ""},
		{"executors", ""},
		{"presence", ""},
		{"receipt last", ""},
		{"workbench", ""},
		{"--version", ""},
		{"-v", ""},
		{"browser route", ""},
		{"browser settings", ""},
		{"contract hooks-authority", ""},
		{"coordination", ""},
		{"doors serve", ""},
		{"doors show", ""},
		{"home where", ""},
		{"lanebeliefs cool", "--dry-run"},
		{"lanebeliefs fold", "--dry-run"},
		{"lanebeliefs list", ""},
		{"lanebeliefs posterior", "--lane fixture --class unknown"},
		{"lanebeliefs promote", "--dry-run"},
		{"memory changes", "--kinds facts --since 2026-01-01T00:00:00Z"},
		{"memory note-use", ""},
		{"memory note-validity show", ""},
		{"memory promote-driver", "--dry-run"},
		{"narrate", ""},
		{"placement resolve", "/home/example/fixture"},
		{"placement target", "--owner fixture"},
		{"product campaign view", "--work work_fixture"},
		{"retention classes", ""},
		{"route evidence-authority", ""},
		{"route execution-profile", "--list"},
		{"route lane-projection", ""},
		{"route model-capabilities", ""},
		{"run-attempt list", ""},
		{"stream", "--once"},
		{"system depends", "fixture"},
		{"system impact", "fixture"},
		{"system inventory", ""},
		{"system lineage", "claim_fixture"},
		{"system stats", ""},
		{"system usage", ""},
		{"system status", ""},
		{"transition show", "rec_fixture"},
		{"version", ""},
	} {
		t.Run(test.command, func(t *testing.T) {
			c := clawStart(t)
			homePath, namedHome := initializedTestHome(t), t.TempDir()
			rlawSeedHome(c, test.command, homePath)
			base := strings.Fields(test.command + " " + test.args)
			invoke := func(path string, args []string) (int, string) {
				t.Helper()
				subcommand := ""
				if len(args) > 1 && !strings.HasPrefix(args[1], "-") {
					subcommand = args[1]
				}
				if admission, ok := catalog.LookupSubcommandWithFlags(args[0], subcommand, args[1:]); !ok || admission != policy.FirstPartyCommandRead {
					c.fail("%q has admission %q, want read", args, admission)
				}
				return c.cli(path, args...)
			}
			before := c.snapshot(homePath)
			for range c.iterations(1) {
				unknown := "--unknown-" + c.token()
				args := append(base[:len(base):len(base)], unknown)
				code, out := invoke(homePath, args)
				line := rlawFirstLine(out)
				if rlawUsageRefusal(code, line, unknown) {
					t.Logf("unknown refused %q exit=%d first=%q", args, code, line)
				} else {
					t.Errorf("COMPOUND_LAW_SEED=%d unknown flag lacked usage refusal %q exit=%d first=%q", c.seed, args, code, line)
				}
				c.unchanged(homePath, before, args, code, out)
			}
			inlineHome := "--home=" + namedHome
			args := append(base[:len(base):len(base)], inlineHome)
			code, out := invoke(homePath, args)
			if line := rlawFirstLine(out); rlawUsageRefusal(code, line, inlineHome) {
				t.Logf("home refused %q exit=%d first=%q", args, code, line)
				return
			}
			wantCode, wantOut := invoke(namedHome, base)
			normalize := func(output string) string { return strings.ReplaceAll(output, namedHome, "<named-home>") }
			if code != wantCode || normalize(out) != normalize(wantOut) {
				t.Errorf("COMPOUND_LAW_SEED=%d named home differed %q exit=%d first=%q, want exit=%d first=%q", c.seed, args, code, rlawFirstLine(out), wantCode, rlawFirstLine(wantOut))
			} else {
				t.Logf("home matched named directory %q exit=%d first=%q", args, code, rlawFirstLine(out))
			}
		})
	}
}

func rlawFirstLine(out string) string {
	line, _, _ := strings.Cut(out, "\n")
	return line
}

func rlawUsageRefusal(code int, line, flag string) bool {
	if code == 0 {
		return false
	}
	if code == 2 && strings.HasPrefix(strings.ToLower(line), "usage:") {
		return true
	}
	name, _, _ := strings.Cut(flag, "=")
	diagnostic, _, mentionsFlag := strings.Cut(line, strings.TrimPrefix(name, "-"))
	return mentionsFlag && (strings.Contains(diagnostic, "unknown ") || strings.Contains(diagnostic, "not defined") || strings.Contains(diagnostic, "unexpected "))
}

func rlawSeedHome(c *clawCase, command, homePath string) {
	c.t.Helper()
	switch command {
	case "workbench":
		c.t.Setenv("COMPOUND_PACKET_DIR", filepath.Join(homePath, "packets"))
	case "placement target":
		c.write(policy.PlacementRulesPath(homePath), []byte(`{"owners":[{"id":"fixture","canonical_write_globs":["fixture/**"]}]}`))
	case "route lane-projection":
		c.write(routeevidence.ModelCapabilitiesPath(homePath), []byte(`version: 1
models:
  fixture:
    lane: fixture
    tier: cheap
routing_defaults:
  fixture: [fixture]
`))
	case "receipt last", "transition show":
		receipt := envelope.Receipt{
			Header: envelope.Header{
				SchemaVersion: envelope.SVReceipt,
				ID:            "rec_fixture",
				CreatedAt:     cliTestNow.Format(time.RFC3339),
				Privacy:       "public",
				Risk:          "tier0",
				Authority:     envelope.Authority{SourceClass: "runtime"},
			},
			Outcome:  "completed",
			MoveType: "audit_only",
		}
		if err := receipt.Validate(); err != nil {
			c.fail("invalid receipt fixture: %v", err)
		}
		store, err := eventstore.Open(homePath)
		if err != nil {
			c.fail("open fixture event store: %v", err)
		}
		if _, err := store.PutJSON(receipt.ID, receipt, "  "); err != nil {
			c.fail("write fixture receipt: %v", err)
		}
	}
}
