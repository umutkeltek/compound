package ask

import (
	"strings"
	"testing"
)

// Invented names only: this repository is public, so tests never carry the
// operator's real app or machine names.
var testNames = []Name{
	{ID: "product:lantern-ledger", Kind: KindProduct, Spellings: []string{"product:lantern_ledger", "Lantern Ledger"}},
	{ID: "product:quill", Kind: KindProduct, Spellings: []string{"Quill Notes"}},
	{ID: "host:boxcar", Kind: KindMachine, Spellings: []string{"boxcar", "gpu-box"}},
	{ID: "guest:vault-vm", Kind: KindMachine, Spellings: []string{"vault-vm"}},
	{ID: "worker", Kind: KindDoor},
	{ID: "browser", Kind: KindDoor},
}

func testMatcher(t *testing.T) (Catalog, *Matcher) {
	t.Helper()
	c, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	return c, NewMatcher(c, NewNameIndex(testNames), nil)
}

// Every example question must lead back to its own entry, or the catalog is
// ambiguous and the entry is unreachable by its own words.
func TestEveryCatalogExampleMatchesItsOwnEntry(t *testing.T) {
	c, m := testMatcher(t)
	fill := strings.NewReplacer("<product>", "Lantern Ledger", "<machine>", "boxcar", "<thing>", "gpu-box")
	for _, e := range c.Entries {
		for _, q := range e.Questions {
			got := m.Match(fill.Replace(q))
			if !got.Hit() || got.Best.ID != e.ID {
				t.Errorf("example %q of %s matched %+v", q, e.ID, got.Top)
			}
		}
	}
}

// Questions agents really missed (shortcomings interview, 11-17), worded the
// way an agent would ask, not copied from the catalog.
func TestParaphrasedQuestionsReachTheRightCommand(t *testing.T) {
	_, m := testMatcher(t)
	cases := []struct{ question, want string }{
		{"how much did Lantern Ledger make in the last 7 days", "product.growth"},
		{"lantern-ledger sales this week?", "product.growth"},
		{"what did the apps earn this week", "product.growth-all"},
		{"which launchd jobs are scheduled", "schedule.list"},
		{"any cron jobs failing?", "schedule.doctor"},
		{"how long are logs retained", "retention.classes"},
		{"can I ssh to boxcar", "system.depends"},
		{"is vault-vm reachable", "system.depends"},
		{"what stops working if vault-vm goes down", "system.impact"},
		{"what depends on gpu-box", "system.impact"},
		{"what does quill depend on", "system.depends"},
		{"where is Quill Notes hosted", "system.depends"},
		{"how do I deploy lantern_ledger", "product.where"},
		{"which grants let agents act without asking", "policy.standing-grants"},
		{"which local models are loaded right now", "local-models"},
		{"is the dashboard up", "console"},
		{"find an old chat about pricing", "memory.search"},
		{"is the worker up", "doors.show"},
		{"how much free disk is there", "doors.show"},
		{"which decisions wait for the operator", "attention"},
		{"what are the seats doing", "executors"},
		{"what permission mode do harnesses run in", "harness.permission-mode"},
		{"where were we?", "handoff.show"},
		{"what did we decide in the last session", "handoff.show"},
		{"what is still left to do here", "handoff.show"},
		{"what did the last session do", "receipt"},
		{"is there a saved note for this folder", "handoff.show"},
		{"what did we decide last time", "handoff.show"},
		{"turn off compound", "hook.uninstall"},
		{"uninstall compound", "hook.uninstall"},
		{"remove compound", "hook.uninstall"},
		{"how do I turn Compound off", "hook.uninstall"},
		{"turn compound on again", "init.connect"},
		{"connect compound again", "init.connect"},
		{"remember this decision for next time", "rules.add"},
	}
	for _, tc := range cases {
		got := m.Match(tc.question)
		if got.Best != nil {
			t.Logf("%.3f %-26s %q", got.Best.Score, got.Best.ID, tc.question)
		}
		if !got.Hit() || got.Best.ID != tc.want {
			t.Errorf("%q: want %s, got %+v (terms %v)", tc.question, tc.want, got.Top, got.Terms)
		}
	}
}

func TestOffTopicQuestionsAreMisses(t *testing.T) {
	_, m := testMatcher(t)
	for _, q := range []string{
		"what is the weather in paris tomorrow",
		"write me a poem about cats",
		"how do I cook rice",
		"what is the capital of france",
		"translate good morning into spanish",
		"who won the football match",
		"",
		"the",
	} {
		got := m.Match(q)
		if got.Best != nil {
			t.Logf("%.3f %-26s %q", got.Best.Score, got.Best.ID, q)
		}
		if got.Hit() {
			t.Errorf("%q should miss, matched %s at %.3f", q, got.Best.ID, got.Best.Score)
		}
	}
}

