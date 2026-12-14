package policy

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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
		"env -i find / -name x",
		"env -i PATH=/usr/bin find / -name x",
		"env -u HOME -i find / -name x",
		"env -S 'find / -name x'",
		"/usr/bin/env -i HOME=/tmp find / -name x",
		"env -C / find . -name x",
		"sudo find / -name x",
		"timeout -s KILL 60 find / -name x",
		"find -- / -name x",
		"find -H -- / -name x",
		"find -P -O3 / -name x",
		"find -D stat / -name x",
		"find -L -D tree -O2 -- /Volumes -name x",
		"find / -name '-xdev'",
		"find / -iname -mount",
		"find / -path '*/-xdev/*' -print",
		"find / -regex '.*-xdev' ",
		"find / -exec echo -xdev ';'",
		"cd / && find . -name x",
		"cd /; find . -name x",
		"cd /Volumes && find . -name x",
		"cd / && find Volumes -name x",
		"cd /Volumes/Scratch && find .. -name x",
		"cd /tmp && cd / && find -name x",
		"cd / && fd x",
		"cd / && sh -c 'find . -name x'",
		"cd / && echo $(find . -name x)",
		"find / -maxdepth 2 -name x",
		"find / -maxdepth 5 -name x",
		"fd -d 3 x /",
		"fd pattern / -x echo /tmp",
		"find / -maxdepth 1 -maxdepth 3 -name x",
		"find / -maxdepth 0 -name x -maxdepth 2",
		"cd / && (cd /tmp); find . -name x",
		"(cd / && find . -name x)",
		"cd / && (find . -name x)",
		"cd /tmp; (cd / && fd x)",
		"echo hi | (cd / && find . -name x)",
		"sudo --user root find / -name x",
		"sudo -u root find / -name x",
		"sudo --user=root -n find / -name x",
		"sudo -D / find . -name x",
		"fd --base-directory / x",
		"fd -C / x",
		"fd -C / x Volumes",
		"fd --base-directory=/ x .",
		"fd -C /tmp x /",
		"fd -d 1 -d 4 x /",
		"fd -e swift '' /",
		"fd -e swift \"\" /Volumes",
		"find / -name '' -print",
		"find / \\\n  -name '*.swift'",
		"find \\\n / -name x",
		"echo \"it's\" && find / \\\n -name x",
		"bash -c 'find / \\\n -name x'",
		"files=$(fd -e swift '' /)",
		"echo \"$(fd -e swift '' /)\"",
		"echo `fd -e swift '' /`",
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
		"env -i find . -name x",
		"env -C /srv find . -name x",
		"find -- /srv -name x",
		"find -P -O3 -- /srv -name x",
		"find / -name x -xdev",
		"find / -name '*.c' -mount",
		"cd /srv && find . -name x",
		"cd /Volumes/Scratch && find . -name x",
		"cd $TARGET && find . -name x",
		"cd ~ && find . -name x",
		"cd && find . -name x",
		"cd - && find . -name x",
		"cd / && cd /srv && find . -name x",
		"cd / && find /srv -name x",
		"find . -name x",
		"find / -maxdepth 1 -name x",
		"find / -maxdepth 0",
		"find /Volumes -maxdepth 1 -type d",
		"fd -d 1 x /",
		"fd --max-depth=1 x /Volumes",
		"fd pattern . -x echo /",
		"fd pattern . --exec echo /",
		"fd pattern . -X ls /Volumes",
		"fd pattern . --exec-batch ls /",
		"command -v find",
		"find / -maxdepth 3 -maxdepth 1 -name x",
		"cd / | find . -name x",
		"cd / | cat; find . -name x",
		"cd /tmp && (cd /); find . -name x",
		"(cd /) ; find . -name x",
		"sudo --user root find /srv -name x",
		"sudo -D /srv find . -name x",
		"fd --base-directory / x tmp",
		"fd -C / x tmp",
		"fd -C /srv x",
		"fd -C /srv x .",
		"fd -d 4 -d 1 x /",
		"fd -C / '' tmp",
		"fd --base-directory / \"\" tmp",
		"find / \\\n  -xdev -name '*.swift'",
		"find /srv \\\n  -name '*.swift'",
		"echo 'find / \\\n -name x'",
		"files=$(fd -C / '' tmp)",
		"echo \"$(fd -C / '' tmp)\"",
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

func TestWholeDiskSearchKnownGaps(t *testing.T) {
	knownGaps := []string{
		"env -S '-i find /'",
		"find / -exec echo + -xdev {} \\;",
		"fd -- -x /",
		"fd x -x echo {} \\; /",
	}
	for _, command := range knownGaps {
		if shellCommandSearchesWholeDisk(command) {
			t.Errorf("%q: known gap now held; move it to TestWholeDiskSearchHeld and drop it from the HANDOFF gap list", command)
		}
	}
}

func TestWholeDiskSearchRepeatedCdIsLinear(t *testing.T) {
	var command strings.Builder
	command.WriteString("cd /srv && ")
	for range 50000 {
		command.WriteString("cd abcdefgh && ")
	}
	command.WriteString("find . -name x")
	start := time.Now()
	if shellCommandSearchesWholeDisk(command.String()) {
		t.Fatal("a deep relative cd chain must not be held")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("50000 relative cds took %s; the cd chain must stay linear", elapsed)
	}
	if !shellCommandSearchesWholeDisk(strings.Repeat("cd a && cd .. && ", 20000) + "cd / && find . -name x") {
		t.Fatal("a long chain ending in cd / must still be held")
	}
}

func TestShellLexKeepsEmptyArgumentsOnlyWhenAsked(t *testing.T) {
	plain, ok := shellLex("fd -e swift '' /")
	if !ok || len(plain) != 1 || !slices.Equal(plain[0].words, []string{"fd", "-e", "swift", "/"}) {
		t.Fatalf("shellLex changed for its other callers: %+v %v", plain, ok)
	}
	kept, ok := shellLexWith("fd -e swift '' \"\" /", true)
	if !ok || len(kept) != 1 || !slices.Equal(kept[0].words, []string{"fd", "-e", "swift", "", "", "/"}) {
		t.Fatalf("shellLexWith keepEmpty = %+v %v", kept, ok)
	}
	nestedPlain, ok := shellLex("files=$(fd -e swift '' /)")
	if !ok || len(nestedPlain) != 2 || !slices.Equal(nestedPlain[1].words, []string{"fd", "-e", "swift", "/"}) {
		t.Fatalf("shellLex changed substitution bodies for its other callers: %+v %v", nestedPlain, ok)
	}
	nestedKept, ok := shellLexWith("files=\"$(fd -e swift '' /)\"", true)
	if !ok || len(nestedKept) != 2 || !slices.Equal(nestedKept[1].words, []string{"fd", "-e", "swift", "", "/"}) {
		t.Fatalf("shellLexWith keepEmpty in a substitution = %+v %v", nestedKept, ok)
	}
	if _, ok := shellLex("find / \\\n -name x"); ok {
		t.Fatal("shellLex must still refuse a backslash-newline for its other callers")
	}
}
