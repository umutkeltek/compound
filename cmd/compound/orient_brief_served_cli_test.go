package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"compound/internal/contract"
)

func writeServedTestNote(t *testing.T, dir, file, description string) string {
	t.Helper()
	text := "---\nname: " + strings.TrimSuffix(file, ".md") + "\ndescription: " + description + "\nmetadata:\n  type: project\n  modified: 2026-03-01T10:00:00Z\n---\n\nbody\n"
	path := filepath.Join(dir, file)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func servedTestHome(t *testing.T) (homePath, cwd string, notes []string) {
	t.Helper()
	homePath, cwd = initBodyPackTestHome(t)
	dir := t.TempDir()
	notes = []string{
		writeServedTestNote(t, dir, "lantern-archive-shelf.md", "lantern archive shelf rotation keeps three weekly copies"),
		writeServedTestNote(t, dir, "lantern-shelf-labels.md", "lantern archive shelf labels name the week and the copy"),
		writeServedTestNote(t, dir, "lantern-shelf-space.md", "lantern archive shelf space check before each rotation"),
	}
	writeServedTestNote(t, dir, "garden-colors.md", "the garden page uses three colors")
	config := "dirs:\n  - " + dir + "\n"
	if err := os.WriteFile(filepath.Join(homePath, filepath.FromSlash(contract.MemoryNotesRelPath)), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return homePath, cwd, notes
}

var servedFooterPack = regexp.MustCompile(`\(this brief's pack: (ctx_[0-9a-f]{16})\)`)

func TestCmdOrientBriefWritesServedRecord(t *testing.T) {
	homePath, cwd, notes := servedTestHome(t)
	out := captureStdout(t, func() {
		cmdOrient([]string{"--harness", "codex", "--cwd", cwd, "--task", "rotate the lantern archive shelf copies", "--brief"})
	})
	m := servedFooterPack.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("brief footer has no pack id:\n%s", out)
	}
	files, err := filepath.Glob(filepath.Join(homePath, "observed", "brief-served", "*.ndjson"))
	if err != nil || len(files) != 1 {
		t.Fatalf("want one served day file, got %v (%v)", files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 1 {
		t.Fatalf("want one served line, got %d:\n%s", len(lines), data)
	}
	var rec contract.BriefServedRecord
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatal(err)
	}
	realCwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Schema != contract.BriefServedSchema || rec.PackID != m[1] || rec.Harness != "codex" || rec.Cwd != realCwd || len(rec.TaskSHA) != 16 {
		t.Fatalf("served record header wrong: %+v (footer pack %s)", rec, m[1])
	}
	if strings.Contains(lines[0], "rotate the lantern") {
		t.Fatalf("served record must not hold the task text: %s", lines[0])
	}
	if len(rec.Notes) != 3 {
		t.Fatalf("want the 3 matching notes, got %v\n%s", rec.Notes, out)
	}
	at := -1
	for _, n := range rec.Notes {
		i := strings.Index(out, "- "+filepath.Base(n)+": ")
		if i < 0 || i < at {
			t.Fatalf("served notes %v are not the printed notes in printed order:\n%s", rec.Notes, out)
		}
		at = i
	}
	want := map[string]bool{notes[0]: true, notes[1]: true, notes[2]: true}
	for _, n := range rec.Notes {
		if !want[n] {
			t.Fatalf("served note %s is not one of the fixture notes %v", n, notes)
		}
	}
	if rec.BriefBytes != len(out) {
		t.Fatalf("brief_bytes %d, printed %d", rec.BriefBytes, len(out))
	}
}

func TestCmdOrientBriefPrintsWhenServedRecordCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder modes")
	}
	homePath, cwd, _ := servedTestHome(t)
	observed := filepath.Join(homePath, "observed")
	if err := os.MkdirAll(observed, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(observed, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(observed, 0o700) })
	var out string
	errOut := captureStderr(t, func() {
		out = captureStdout(t, func() {
			cmdOrient([]string{"--harness", "codex", "--cwd", cwd, "--task", "rotate the lantern archive shelf copies", "--brief"})
		})
	})
	if !strings.Contains(out, "Full pack: compound orient") || !strings.Contains(out, "lantern-archive-shelf.md") {
		t.Fatalf("brief must still print in full:\n%s", out)
	}
	var recordLines []string
	for _, line := range strings.Split(strings.TrimSpace(errOut), "\n") {
		if strings.Contains(line, "brief-served record not written") {
			recordLines = append(recordLines, line)
		}
	}
	if len(recordLines) != 1 {
		t.Fatalf("want exactly one stderr line about the record, got %q", errOut)
	}
	if _, err := os.Stat(filepath.Join(observed, "brief-served")); !os.IsNotExist(err) {
		t.Fatalf("no served folder may appear under a read-only observed folder: %v", err)
	}
}