// One name, every spelling: separators, joined words, case and the id itself.
func TestNameSpellingsAreOneName(t *testing.T) {
	idx := NewNameIndex(testNames)
	for _, q := range []string{
		"what did lantern-ledger sell",
		"what did lanternledger sell",
		"what did Lantern Ledger sell",
		"what did LANTERN_LEDGER sell",
		"what did product:lantern_ledger sell",
		"what did LanternLedger sell",
	} {
		found, _, _ := idx.find(strings.Fields(normalize(q)))
		if len(found) != 1 || found[0].ID != "product:lantern-ledger" || found[0].Kind != KindProduct {
			t.Errorf("%q: found %+v, want product:lantern-ledger once", q, found)
		}
	}
	// A name never matches inside an unrelated word, and short spellings
	// are ignored.
	short := NewNameIndex([]Name{{ID: "product:ab", Kind: KindProduct, Spellings: []string{"ab"}}})
	if found, _, _ := short.find(strings.Fields(normalize("what about the lab tab"))); len(found) != 0 {
		t.Errorf("short name matched: %+v", found)
	}
}

func TestSlotIsFilledFromTheNameAndOrderMatters(t *testing.T) {
	c, m := testMatcher(t)
	got := m.Match("what breaks if vault-vm goes down")
	if !got.Hit() || got.Best.ID != "system.impact" {
		t.Fatalf("got %+v", got.Top)
	}
	e, _ := c.Entry(got.Best.ID)
	argv, ok := fillSlot(e, got.Names)
	if !ok || strings.Join(argv, " ") != "compound system impact guest:vault-vm" {
		t.Fatalf("argv = %v ok=%v", argv, ok)
	}
	// Without a name the slot stays a readable placeholder and the line is
	// reported as not complete.
	argv, ok = fillSlot(e, nil)
	if ok || strings.Join(argv, " ") != "compound system impact <thing>" {
		t.Fatalf("argv = %v ok=%v", argv, ok)
	}
}

func TestPrivateAliasesReachTheirEntry(t *testing.T) {
	c, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	q := "zork frobnicate quux"
	if NewMatcher(c, nil, nil).Match(q).Hit() {
		t.Fatal("control: nonsense must miss without the private alias")
	}
	m := NewMatcher(c, nil, []PrivateAlias{{Entry: "schedule.list", Phrases: []string{"zork frobnicate quux"}}})
	if got := m.Match(q); !got.Hit() || got.Best.ID != "schedule.list" {
		t.Fatalf("got %+v", got.Top)
	}
}

func TestKnowledgeQuestionsReachFindingRecall(t *testing.T) {
	c, m := testMatcher(t)
	for _, q := range []string{
		"what do we know about Lantern Ledger customers",
		"what did we try before for Quill Notes and what happened",
		"what have we learned about lantern-ledger buyers",
	} {
		got := m.Match(q)
		if !got.Hit() || got.Best.ID != "finding.knowledge" {
			t.Errorf("%q: want finding.knowledge, got %+v (terms %v)", q, got.Top, got.Terms)
		}
	}
	got := m.Match("what do we know about Lantern Ledger buyers")
	e, _ := c.Entry("finding.knowledge")
	argv, ok := fillSlot(e, got.Names)
	if !ok || !strings.Contains(strings.Join(argv, " "), "--product product:lantern-ledger") {
		t.Fatalf("argv = %v ok=%v", argv, ok)
	}
}

func TestKnowledgeEntryNeedsAProductOrPrintsTheTaskOnlyLine(t *testing.T) {
	c, m := testMatcher(t)
	for _, q := range []string{"evidence", "what happened", "learned"} {
		if got := m.Match(q); got.Hit() && got.Best.ID == "finding.knowledge" {
			t.Errorf("%q must not reach finding.knowledge without a product", q)
		}
	}
	ans := Ask(c, m, "what do we know about our buyers", Options{})
	if ans.Entry != "finding.knowledge" || ans.Command != `compound finding recall --task "<question>"` {
		t.Fatalf("no product named: entry %q command %q", ans.Entry, ans.Command)
	}
	ans = Ask(c, m, "what do we know about Lantern Ledger buyers", Options{})
	if ans.Command != `compound finding recall --task "<question>" --product product:lantern-ledger` {
		t.Fatalf("product named: command %q", ans.Command)
	}
}
