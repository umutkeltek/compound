package policy

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestWholeDiskSearchHeld(t *testing.T) {
	scope := t.TempDir()
	cfg := envelopeConfig(scope)
	cwd := filepath.Join(scope, "repo")
	held := []string{
		"find / -name x",
		"find / -name '*.xcodeproj' 2>/dev/null",
		"find / -name x 2>/dev/null | head -20",
		"find /Volumes -name x",
		"find /Volumes/ -name x",
		"find // -name x",
		"find /* -name x",
		"find -L / -name x",
		"find -f / -name x",
		"find / /srv -name x",
		"find /System/Volumes/Data -name x",
		"bfs / -name x",
		"fd . /",
		"fd -H -t f x /Volumes",
		"fd --search-path / x",
		"fd x --search-path=/",
		"sh -c 'find / -name x'",
		"bash -lc \"find / -name x 2>/dev/null | head\"",
		"zsh -c 'cd /tmp && bfs / -name x'",
		"timeout 600 find / -name x",
		"nice -n 10 find / -name x",
		"echo start; find / -name x; echo done",
		"ls $(find / -name x)",
		"echo / | xargs find / -name",
		"sh -c \"sh -c 'find / -name x'\"",
	}
	for _, command := range held {
		got := monitorShell(t, cfg, cwd, command)
		if !got.Classification.WholeDiskSearch {
			t.Errorf("%q: WholeDiskSearch = false, want true", command)
			continue
		}
		if got.Decision.Outcome != "hold" || !slices.Contains(got.Decision.Reasons, WholeDiskSearchFloorReason) {
			t.Errorf("%q: decision = %s %v, want hold naming the whole-disk reason", command, got.Decision.Outcome, got.Decision.Reasons)
		}
	}
}

func TestWholeDiskSearchScopedPasses(t *testing.T) {
	scope := t.TempDir()
	cfg := envelopeConfig(scope)
	cwd := filepath.Join(scope, "repo")
	passed := []string{
		"find . -name x",
		"find /srv/projects -name x",
		"find ~ -name x",
		"find /Volumes/Scratch/lanes -name x",
		"find / -xdev -name x",
		"find / -mount -name x",
		"find -x / -name x",
		"find /Volumes -xdev -name x",
		"bfs / -xdev -name x",
		"fd x /srv/projects",
		"fd x",
		"fd --one-file-system . /",
		"grep -r 'find /' .",
		"echo \"find / -name x\"",
		"rg 'find / -name' docs",
		"git log --grep='find /'",
		"sh -c 'find . -name x'",
		"bash -c 'echo find / -name x'",
		"bash script.sh /",
		"ls /",
		"du -sh /Volumes/Scratch",
	}
	for _, command := range passed {
		got := monitorShell(t, cfg, cwd, command)
		if got.Classification.WholeDiskSearch {
			t.Errorf("%q: WholeDiskSearch = true, want false", command)
		}
		if slices.Contains(got.Decision.Reasons, WholeDiskSearchFloorReason) {
			t.Errorf("%q: decision carries the whole-disk reason: %v", command, got.Decision.Reasons)
		}
	}
	if got := monitorShell(t, cfg, cwd, "find . -name x"); got.Decision.Outcome == "hold" || got.Decision.Outcome == "deny" {
		t.Fatalf("scoped find decision = %s %v, want allowed", got.Decision.Outcome, got.Decision.Reasons)
	}
}

func TestWholeDiskSearchReasonNotClearableByEnvelope(t *testing.T) {
	if autonomyEnvelopeClearableFloors[WholeDiskSearchFloorReason] {
		t.Fatal("the autonomy envelope must not clear a whole-disk search hold")
	}
}

func TestWholeDiskSearchPTYChars(t *testing.T) {
	got := ClassifyToolAction(ToolActionRequest{Tool: "write_stdin", Arguments: map[string]any{"chars": "find / -name x\n"}})
	if !got.WholeDiskSearch {
		t.Fatalf("pty chars whole-disk find not flagged: %+v", got)
	}
}
