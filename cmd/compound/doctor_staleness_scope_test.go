package main

import (
	"strings"
	"testing"

	"compound/internal/doctor"
)

func TestDoctorStalenessOutsideCompoundCheckoutIsNotAWarning(t *testing.T) {
	rep := doctorReport{BinaryStaleness: doctor.BinaryStalenessReport{Relation: doctor.RelationNotApplicable}}
	for _, w := range rep.warningStrings() {
		if strings.Contains(w, "binary staleness") {
			t.Fatalf("a folder that is not a Compound checkout must not warn about binary staleness, got %q", w)
		}
	}
	for _, p := range rep.problemStrings() {
		if strings.Contains(p, "binary") {
			t.Fatalf("not-applicable staleness must not be a problem, got %q", p)
		}
	}
}
