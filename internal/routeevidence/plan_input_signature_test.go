package routeevidence

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestPlanInputSignatureReadsContentOfSmallRegularFilesOnly(t *testing.T) {
	var info unix.Stat_t
	info.Mode = unix.S_IFREG
	info.Size = planInputContentHashLimit
	if !planInputReadsContent(info) {
		t.Fatal("a regular file at the limit must be read")
	}
	info.Size++
	if planInputReadsContent(info) {
		t.Fatal("a regular file one byte over the limit must not be read")
	}
	info.Mode = unix.S_IFDIR
	info.Size = 1
	if planInputReadsContent(info) {
		t.Fatal("a directory must not be read")
	}
}

func TestPlanInputSignatureSeesGrowthAndReplacementOfALargeFile(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ledger.jsonl")
	body := bytes.Repeat([]byte("a"), planInputContentHashLimit+1)
	if err = os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	first := planInputFilesSignature([]string{path})
	if again := planInputFilesSignature([]string{path}); again != first {
		t.Fatal("the signature of an unchanged large file changed")
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write([]byte("a")); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	grown := planInputFilesSignature([]string{path})
	if grown == first {
		t.Fatal("an append to a large file did not change the signature")
	}
	staged := filepath.Join(dir, "ledger.jsonl.next")
	if err = os.WriteFile(staged, bytes.Repeat([]byte("b"), planInputContentHashLimit+2), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(staged, path); err != nil {
		t.Fatal(err)
	}
	if replaced := planInputFilesSignature([]string{path}); replaced == grown {
		t.Fatal("a same-size replacement of a large file did not change the signature")
	}
	if missing := planInputFilesSignature([]string{filepath.Join(dir, "absent.jsonl")}); missing == first {
		t.Fatal("a missing file has the signature of a present one")
	}
}
