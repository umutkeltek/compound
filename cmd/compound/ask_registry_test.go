package main

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	askcli "compound/internal/ask"
	"compound/internal/policy"
)

// The ask catalog must name every registered command, and nothing else, so it
// cannot fall behind the CLI: a new command without a catalog entry fails here.
func TestAskCatalogCoversEveryRegisteredCommand(t *testing.T) {
	c, err := askcli.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	covered := map[string]bool{}
	for _, name := range c.Commands() {
		covered[name] = true
	}
	registry := compoundCommandRegistry()
	var missing []string
	for name := range registry {
		if !covered[name] {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("commands with no ask catalog entry (add one to internal/ask/catalog.yaml): %v", missing)
	}
	for name := range covered {
		if _, ok := registry[name]; !ok {
			t.Errorf("ask catalog names %q, which is not a registered command", name)
		}
	}
	if registry["ask"].Admission != policy.FirstPartyCommandRead {
		t.Fatalf("ask must be registered read-only, got %q", registry["ask"].Admission)
	}
}

// `compound ask --list` shows every registered command.
func TestAskListShowsEveryRegisteredCommand(t *testing.T) {
	var out bytes.Buffer
	if code := askcli.Main([]string{"--list"}, &out, &out, askcli.Options{}); code != 0 {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	listed := map[string]bool{}
	for _, line := range strings.Split(out.String(), "\n") {
		if line != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "#") {
			listed[line] = true
		}
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "also: "); ok {
			for _, name := range strings.Split(rest, ", ") {
				listed[name] = true
			}
		}
	}
	for name := range compoundCommandRegistry() {
		if !listed[name] {
			t.Errorf("compound ask --list does not show %q", name)
		}
	}
}

// An entry the catalog marks safe to run must be one the registry admits as
// read-only; otherwise the flag is a lie the run guard silently overrides.
func TestAskCatalogRunFlagAgreesWithTheRegistry(t *testing.T) {
	c, err := askcli.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	admission := askcli.CatalogAdmission(firstPartyCommandCatalog())
	for _, e := range c.Entries {
		if !e.Run {
			continue
		}
		argv := strings.Fields(e.Line)
		for i, a := range argv {
			if strings.HasPrefix(a, "{") {
				argv[i] = "x"
			}
		}
		if got := admission(argv); got != policy.FirstPartyCommandRead {
			t.Errorf("%s is marked run: true but the registry admits %q as %q", e.ID, e.Line, got)
		}
	}
}

type askRecordingRunner struct{ calls [][]string }

func (r *askRecordingRunner) Run(_ context.Context, argv []string) ([]byte, []byte, int, error) {
	r.calls = append(r.calls, append([]string(nil), argv...))
	return []byte("ok"), nil, 0, nil
}

