package contract

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/finding"
)

const briefGoldenPath = "testdata/orient_brief_no_knowledge.golden"

func briefGoldenRecall() *OrientBriefRecall {
	recall := &OrientBriefRecall{MeaningOff: "Meaning match off (no meaning index yet; `compound memory meaning-index` builds it); word match only.", More: 4}
	for i := 0; i < 3; i++ {
		recall.Decisions = append(recall.Decisions, BriefMemoryItem{Ref: fmt.Sprintf("dec-example-%d", i), Text: strings.Repeat(fmt.Sprintf("decision %d keeps the lantern release notes short and plain; ", i), 7)})
		recall.Rules = append(recall.Rules, BriefMemoryItem{Ref: fmt.Sprintf("rule-%d", i), Text: strings.Repeat(fmt.Sprintf("rule %d says no spending without a budget; ", i), 9)})
		recall.Lessons = append(recall.Lessons, BriefMemoryItem{Ref: fmt.Sprintf("claim_lesson%d", i), Text: strings.Repeat(fmt.Sprintf("lesson %d check the shelf first; ", i), 9), AgentJudged: i == 2})
	}
	for i := 0; i < 6; i++ {
		recall.Notes = append(recall.Notes, BriefNote{Dir: fmt.Sprintf("/notes/shelf-%d", i%2), File: fmt.Sprintf("note-%d.md", i), Line: strings.Repeat(fmt.Sprintf("note %d on lantern release ", i), 8), DirOrder: i % 2})
	}
	recall.Problems = []string{"Notes folder unreadable: example problem"}
	return recall
}

type briefGoldenCase struct {
	name string
	in   OrientBriefInput
	out  string
}

func briefGoldenCases(t *testing.T) []briefGoldenCase {
	t.Helper()
	pack := briefTestPack()
	capped := OrientBriefInput{Input: Input{Harness: "codex", Cwd: "/work/example-lantern", Task: "prepare the lantern release notes", RepoKind: "product"}, Pack: pack, FullCommand: "compound orient --harness codex --task 'prepare the lantern release notes'", Now: briefTestNow, Recall: briefGoldenRecall()}
	over := capped
	overRecall := briefGoldenRecall()
	for i := 3; i < 7; i++ {
		overRecall.Decisions = append(overRecall.Decisions, BriefMemoryItem{Ref: fmt.Sprintf("dec-example-%d", i), Text: strings.Repeat(fmt.Sprintf("decision %d keeps the shelf labels in two locales; ", i), 8)})
		overRecall.Lessons = append(overRecall.Lessons, BriefMemoryItem{Ref: fmt.Sprintf("claim_lesson%d", i), Text: strings.Repeat(fmt.Sprintf("lesson %d label each copy; ", i), 10)})
		overRecall.Rules = append(overRecall.Rules, BriefMemoryItem{Ref: fmt.Sprintf("rule-%d", i), Text: strings.Repeat(fmt.Sprintf("rule %d keeps prices; ", i), 14)})
	}
	over.Recall = overRecall
	small := capped
	small.Recall = &OrientBriefRecall{Lessons: []BriefMemoryItem{{Ref: "claim_one", Text: "label each copy"}}}
	home := t.TempDir()
	if _, err := finding.Record(home, finding.Finding{Topic: "lantern release", Body: "the lantern release notes ship in two locales"}, briefTestNow); err != nil {
		t.Fatal(err)
	}
	loaded := LoadOrientBriefRecallWith(home, capped.Input, pack, briefTestNow, nil, nil)
	fromHome := capped
	fromHome.HomePath, fromHome.Recall = home, &loaded
	var out []briefGoldenCase
	for _, c := range []briefGoldenCase{{name: "capped", in: capped}, {name: "over", in: over}, {name: "small", in: small}, {name: "home", in: fromHome}} {
		c.out = strings.ReplaceAll(RenderOrientBrief(c.in), home, "<home>")
		out = append(out, c)
	}
	return out
}

func TestOrientBriefWithoutKnowledgeIsByteForByteUnchanged(t *testing.T) {
	var b strings.Builder
	for _, c := range briefGoldenCases(t) {
		fmt.Fprintf(&b, "=== %s (%d bytes)\n%s", c.name, len(c.out), c.out)
	}
	got := b.String()
	if os.Getenv("COMPOUND_BRIEF_GOLDEN_WRITE") == "1" {
		if err := os.MkdirAll(filepath.Dir(briefGoldenPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(briefGoldenPath, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(briefGoldenPath)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("a brief with no knowledge notes changed:\n--- got\n%s\n--- want\n%s", got, want)
	}
	if cases := briefGoldenCases(t); len(cases[1].out) < 5800 || strings.Count(cases[1].out, "- Lesson:") >= 6 {
		t.Fatalf("the over fixture must reach the size cap fitting (%d bytes):\n%s", len(cases[1].out), cases[1].out)
	}
}
