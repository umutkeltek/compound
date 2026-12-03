package contract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/envelope"
)

const briefRuleWholeNote = "read the whole rule with `compound rules show`)"

func briefMemoryForRules(t *testing.T, rules, task string) []string {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config", "operator-model.md"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	items, _, problems := briefRules(home, briefQueryTokens(Input{Task: task}), briefSemantic{})
	if len(problems) > 0 || len(items) == 0 {
		t.Fatalf("no rule matched %q: %v %v", task, items, problems)
	}
	var lines []string
	for _, line := range orientBriefMemory(Input{Task: task}, envelope.ContextPack{}, OrientBriefRecall{Rules: items}) {
		if strings.HasPrefix(line, "- Rule") {
			lines = append(lines, strings.TrimPrefix(line, "- "))
		}
	}
	return lines
}

func TestABriefRuleThatIsCutSaysSoAndWhereTheWholeRuleIs(t *testing.T) {
	rule := "Publish the weekly report on sales, support and the open questions of the week " + strings.Repeat("with every table, chart and note the team adds during the week ", 6) + "to the private preview only; ask me before public release"
	lines := briefMemoryForRules(t, "## Done without asking\n- "+rule+"\n", "publish the weekly report")
	if len(lines) != 1 {
		t.Fatalf("want one rule line, got %q", lines)
	}
	line := lines[0]
	if strings.Contains(line, "ask me before public release") {
		t.Fatalf("the test rule must be too long to fit: %q", line)
	}
	if !strings.HasSuffix(line, "… (cut: "+briefRuleWholeNote) {
		t.Fatalf("a cut rule must end with a visible cut mark and how to read the whole rule:\n%q", line)
	}
	if len(line) > briefRuleLineMax {
		t.Fatalf("the cut line is %d bytes, over %d", len(line), briefRuleLineMax)
	}
}

func TestABriefRuleServedInPartsMarksEachPartThatLeavesTheRestOut(t *testing.T) {
	rule := "Publish the weekly report on sales every Friday morning from the shared folder. Check the weekly report numbers against last week and fix any mistakes you find first. " +
		"Keep the charts and the summary of the weekly report on one page. Send it to the private preview only and ask me before public release."
	lines := briefMemoryForRules(t, "## Done without asking\n- "+rule+"\n", "publish the weekly report on sales")
	partial := 0
	for _, line := range lines {
		if strings.Contains(line, "ask me before public release") {
			continue
		}
		partial++
		if !strings.HasSuffix(line, " (one part of a longer rule: "+briefRuleWholeNote) {
			t.Fatalf("a part of a rule served without its restriction must say so:\n%q", line)
		}
	}
	if partial == 0 {
		t.Fatalf("the test needs a part served without the restriction: %q", lines)
	}
}

func TestABriefRuleThatFitsIsQuotedExactly(t *testing.T) {
	lines := briefMemoryForRules(t, "## Ask me first\n- Deleting files that existed before this chat.\n", "delete the old files that existed before")
	if len(lines) != 1 || lines[0] != "Rule (Ask me first): Deleting files that existed before this chat." {
		t.Fatalf("a rule that fits must be quoted exactly: %q", lines)
	}
}

// A part of a longer rule whose line is too long for the long "one part" note
// but short enough for a short one used to crash the whole brief: the cut point
// was computed past the end of the line (found 2026-12-02, a 352-byte line).
func TestABriefRulePartNearTheLineLimitIsServedWhole(t *testing.T) {
	const prefix = "Rule (Standing rules): "
	for size := briefRuleLineMax - 110; size <= briefRuleLineMax+30; size++ {
		text := strings.Repeat("x", size-len(prefix)-len(" end"))
		item := BriefMemoryItem{Heading: "Standing rules", Text: text + " end", Part: true}
		line := briefRuleQuote(item)
		if len(line) > briefRuleLineMax {
			t.Fatalf("size %d: the line is %d bytes, over %d", size, len(line), briefRuleLineMax)
		}
		if !strings.HasSuffix(line, briefRuleWholeNote) {
			t.Fatalf("size %d: a part must say where the whole rule is:\n%q", size, line)
		}
		fits := size+len(" (a part: ")+len(briefRuleWholeNote) <= briefRuleLineMax
		if fits && (!strings.Contains(line, " end (") || strings.Contains(line, "… (cut: ")) {
			t.Fatalf("size %d: a part that fits must be served whole and not called cut:\n%q", size, line)
		}
		if !fits && !strings.HasSuffix(line, "… (cut: "+briefRuleWholeNote) {
			t.Fatalf("size %d: a part that does not fit must carry the cut mark:\n%q", size, line)
		}
	}
}
