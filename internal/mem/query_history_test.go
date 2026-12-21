package mem

import (
	"bytes"
	"strings"
	"testing"
)

func TestHistoryRequiresALinkAndKeepsSupersededRulesOutOfCurrentRecall(t *testing.T) {
	store := newStore(t)
	prior := stampedDecision("old", "prior", "")
	prior.Object = "Retire the copper lantern."
	replacement := stampedDecision("new", "later", "decision://prior,private,untrusted")
	replacement.Object = "Use the copper lantern at dusk."
	private := stampedDecision("private", "private", "")
	private.Visibility = "private"
	generic := stampedDecision("untrusted", "untrusted", "")
	delete(generic.Qualifiers, OperationalDecisionAuthorityQualifier)
	for i, c := range []Claim{prior, private, generic, replacement} {
		c.Entity = "decision:" + DecisionCanonicalID(c)
		c.Predicate = "decided"
		if c.Visibility == "" {
			c.Visibility = "operational"
		}
		c.Seq = int64(i + 1)
		if err := appendJSONL(store.claimsLog(), c); err != nil {
			t.Fatal(err)
		}
	}
	for text, want := range map[string]int{"copper lantern": 0, "what replaced the copper lantern rule": 1, "history of copper mines": 0} {
		r, history, err := store.QueryForDisplay(text, 5, &LexicalEngine{}, true, false)
		if err != nil || len(history) != want {
			t.Fatalf("%s: history=%+v err=%v", text, history, err)
		}
		for _, c := range r.Claims {
			if c.ID == prior.ID {
				t.Fatal("superseded rule in current results")
			}
		}
		if want > 0 {
			if history[0].ReplacedBy != replacement.ID || history[0].Earlier.ID != prior.ID {
				t.Fatal(history)
			}
			var buf bytes.Buffer
			PrintQuery(&buf, text, r.Claims, history)
			if !strings.Contains(buf.String(), "Superseded by decision:later, history only") || strings.Index(buf.String(), replacement.Object) > strings.Index(buf.String(), prior.Object) {
				t.Fatal(buf.String())
			}
		}
	}
}
