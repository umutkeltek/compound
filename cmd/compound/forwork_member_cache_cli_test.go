package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"compound/internal/runattempt"
)

func TestCLIWritesForWorkMemberCacheOnlyAfterSuccessfulLifecycleCommand(t *testing.T) {
	c := clawStart(t)
	home := initializedTestHome(t)
	id := "work_law_" + c.token()
	c.createWork(home, id)
	c.claimWork(home, id)
	if _, err := runattempt.Open(home).Mint(id, "codex", "claude-code", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2100 * time.Millisecond)
	cache := filepath.Join(home, "state", "runs", "for-work-members.bin")
	refused := []string{"work", "claim", id, "--by", "actor:" + c.token()}
	before := c.snapshot(home)
	code, out := c.cli(home, refused...)
	c.refused(home, before, refused, code, out)
	if _, err := os.Lstat(cache); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("refused %q left the member cache: %v", refused, err)
	}
	advance := []string{"work", "advance", id, "--to", "running", "--by", "codex"}
	if code, out := c.cli(home, advance...); code != 0 {
		t.Fatalf("%q exit=%d\n%s", advance, code, out)
	}
	if _, err := os.Lstat(cache); err != nil {
		t.Fatalf("successful %q did not write the member cache at exit: %v", advance, err)
	}
}
