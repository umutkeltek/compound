package runattempt

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"compound/internal/home"
)

func TestHookListedVersionsMatchLstat(t *testing.T) {
	dir := t.TempDir()
	store := Open(dir)
	now := time.Now().UTC()
	var ids []string
	for i := range 3 {
		ra, err := store.Mint(fmt.Sprintf("work_listed_%d", i), "actor", "fake", now.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if _, err := store.Complete(ra.ID, StatusSucceeded, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
		}
		ids = append(ids, ra.ID)
	}
	runs := filepath.Join(dir, "run_attempts")
	extra := func(i int) string { return fmt.Sprintf("ratt_20261014T000000Z_%08x", i) }
	if err := os.Symlink(store.path(ids[0]), store.path(extra(1))); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(store.path(extra(2)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.path(extra(3)), []byte(`{"status":"succeeded"}`), 0o200); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runs, "foreign.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	ids = append(ids, extra(1), extra(2), extra(3), extra(4))
	listed, err := os.ReadDir(runs)
	if err != nil {
		t.Fatal(err)
	}
	if entries, err := home.LstatDirectoryEntries(runs); runtime.GOOS == "darwin" && (err != nil || len(entries) != len(listed) || entries[ids[0]+".json"] == nil) {
		t.Fatalf("bulk listing = %d entries, %v; want %d", len(entries), err, len(listed))
	}
	for _, observed := range []time.Time{time.Now(), time.Now().Add(time.Hour)} {
		list, version := store.hookAttemptVersions(observed)
		for _, id := range ids {
			gotKey, gotOK := version(id)
			wantKey, wantOK := terminalVersion(store.path(id), id, observed)
			if gotKey != wantKey || gotOK != wantOK {
				t.Fatalf("%s at %v: listed version %x/%v; lstat %x/%v", id, observed, gotKey, gotOK, wantKey, wantOK)
			}
		}
		got, gotErr := list(store.recordedTerminal)
		want, wantErr := store.list(store.recordedTerminal)
		gotBody, _ := json.Marshal(got)
		wantBody, _ := json.Marshal(want)
		if string(gotBody) != string(wantBody) || fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
			t.Fatalf("listed ids = %s, %v; want %s, %v", gotBody, gotErr, wantBody, wantErr)
		}
		again, againErr := list(store.recordedTerminal)
		againBody, _ := json.Marshal(again)
		if string(againBody) != string(wantBody) || fmt.Sprint(againErr) != fmt.Sprint(wantErr) {
			t.Fatalf("second listed call = %s, %v; want %s, %v", againBody, againErr, wantBody, wantErr)
		}
	}
}
