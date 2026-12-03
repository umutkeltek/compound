package tooltopology

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func digestModel() (string, []digestRule) {
	counts := []int{22, 7, 13, 18, 9, 6, 2}
	headings := []string{
		"Standing constraints for agents",
		"How to write to the operator",
		"What agents may do without asking (written once, applies to every agent and harness)",
		"Autonomy",
		"Standing decisions",
		"Who",
		"Standing constraints, continued (hosting)",
	}
	sentence := func(s, r, k int) string {
		return fmt.Sprintf("Rule %d.%d sentence %d says what an agent does when the case comes up, and why it matters to the operator.", s, r, k)
	}
	var b strings.Builder
	var rules []digestRule
	b.WriteString("# Operator model (private — edit this file; served at every session start)\n\n")
	for s, n := range counts {
		b.WriteString("## " + headings[s] + "\n")
		for r := 1; r <= n; r++ {
			var body string
			switch {
			case s == 0 && r == 3:
				body = "No spending outside an approved budget."
			case s == 2 && r == 1:
				body = "Pricing: yes."
			case s == 1 && r == 2:
				body = "Çalışma " + strings.Repeat("ğüşıöç", 40) + " sonu."
			case s == 0 && r == 7:
				var long []string
				for k := 1; k <= 18; k++ {
					long = append(long, sentence(s+1, r, k))
				}
				body = strings.Join(long, " ")
			default:
				k := 1 + (s*7+r*3)%5
				var parts []string
				for i := 1; i <= k; i++ {
					parts = append(parts, sentence(s+1, r, i))
				}
				body = strings.Join(parts, " — ")
			}
			b.WriteString("- " + body + "\n")
			rules = append(rules, digestRule{fmt.Sprintf("%d.%d", s+1, r), body})
		}
		b.WriteString("\n")
	}
	return b.String(), rules
}

type digestRule struct{ address, body string }

const digestRoom = 7570

func TestOperatorModelDigestServesEveryHeadingAndTheOpeningOfEveryRule(t *testing.T) {
	model, rules := digestModel()
	if len(rules) != 77 {
		t.Fatalf("fixture has %d rules, want 77", len(rules))
	}
	firstSentences := 0
	for _, rule := range rules {
		body := rule.body
		if end := strings.Index(body, ". "); end >= 0 {
			body = body[:end+1]
		}
		firstSentences += len(body) + 3
	}
	if firstSentences <= digestRoom {
		t.Fatalf("fixture first sentences are %d bytes; they must be more than the %d-byte room", firstSentences, digestRoom)
	}
	out := renderOperatorModelWithin(model, 0, digestRoom)
	t.Logf("digest %d bytes of %d-byte model, first sentences %d bytes", len(out), len(model), firstSentences)
	if len(out) > digestRoom {
		t.Fatalf("digest is %d bytes, room %d", len(out), digestRoom)
	}
	if !utf8.ValidString(out) {
		t.Fatal("a cut fell inside a character")
	}
	at := 0
	for _, line := range strings.Split(model, "\n") {
		if !strings.HasPrefix(line, "## ") {
			continue
		}
		i := strings.Index(out[at:], "\n"+line+"\n")
		if i < 0 {
			t.Fatalf("heading %q missing or out of order:\n%s", line, out)
		}
		at += i + 1
	}
	var served []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "- ") {
			served = append(served, strings.TrimPrefix(line, "- "))
		}
	}
	if len(served) != len(rules) {
		t.Fatalf("%d rules served, want all %d:\n%s", len(served), len(rules), out)
	}
	longestWhole, shortestCut := 0, 1<<30
	cuts := 0
	for i, rule := range rules {
		body, line := rule.body, served[i]
		mark := "… [" + rule.address + "]"
		if !strings.HasSuffix(line, mark) {
			if line != body {
				t.Fatalf("rule %s: served %q, want the whole rule %q", rule.address, line, body)
			}
			longestWhole = max(longestWhole, len(body))
			continue
		}
		cuts++
		opening := strings.TrimSuffix(line, mark)
		if !strings.HasPrefix(body, opening) || len(opening) < 30 || len(opening) >= len(body) {
			t.Fatalf("rule %s: %q is not an opening of the rule", rule.address, opening)
		}
		shortestCut = min(shortestCut, len(body))
	}
	if cuts == 0 || longestWhole >= shortestCut {
		t.Fatalf("the longest rules are cut first: %d cut, longest whole %d bytes, shortest cut %d bytes", cuts, longestWhole, shortestCut)
	}
	for _, short := range []string{"\n- No spending outside an approved budget.\n", "\n- Pricing: yes.\n"} {
		if !strings.Contains(out, short) {
			t.Fatalf("short rule %q must be served whole", short)
		}
	}
	if !strings.Contains(out, "`compound rules show "+rules[0].address+"` prints that rule whole") ||
		strings.Contains(out, "Not served here") || !strings.HasSuffix(out, "Full text in config/operator-model.md.)") {
		t.Fatalf("closing line must say how to read a cut rule whole and name nothing left out:\n%s", out[len(out)-400:])
	}
}

