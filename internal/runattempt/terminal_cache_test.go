package runattempt

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestHookTerminalCacheKeepsLiveAndUnreadableAttempts(t *testing.T) {
	dir := t.TempDir()
	store := Open(dir)
	now := time.Now().UTC()
	observed := now.Add(time.Minute)
	done, err := store.Mint("work_terminal", "actor", "fake", now)
	if err != nil {
		t.Fatal(err)
	}
	file := store.path(done.ID)
	pending, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Complete(done.ID, StatusSucceeded, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		want, err := store.ListNonTerminalByStatus()
		if err != nil {
			t.Fatal(err)
		}
		got, err := Open(dir).listLiveForHook(observed)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("hook list: got %+v, %v; want %+v", got, err, want)
		}
	}
	check()
	memo := filepath.Join(dir, "state", "runs", "hook-terminal-attempts.bin")
	if keys := readTerminalKeys(memo); len(keys) != 1 {
		t.Fatalf("cached %d terminal records", len(keys))
	}
	if _, err := store.Mint("work_later", "actor", "fake", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	check()
	if err := os.WriteFile(memo, make([]byte, 64), 0600); err != nil {
		t.Fatal(err)
	}
	if readTerminalKeys(memo) != nil {
		t.Fatal("accepted corrupt keys")
	}
	check()
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	replacement := file + ".new"
	if err := os.WriteFile(replacement, pending, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, file); err != nil {
		t.Fatal(err)
	}
	check()
	if _, err := store.Complete(done.ID, StatusSucceeded, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	check()
	info, err = os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, make([]byte, info.Size()), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	got, err := store.ListLiveForHook()
	if len(got) != 1 || !reflect.DeepEqual(UnreadableRunAttemptIDs(err), []string{done.ID}) {
		t.Fatalf("expected remaining attempt and unreadable id, got %d, %v", len(got), err)
	}
}

func BenchmarkHookTerminalAttempts(b *testing.B) {
	dir := b.TempDir()
	store := Open(dir)
	if err := os.MkdirAll(filepath.Join(dir, "run_attempts"), 0700); err != nil {
		b.Fatal(err)
	}
	for i := range 1000 {
		id := fmt.Sprintf("ratt_20261014T000000Z_%08x", i)
		if err := os.WriteFile(store.path(id), []byte(`{"status":"succeeded"}`), 0600); err != nil {
			b.Fatal(err)
		}
	}
	observed := time.Now().Add(time.Minute)
	if _, err := store.listLiveForHook(observed); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if live, err := store.listLiveForHook(observed); err != nil || len(live) != 0 {
			b.Fatalf("got %d live, %v", len(live), err)
		}
	}
}
