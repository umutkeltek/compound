package contract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/decisions"
	"compound/internal/mem"
)

func writeNote(t *testing.T, dir, file, name, description, body string) {
	t.Helper()
	text := "---\nname: " + name + "\ndescription: " + description + "\nmetadata:\n  type: project\n  modified: 2026-03-01T10:00:00Z\n---\n\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The brief serves the operator's recorded words for the task, a lesson that
// matches it, and the matching note from a configured folder and from the
// checkout's own folder. An unrelated note, an unrelated lesson and the
// index file stay out, and the cap holds.
func TestOrientBriefServesHisDecisionsLessonsAndMatchingNotes(t *testing.T) {
	home := t.TempDir()
	store, err := mem.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	ruling, err := decisions.Record(store, home, decisions.RecordInput{
		Kind: decisions.KindRuling, ID: "example-backups-ruling", ReviewedBy: "operator:example",
		Title: `Backups move to the archive shelf with a checked copy. His words: "never ask me which backup files matter"`,
		Now:   briefTestNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteLesson(mem.LessonInput{Why: "the archive shelf filled while copies ran", How: "Check archive shelf space before moving backup files.", Actor: "agent:test"}, briefTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteLesson(mem.LessonInput{Why: "a font cache went stale", How: "Rebuild the font cache after a theme change.", Actor: "agent:test"}, briefTestNow); err != nil {
		t.Fatal(err)
	}

	shared := t.TempDir()
	writeNote(t, shared, "backup-shelf-rule.md", "backup-shelf-rule", "backup files move to the archive shelf with a checked copy; the shelf fills by spring", "Never ask the owner to sort backups.")
	writeNote(t, shared, "theme-colors.md", "theme-colors", "the theme uses three colors", "Nothing about storage here.")
	if err := os.WriteFile(filepath.Join(shared, "MEMORY.md"), []byte("- backup archive shelf backup archive shelf\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	checkout := filepath.Join(t.TempDir(), "example-app")
	if err := os.MkdirAll(checkout, 0o755); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(root, strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, checkout))
	if err := os.MkdirAll(own, 0o755); err != nil {
		t.Fatal(err)
	}
	writeNote(t, own, "example-app-backup-job.md", "example-app-backup-job", "the example-app backup job writes archive files nightly", "")
	config := "dirs:\n  - " + shared + "\ncheckout_dirs_root: " + root + "\n"
	if err := os.MkdirAll(filepath.Join(home, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, filepath.FromSlash(MemoryNotesRelPath)), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	pack := briefTestPack()
	pack.ActiveDecisions = []string{"decision://" + ruling.Import.Lifecycle.ID}
	out := RenderOrientBrief(OrientBriefInput{
		HomePath: home,
		Input:    Input{Cwd: checkout, Task: "move old backup files to the archive shelf", RepoKind: "product"},
		Pack:     pack,
		Now:      briefTestNow,
	})
	if len(out) > OrientBriefMaxBytes {
		t.Fatalf("brief is %d bytes, cap %d", len(out), OrientBriefMaxBytes)
	}
	for _, want := range []string{
		"The user's decision [example-backups-ruling]: Backups move to the archive shelf with a checked copy. His words:",
		"- Lesson: Check archive shelf space before moving backup files. (why: the archive shelf filled while copies ran)",
		"- backup-shelf-rule.md: backup files move to the archive shelf with a checked copy",
		"- example-app-backup-job.md: the example-app backup job writes archive files nightly",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("brief misses %q:\n%s", want, out)
		}
	}
	for _, banned := range []string{"theme-colors", "font cache", "MEMORY.md", "Release notes ship in two locales"} {
		if strings.Contains(out, banned) {
			t.Fatalf("brief serves unrelated %q:\n%s", banned, out)
		}
	}
	if strings.Index(out, "The user's decision") > strings.Index(out, "Lesson:") || strings.Index(out, "Lesson:") > strings.Index(out, "Notes for this task") {
		t.Fatalf("order must be decisions, lessons, then notes:\n%s", out)
	}
}

// A broken notes config is reported in the brief, never mistaken for
// "nothing matched".
func TestOrientBriefReportsAnUnreadableNotesConfig(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, filepath.FromSlash(MemoryNotesRelPath)), []byte("dirs: [unclosed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: Input{Cwd: t.TempDir(), Task: "anything"}, Pack: briefTestPack(), Now: briefTestNow})
	if !strings.Contains(out, "Notes unreadable: "+MemoryNotesRelPath+" is not valid YAML") {
		t.Fatalf("brief hides a broken notes config:\n%s", out)
	}
}
