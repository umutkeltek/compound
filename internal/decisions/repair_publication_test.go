package decisions

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReviewedLifecycleRepairRefusesStaleSourceBeforeAnyWrite(t *testing.T) {
	root, first, second, plan := reviewedRepairFiles(t)
	before, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	newer := repairExampleBody("DEC-0402") + "\nIntervening owner edit.\n"
	writeFile(t, second, newer)
	result, err := ApplyLifecycleRepairPlan(plan, RepairApplyOptions{}, time.Now())
	if err == nil || !strings.Contains(err.Error(), "source revision") || result.Status != "failed" || result.AppliedFields != 0 || len(result.ChangedFiles) != 0 {
		t.Fatalf("stale batch must refuse before any publication: %+v, %v", result, err)
	}
	after, err := os.ReadFile(first)
	if err != nil || string(after) != string(before) {
		t.Fatalf("earlier source was changed by refused batch in %s: %q, %v", root, after, err)
	}
}

func TestReviewedLifecycleRepairRejectsSymlinkedSource(t *testing.T) {
	_, first, second, plan := reviewedRepairFiles(t)
	outside := filepath.Join(t.TempDir(), "external.md")
	writeFile(t, outside, repairExampleBody("DEC-0402"))
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, second); err != nil {
		t.Fatal(err)
	}
	result, err := ApplyLifecycleRepairPlan(plan, RepairApplyOptions{}, time.Now())
	if err == nil || result.Status != "failed" || len(result.ChangedFiles) != 0 {
		t.Fatalf("symlinked source must refuse before any publication: %+v, %v", result, err)
	}
	for _, path := range []string{first, outside} {
		body, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(body), "falsifier:") {
			t.Fatalf("refusal changed source %s: %q, %v", path, body, err)
		}
	}
}

func TestReviewedLifecycleRepairReportsCommittedPrefix(t *testing.T) {
	_, first, second, plan := reviewedRepairFiles(t)
	original := publishRepairSource
	t.Cleanup(func() { publishRepairSource = original })
	publishRepairSource = func(root string, update repairPublication) (bool, error) {
		if update.path == second {
			return false, errors.New("second source lost its publication precondition")
		}
		return original(root, update)
	}
	result, err := ApplyLifecycleRepairPlan(plan, RepairApplyOptions{}, time.Now())
	if err == nil || result.Status != "partial" || result.AppliedFields != 2 || len(result.ChangedFiles) != 1 || result.ChangedFiles[0] != first {
		t.Fatalf("committed prefix was not reported: %+v, %v", result, err)
	}
}

func reviewedRepairFiles(t *testing.T) (root, first, second string, plan LifecycleRepairPlan) {
	t.Helper()
	root = t.TempDir()
	first = filepath.Join(root, "decisions", "DEC-0401.md")
	second = filepath.Join(root, "decisions", "DEC-0402.md")
	writeFile(t, first, repairExampleBody("DEC-0401"))
	writeFile(t, second, repairExampleBody("DEC-0402"))
	var err error
	plan, err = BuildLifecycleRepairPlan(root, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Repairs) != 2 || plan.Repairs[0].SourcePath != first || plan.Repairs[1].SourcePath != second {
		t.Fatalf("unexpected repair order: %+v", plan.Repairs)
	}
	plan.Status = "reviewed"
	return root, first, second, plan
}

func repairExampleBody(id string) string {
	return "---\nid: " + id + "\ntitle: Example decision\nstatus: accepted\n---\n\n# " + id + "\n"
}
