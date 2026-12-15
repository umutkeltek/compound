package director

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"compound/internal/runattempt"
)

func TestProposeApplyWritesConfinedToProposalSurfaces(t *testing.T) {
	home := seededDirectorHome(t)
	seedDirectorApplyGrant(t, home, directorTestNow)
	seedReviewDebt(t, home, "synthetic-review-debt", "review-debt-01")

	before := snapshotHomeTree(t, home)

	report, err := Propose(home, Options{Apply: true, Now: directorTestNow})
	if err != nil {
		t.Fatal(err)
	}
	if report.ProposalCount != 1 {
		t.Fatalf("expected one proposal so the create-plan surface is exercised: %+v", report)
	}
	if report.RunWorkID == "" || report.RunReceiptID == "" || report.RunTransitionID == "" {
		t.Fatalf("expected an enclosing run envelope so the run-receipt surface is exercised: %+v", report)
	}

	after := snapshotHomeTree(t, home)
	writeSet := diffHomeTree(before, after)
	if len(writeSet) == 0 {
		t.Fatalf("director --apply produced a proposal but wrote nothing; snapshot logic is wrong")
	}

	allowedPrefixes := []string{
		"create-plans/",
		"projections/director/",
		"work/work/",
		"work/leases/",
		"work/action-contexts/",
		"events/",
		"reviews/harness-edit-proposals/",
		"run_attempts/",
		"lock/runattempts.lock",
		"lock/runattempts/",
		"lock/capability-lifecycle-work-admission/",
		"inbox/product-hypotheses/",
	}

	var escaped []string
	for _, rel := range writeSet {
		if !hasAllowedPrefix(rel, allowedPrefixes) {
			escaped = append(escaped, rel)
		}
	}
	if len(escaped) > 0 {
		t.Fatalf("director --apply wrote OUTSIDE the suggestion-only allowlist: %v\nfull write set: %v", escaped, writeSet)
	}

	sawCreatePlan := false
	sawRunReport := false
	sawRunWork := false
	for _, rel := range writeSet {
		switch {
		case strings.HasPrefix(rel, "create-plans/"):
			sawCreatePlan = true
		case strings.HasPrefix(rel, "projections/director/"):
			sawRunReport = true
		case strings.HasPrefix(rel, "work/work/"):
			sawRunWork = true
		}
	}
	if !sawCreatePlan {
		t.Fatalf("expected a create-plan preview write; write set: %v", writeSet)
	}
	if !sawRunReport {
		t.Fatalf("expected a director run report write; write set: %v", writeSet)
	}
	if !sawRunWork {
		t.Fatalf("expected the enclosing run WorkEnvelope write; write set: %v", writeSet)
	}
}

func hasAllowedPrefix(rel string, prefixes []string) bool {
	for _, p := range prefixes {
		if p == "lock/runattempts/" && strings.HasPrefix(rel, p) {
			leaf := strings.TrimPrefix(rel, p)
			if strings.Contains(leaf, "/") || !strings.HasSuffix(leaf, ".lock") {
				continue
			}
			if runattempt.Valid(strings.TrimSuffix(leaf, ".lock")) {
				return true
			}
			continue
		}
		if strings.HasSuffix(p, "/") && strings.HasPrefix(rel, p) {
			return true
		}
		if !strings.HasSuffix(p, "/") && rel == p {
			return true
		}
	}
	return false
}

func TestHasAllowedPrefixTreatsFileEntriesAsExact(t *testing.T) {
	allowed := []string{"run_attempts/", "lock/runattempts.lock", "lock/runattempts/"}
	if !hasAllowedPrefix("lock/runattempts.lock", allowed) {
		t.Fatal("legacy v0.1 compatibility fence must be allowed exactly")
	}
	if !hasAllowedPrefix("lock/runattempts/ratt_20260814T080000Z_deadbeef.lock", allowed) {
		t.Fatal("canonical RunAttempt lock must be allowed")
	}
	for _, rejected := range []string{
		"lock/runattempts.lock.backup",
		"lock/runattempts-legacy.lock",
		"lock/runattempts/not-a-runattempt.lock",
		"lock/runattempts/ratt_20260814T080000Z_deadbeef",
		"lock/runattempts/ratt_20260814T080000Z_deadbeef.lock/nested",
	} {
		if hasAllowedPrefix(rejected, allowed) {
			t.Fatalf("RunAttempt lock allowance admitted invalid leaf %q", rejected)
		}
	}
}

func snapshotHomeTree(t *testing.T, home string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(home, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		out[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot home tree: %v", err)
	}
	return out
}

func diffHomeTree(before, after map[string]string) []string {
	var changed []string
	for rel, hash := range after {
		if prior, ok := before[rel]; !ok || prior != hash {
			changed = append(changed, rel)
		}
	}
	sort.Strings(changed)
	return changed
}
