package contract

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/envelope"
	"compound/internal/finding"
	"compound/internal/mem"
	"golang.org/x/sys/unix"
)

func TestComposeOrientBriefReadsNotesDuringBuild(t *testing.T) {
	home, notes := t.TempDir(), t.TempDir()
	cfg := filepath.Join(home, filepath.FromSlash(MemoryNotesRelPath))
	if err := os.MkdirAll(filepath.Dir(cfg), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("dirs:\n  - "+notes+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(notes, "archive-backups.md")
	if err := unix.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
	})
	opened := make(chan struct{})
	written := make(chan error, 1)
	go func() {
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err == nil {
			close(opened)
			_, err = f.WriteString("---\nname: archive backups\ndescription: archive backups move to the archive shelf\n---\n")
			err = errors.Join(err, f.Close())
		}
		written <- err
	}()
	in := Input{Cwd: t.TempDir(), Task: "archive backups on the shelf", RepoKind: "product"}
	brief, err := ComposeOrientBrief(home, in, nil, nil, briefTestNow, io.Discard, func() (envelope.ContextPack, *mem.CurrentView, error) {
		return briefTestPack(), nil, waitForRuntimeSnapshotLanePeer("brief note", opened)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := awaitRuntimeSnapshotLaneValue(t, "note writer", written); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(brief, "archive-backups.md") {
		t.Fatalf("missing note in brief: %s", brief)
	}
}

func TestComposeOrientBriefRetriesTimedOutPrefetchAfterBuild(t *testing.T) {
	home := t.TempDir()
	note := recordNote(t, home, "alpha", "Got no installs from the launch thread.", finding.Knowledge{
		Kind: finding.KindResult, Outcome: finding.OutcomeFailed,
		Facets: lantern(map[string][]string{"channel": {"community:reddit:r/alpha"}}),
	})
	in := Input{Harness: "codex", Cwd: "/work/example-quill", Task: "draft a thread for r/alpha", RepoKind: "product"}
	for range cap(knowledgeRecallSlots) {
		knowledgeRecallSlots <- struct{}{}
	}
	brief, err := ComposeOrientBrief(home, in, nil, []string{"product=example-quill"}, knowledgeTestNow, io.Discard, func() (envelope.ContextPack, *mem.CurrentView, error) {
		<-time.After(orientBriefKnowledgeDeadline * 2)
		for range cap(knowledgeRecallSlots) {
			<-knowledgeRecallSlots
		}
		return briefTestPack(), nil, nil
	})
	if err != nil || !strings.Contains(brief, note.ID) {
		t.Fatalf("lost knowledge after early timeout: %v\n%s", err, brief)
	}
}
