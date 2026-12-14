package reviewartifact

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/home"
)

func archiveKindTestLine(id, operation, kind, original string) string {
	return fmt.Sprintf(`{"schema_version":%q,"id":%q,"operation":%q,"created_at":"2026-07-02T11:55:32Z","kind":%q,"status":"judged","original_path":%q,"archive_path":"archives/operational/files/%s","size":1,"sha256":"00"}`,
		home.OperationalArchiveSchemaVersion, id, operation, kind, original, original)
}

func TestQueueNormalisesExtraPathsWhenAnyArchiveEntryIsActive(t *testing.T) {
	cases := []struct {
		name    string
		index   []string
		trimmed bool
	}{
		{name: "no index"},
		{name: "empty index", index: []string{}},
		{name: "only restored entries", index: []string{
			archiveKindTestLine("oparch_r", "archived", "review", "reviews/other/r.json"),
			archiveKindTestLine("oparch_r", "restored", "review", "reviews/other/r.json"),
			archiveKindTestLine("oparch_w", "archived_pending", "work", "work/items/w.json"),
			archiveKindTestLine("oparch_w", "archived_rolled_back", "work", "work/items/w.json"),
		}},
		{name: "only an active work entry", trimmed: true, index: []string{
			archiveKindTestLine("oparch_w", "archived", "work", "work/items/w.json"),
		}},
		{name: "only an active memory entry", trimmed: true, index: []string{
			archiveKindTestLine("oparch_m", "archived", "memory-candidate", "inbox/m/1.json"),
			archiveKindTestLine("oparch_r", "archived", "review", "reviews/other/r.json"),
			archiveKindTestLine("oparch_r", "restored", "review", "reviews/other/r.json"),
		}},
		{name: "active review entry elsewhere", trimmed: true, index: []string{
			archiveKindTestLine("oparch_r", "archived", "review", "reviews/other/r.json"),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			homePath := filepath.Join(t.TempDir(), ".compound")
			if err := home.Init(homePath, "test", malformedQueueTestNow); err != nil {
				t.Fatal(err)
			}
			const area = "fixture-area"
			if _, err := Write(homePath, area, "review_side", map[string]any{
				"id":     "review_side",
				"status": "review_required",
			}, "  ", "# Side\n"); err != nil {
				t.Fatal(err)
			}
			sidecar := filepath.Join(homePath, "reviews", area, "review_side.note ")
			if err := os.WriteFile(sidecar, []byte("note"), 0o644); err != nil {
				t.Fatal(err)
			}
			indexPath := home.OperationalArchiveIndexPath(homePath)
			if err := os.Remove(indexPath); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if tc.index != nil {
				if err := os.MkdirAll(filepath.Dir(indexPath), 0o755); err != nil {
					t.Fatal(err)
				}
				body := strings.Join(tc.index, "\n")
				if body != "" {
					body += "\n"
				}
				if err := os.WriteFile(indexPath, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want := sidecar
			if tc.trimmed {
				want = strings.TrimSpace(sidecar)
			}
			for _, run := range []struct {
				name    string
				listing *queueDirListing
			}{{"listing", newQueueDirListing()}, {"reference", nil}} {
				report, err := queue(homePath, QueueOptions{}, malformedQueueTestNow, run.listing)
				if err != nil {
					t.Fatal(err)
				}
				if len(report.Items) != 1 {
					t.Fatalf("%s: %d items", run.name, len(report.Items))
				}
				if got := report.Items[0].ExtraPaths; len(got) != 1 || got[0] != want {
					t.Fatalf("%s: extra paths = %q, want [%q]", run.name, got, want)
				}
			}
		})
	}
}
