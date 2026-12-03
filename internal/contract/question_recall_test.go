package contract

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"compound/internal/tooltopology"
)

func TestRecallQuestionFindsTheRuleByNumberAndTheNoteThatHoldsTheRuling(t *testing.T) {
	f := newTreeFixture(t, treeTestConfig)
	writeTreeFile(t, filepath.Join(f.home, "config", "operator-model.md"),
		"# Operator model\n\n## Standing constraints for agents\n- Pricing needs a recorded decision.\n"+
			"- An agent may click Allow on a permission window for a program agents run; an unknown program is left and reported.\n\n"+
			"## What agents may do without asking (applies to every agent and every harness)\n- App pricing: yes.\n")
	f.note(t, "store-rejection-act-first-20261201.md", "when the store rejects a release, agents act first and ask only when needed", "")
	f.note(t, "disk-full-20261101.md", "the disk was full on the home server", "")
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

	got := RecallQuestion(f.home, "may an agent click Allow on a permission window", now)
	if len(got.Rules) == 0 || got.Rules[0].Address != "1.2" || got.Rules[0].Heading != "Standing constraints for agents" {
		t.Fatalf("rule = %+v", got.Rules)
	}

	got = RecallQuestion(f.home, "what should agents do when the store rejects a release", now)
	if len(got.Notes) == 0 || got.Notes[0].Path != filepath.Join(f.notes, "store-rejection-act-first-20261201.md") {
		t.Fatalf("notes = %+v", got.Notes)
	}
	if len(got.Rules) != 0 {
		t.Fatalf("no rule shares the question's words; heading words matched: %+v", got.Rules)
	}

	if got := RecallQuestion(f.home, "what is the weather in paris tomorrow", now); !got.Empty() {
		t.Fatalf("an unrelated question recalls nothing: %+v", got)
	}
	if got := RecallQuestion(filepath.Join(f.home, "missing"), "may an agent click allow", now); !got.Empty() {
		t.Fatalf("a home without rules or notes recalls nothing: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(f.home, "observed")); err == nil {
		t.Fatal("recall must write nothing")
	}
}

func TestRuleAddressPrefersTheRuleUnderTheMatchedHeading(t *testing.T) {
	rules := tooltopology.OperatorRules("## A\n- Releases ship on Friday. Never push to main directly.\n## B\n- Never push to main directly.\n")
	cases := []struct{ heading, part, want string }{
		{"B", "Never push to main directly.", "2.1"},
		{"A", "Never push to main directly.", "1.1"},
		{"A", "Releases ship on Friday.", "1.1"},
		{"gone", "Never push to main directly.", "1.1"},
		{"B", "Not in any rule.", ""},
	}
	for _, c := range cases {
		if got := ruleAddress(rules, c.heading, c.part); got != c.want {
			t.Errorf("ruleAddress(%q, %q) = %q, want %q", c.heading, c.part, got, c.want)
		}
	}
}
