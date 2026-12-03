package tooltopology

import (
	"strings"
	"testing"
)

func TestOperatorRulesNumberBySectionAndKeepContinuationLines(t *testing.T) {
	model := "# Title\nintro paragraph\n## A\n- one\n  more of one\n1. two\n\n<!-- skip\n- not a rule\n-->\n## B\n* three\n### sub\n- four\n"
	var got []string
	for _, rule := range OperatorRules(model) {
		got = append(got, rule.Address()+"="+rule.Body())
	}
	want := []string{"0.1=intro paragraph", "1.1=one more of one", "1.2=two", "2.1=three", "2.2=four"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("rules = %q, want %q", got, want)
	}
}