func TestOperatorModelDigestDropsRulesFromTheEndOnlyPastTheShortestOpenings(t *testing.T) {
	model, _ := digestModel()
	const room = 2500
	out := renderOperatorModelWithin(model, 0, room)
	if len(out) > room || !utf8.ValidString(out) {
		t.Fatalf("digest is %d bytes, room %d", len(out), room)
	}
	for _, line := range strings.Split(model, "\n") {
		if strings.HasPrefix(line, "## ") && !strings.Contains(out, "\n"+line+"\n") {
			t.Fatalf("heading %q lost:\n%s", line, out)
		}
	}
	if !strings.Contains(out, "\n- Rule 1.1 sentence 1") || !strings.Contains(out, "Not served here, for lack of room: rules ") ||
		!strings.Contains(out, "7.1-7.2. ") {
		t.Fatalf("first rules stay and the rules left out are named:\n%s", out)
	}
}

func TestOperatorModelWithinRoomServesAFittingFileAsWritten(t *testing.T) {
	model := "# Rules\n\n## First\n- one\n\n<!-- a note -->\n## Second\n- two\n"
	out := renderOperatorModelWithin(model, 0, 500)
	if out != operatorModelHeader+"\n"+strings.TrimRight(model, "\n") {
		t.Fatalf("a fitting file must be served as written:\n%s", out)
	}
}

func TestOperatorModelDigestServesPastARuleThatShortensTheList(t *testing.T) {
	long := func(s, r int) string {
		return fmt.Sprintf("- Rule %d.%d says what an agent does when the case comes up, and why it matters to the operator.\n", s, r)
	}
	var b strings.Builder
	b.WriteString("# Rules\n\n## One\n")
	for r := 1; r <= 4; r++ {
		b.WriteString(long(1, r))
	}
	b.WriteString("\n## Two\n- x\n\n## Three\n")
	for r := 1; r <= 4; r++ {
		b.WriteString(long(3, r))
	}
	model := b.String()
	lines, rules := parseOperatorModel(model)
	if len(rules) != 9 {
		t.Fatalf("fixture has %d rules, want 9", len(rules))
	}
	withX := renderRuleOpenings(lines, rules, operatorRuleMinOpening, 5, 0)
	withoutX := renderRuleOpenings(lines, rules, operatorRuleMinOpening, 4, 0)
	if len(withoutX) <= len(withX) {
		t.Fatalf("fixture: leaving rule 2.1 out must cost more (%d) than serving it (%d)", len(withoutX), len(withX))
	}
	if got := renderOperatorModelWithin(model, 0, len(withX)); got != withX {
		t.Fatalf("with room for rules 1.1-2.1, they are served:\n%s\nwant:\n%s", got, withX)
	}
}
