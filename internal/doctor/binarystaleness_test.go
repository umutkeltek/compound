package doctor

import (
	"testing"
)

func fakeAncestor(parent, child string) (bool, error) {
	if parent == "" || child == "" {
		return false, nil
	}
	if parent == child {
		return false, nil
	}
	if parent == "bbbb" && (child == "dddd" || child == "cccc") {
		return true, nil
	}
	return false, nil
}

func TestBinaryStalenessFalsifier(t *testing.T) {
	cases := []struct {
		name         string
		installedSHA string
		targetTip    string
		wantStale    bool
		wantRelation Relation
	}{
		{
			name:         "installed equals target tip — fresh, not stale",
			installedSHA: "bbbb",
			targetTip:    "bbbb",
			wantStale:    false,
			wantRelation: RelationEqual,
		},
		{
			name:         "installed is strict ancestor of target tip — STALE (RED case)",
			installedSHA: "bbbb",
			targetTip:    "dddd",
			wantStale:    true,
			wantRelation: RelationAncestor,
		},
		{
			name:         "installed descends from target tip — fresh, not stale",
			installedSHA: "cccc",
			targetTip:    "bbbb",
			wantStale:    false,
			wantRelation: RelationDescendant,
		},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			got := RelateSHAs(c.installedSHA, c.targetTip, fakeAncestor)
			if got != c.wantRelation {
				t.Fatalf("RelateSHAs(%q,%q) = %q, want %q", c.installedSHA, c.targetTip, got, c.wantRelation)
			}
			report := BinaryStalenessReport{
				InstalledSHA: c.installedSHA,
				TargetTip:    c.targetTip,
				Relation:     got,
				Stale:        got == RelationAncestor,
			}
			if report.Stale != c.wantStale {
				t.Fatalf("report.Stale = %v, want %v (relation=%q)", report.Stale, c.wantStale, got)
			}
			if report.InstalledSHA != c.installedSHA {
				t.Errorf("InstalledSHA lost: got %q", report.InstalledSHA)
			}
			if report.TargetTip != c.targetTip {
				t.Errorf("TargetTip lost: got %q", report.TargetTip)
			}
		})
	}
}