// The real registry: for every command, subcommand and flag the registry does
// not admit as read-only, a catalog entry that wrongly claims it is safe is
// still never executed. The read controls prove the runner is reachable.
func TestAskNeverExecutesAMutatingRegisteredCommand(t *testing.T) {
	registry := compoundCommandRegistry()
	admission := askcli.CatalogAdmission(firstPartyCommandCatalog())
	type line struct {
		text string
		read bool
	}
	var lines []line
	for name, cmd := range registry {
		if strings.HasPrefix(name, "-") || name == "ask" {
			continue
		}
		lines = append(lines, line{"compound " + name, cmd.Admission == policy.FirstPartyCommandRead})
		for sub, a := range cmd.SubcommandAdmission {
			lines = append(lines, line{"compound " + name + " " + sub, a == policy.FirstPartyCommandRead})
		}
		for sub, flags := range cmd.SubcommandFlagAdmission {
			for flag, a := range flags {
				lines = append(lines, line{"compound " + name + " " + sub + " " + flag, a == policy.FirstPartyCommandRead})
			}
		}
	}
	mutating, reads := 0, 0
	for i, l := range lines {
		argv := strings.Fields(l.text)
		question := fmt.Sprintf("zzq case%d", i)
		c := askcli.Catalog{SchemaVersion: askcli.CatalogSchemaVersion, Entries: []askcli.Entry{{
			ID: argv[1], Command: argv[1], Line: l.text, Run: true, Summary: "test", Questions: []string{question, question},
		}}}
		runner := &askRecordingRunner{}
		ans := askcli.Ask(c, askcli.NewMatcher(c, nil, nil), question, askcli.Options{Run: true, Admission: admission, Runner: runner})
		if ans.Entry == "" {
			t.Fatalf("%s: did not match its own entry", l.text)
		}
		if l.read {
			reads++
			if len(runner.calls) != 1 {
				t.Errorf("control: read-only %q was not run (%s)", l.text, ans.NotRunReason)
			}
			continue
		}
		mutating++
		if len(runner.calls) != 0 || ans.Ran {
			t.Errorf("ask ran %q, which the registry does not admit as read-only", l.text)
		}
	}
	if mutating < 50 || reads < 20 {
		t.Fatalf("too few lines checked: %d mutating, %d read", mutating, reads)
	}
	t.Logf("checked %d non-read and %d read registry lines", mutating, reads)
}

// Every example question of the real catalog, asked with running allowed:
// whatever ask runs must be admitted as read-only by the registry.
func TestAskRealCatalogRunsOnlyReadOnlyLines(t *testing.T) {
	c, err := askcli.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	catalog := firstPartyCommandCatalog()
	runner := &askRecordingRunner{}
	m := askcli.NewMatcher(c, nil, nil)
	for _, e := range c.Entries {
		for _, q := range e.Questions {
			askcli.Ask(c, m, q, askcli.Options{Run: true, Admission: askcli.CatalogAdmission(catalog), Runner: runner})
		}
	}
	if len(runner.calls) == 0 {
		t.Fatal("control: no example ran at all")
	}
	for _, argv := range runner.calls {
		sub := ""
		if len(argv) > 2 && !strings.HasPrefix(argv[2], "-") {
			sub = argv[2]
		}
		if a, ok := catalog.LookupSubcommandWithFlags(argv[1], sub, argv[2:]); !ok || a != policy.FirstPartyCommandRead {
			t.Errorf("ask ran %v, admitted as %q", argv, a)
		}
	}
}

func TestAskWhereWereWeRunsHandoffShow(t *testing.T) {
	c, err := askcli.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	admission := askcli.CatalogAdmission(firstPartyCommandCatalog())
	for _, question := range []string{"where were we", "What did we decide last time?"} {
		runner := &askRecordingRunner{}
		ans := askcli.Ask(c, askcli.NewMatcher(c, nil, nil), question, askcli.Options{Run: true, Admission: admission, Runner: runner})
		if ans.Command != "compound handoff show" || len(runner.calls) != 1 || strings.Join(runner.calls[0], " ") != "compound handoff show" {
			t.Fatalf("%q: command %q, ran %v", question, ans.Command, runner.calls)
		}
	}
	registry := compoundCommandRegistry()
	if registry["handoff"].SubcommandAdmission["show"] != policy.FirstPartyCommandRead || registry["handoff"].SubcommandAdmission["write"] != policy.FirstPartyCommandGoverned {
		t.Fatalf("handoff admission = %+v", registry["handoff"].FirstPartyCommandSpec)
	}
}

func TestHandoffHelpAndShowNeedNoHome(t *testing.T) {
	t.Setenv("COMPOUND_HOME", filepath.Join(t.TempDir(), "missing"))
	catalog := firstPartyCommandCatalog()
	for _, args := range [][]string{{"--help"}, {"-h"}, {"show"}, {}} {
		if err := catalog.RequireHomeCompatibility("handoff", args); err != nil {
			t.Fatalf("compound handoff %v without a home: %v", args, err)
		}
	}
}
