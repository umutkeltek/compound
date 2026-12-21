package mem

import (
	"fmt"
	"io"
	"regexp"
	"strings"
)

var historyQuestion = regexp.MustCompile(`(?i)\b(history|previously|formerly|replaced|superseded|overturned|earlier (decision|rule|ruling)|prior (decision|rule|ruling))\b`)

type DecisionHistory struct {
	Earlier    Claim
	ReplacedBy string
}

func historyMember(c Claim) bool {
	return c.Visibility == "operational" && c.State != ClaimStateNeedsReview && c.Qualifiers["lifecycle_status"] == "accepted" && HasProtectedOperationalDecisionAuthority(c)
}

func (v *CurrentView) linkedHistory(query string, claims []Claim, limit int) []DecisionHistory {
	var rows []DecisionHistory
	seen := map[string]bool{}
	for _, hit := range claims {
		c, ok := v.byID[hit.ID]
		if !ok || !historyMember(c) || c.Qualifiers["supersedes"] == "" {
			continue
		}
		names := DecisionSupersedesNames([]Claim{c}, nil)
		for _, old := range v.priorDecisions {
			if len(rows) >= limit {
				return rows
			}
			if seen[old.ID] || !(names[old.ID] || names[DecisionCanonicalID(old)]) {
				continue
			}
			if !historyTopicMatch(query, old.Object+" "+c.Object) {
				continue
			}
			rows = append(rows, DecisionHistory{Earlier: cloneCurrentViewClaim(old), ReplacedBy: c.ID})
			seen[old.ID] = true
		}
	}
	return rows
}

func historyTopicMatch(query, objects string) bool {
	words := map[string]bool{}
	for _, w := range tokenizeQuery(query) {
		if len(w) >= 4 {
			words[w] = true
		}
	}
	n := 0
	for _, w := range tokenizeQuery(objects) {
		if words[w] {
			delete(words, w)
			n++
			if n == 2 {
				return true
			}
		}
	}
	return false
}

func (s *Store) QueryForDisplay(text string, k int, eng Engine, readOnly, history bool) (ReadOnlyBreadthQueryResult, []DecisionHistory, error) {
	view, err := s.CurrentView()
	if err != nil {
		return ReadOnlyBreadthQueryResult{}, nil, err
	}
	head := ""
	if !readOnly {
		head = gitSnapshotHeadFromQuery(text)
	}
	result, err := s.queryBreadthFromView(text, k, eng, !readOnly && head == "", view, nil, head)
	if err != nil || head != "" || !(history || historyQuestion.MatchString(text)) {
		return result, nil, err
	}
	return result, view.linkedHistory(text, result.Claims, k), nil
}

func PrintQuery(w io.Writer, text string, claims []Claim, history []DecisionHistory) {
	fmt.Fprintf(w, "# %d breadth hit(s) for %q (relevance-gated)\n", len(claims), text)
	for _, c := range claims {
		fmt.Fprintf(w, "%s.%s = %s  (seq %d, %s)\n", c.Entity, c.Predicate, c.Object, c.Seq, c.Visibility)
		for _, row := range history {
			if row.ReplacedBy == c.ID {
				old := row.Earlier
				fmt.Fprintf(w, "Superseded by %s, history only | %s %s.%s = %s  (seq %d, %s)\n", c.Entity, old.ValidFrom, old.Entity, old.Predicate, strings.Join(strings.Fields(old.Object), " "), old.Seq, old.Visibility)
			}
		}
	}
}
