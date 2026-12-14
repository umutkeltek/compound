package reviewartifact

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/home"
)

func TestArchivedQueueItemsExtraPathsMatchFullScan(t *testing.T) {
	homePath := filepath.Join(t.TempDir(), "home")
	var entries []home.OperationalArchiveEntry
	areas := []string{"capability-evaluation-intake", "panel-verdicts", "capability-evaluation-intake/nested"}
	for a, area := range areas {
		for i := 0; i < 10; i++ {
			stem := fmt.Sprintf("review_arch_%02d", i)
			archived := fmt.Sprintf("archives/operational/files/%d/%s/%s.json", a, area, stem)
			path := filepath.Join(homePath, filepath.FromSlash(archived))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"id":%q,"status":"open"}`, stem)), 0o644); err != nil {
				t.Fatal(err)
			}
			entries = append(entries, home.OperationalArchiveEntry{Kind: "review", Status: "archived", OriginalPath: "reviews/" + area + "/" + stem + ".json", ArchivePath: archived})
			for j, suffix := range []string{".md", ".preimage", ".apply.json", "x.md", ".work-binding.json"} {
				if (i+j+a)%3 == 0 {
					continue
				}
				kind := "review"
				if (i+j)%4 == 0 {
					kind = "work"
				}
				entries = append(entries, home.OperationalArchiveEntry{
					Kind:         kind,
					OriginalPath: "reviews/" + area + "/" + stem + suffix,
					ArchivePath:  fmt.Sprintf("archives/operational/files/%d/%s/%s%s", (i+j)%2, area, stem, suffix),
				})
			}
		}
	}
	entries = append(entries,
		home.OperationalArchiveEntry{Kind: "memory-candidate", OriginalPath: "reviews/panel-verdicts/review_arch_01.preimage", ArchivePath: "archives/operational/files/mc/review_arch_01.preimage"},
		home.OperationalArchiveEntry{Kind: "work", OriginalPath: "work/items/review_arch_02.json", ArchivePath: "archives/operational/files/work/review_arch_02.json"},
	)
	fullByOriginal := map[string]home.OperationalArchiveEntry{}
	for _, entry := range entries {
		fullByOriginal[entry.OriginalPath] = entry
	}
	for _, area := range []string{"", "capability-evaluation-intake", "panel-verdicts"} {
		items, warnings, err := archivedQueueItems(homePath, area, entries)
		if err != nil {
			t.Fatal(err)
		}
		if len(warnings) != 0 {
			t.Fatalf("warnings: %q", warnings)
		}
		if len(items) < 10 {
			t.Fatalf("area %q: %d items", area, len(items))
		}
		attached := 0
		for _, item := range items {
			rel := "reviews/" + item.Area + "/" + item.ID + ".json"
			want := archivedReviewExtraPaths(entries, fullByOriginal, homePath, rel)
			if strings.Join(item.ExtraPaths, "\n") != strings.Join(want, "\n") {
				t.Fatalf("area %q item %s/%s extras differ\ngot:  %q\nwant: %q", area, item.Area, item.ID, item.ExtraPaths, want)
			}
			if len(want) > 0 {
				attached++
			}
		}
		if attached*2 < len(items) {
			t.Fatalf("area %q: fixture attached extras to only %d of %d items", area, attached, len(items))
		}
	}
}
