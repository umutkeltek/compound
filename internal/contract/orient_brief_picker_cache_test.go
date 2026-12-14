package contract

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPickerReusesOnlyCompleteRepliesForTheSameRequest(t *testing.T) {
	server := &pickerServer{part: answerByPart(map[string]pickerPartReply{
		"note-000.md": {content: `{"pick":[{"file":"note-010.md","score":6},{"file":"note-020.md","score":9}]}`},
		"note-030.md": {content: `{"pick":[{"file":"note-040.md","score":9},{"file":"note-010.md","score":7}]}`},
	})}
	srv := httptest.NewServer(http.HandlerFunc(server.handler))
	defer srv.Close()
	home := pickerPartsHome(t, srv.URL, 3000, 60)
	for i := range 2 {
		files, notice, _ := pickNotes(t, home)
		if got := strings.Join(files, ","); got != "note-020.md,note-040.md,note-010.md" || notice != "" {
			t.Fatalf("run %d: %s, %s", i, got, notice)
		}
	}
	if reqs, _ := server.sent(); len(reqs) != 2 {
		t.Fatalf("identical request sent %d parts, want 2", len(reqs))
	}
}

func TestPickerCacheInvalidation(t *testing.T) {
	server := &pickerServer{reply: answerNames("upload-replace-trap.md")}
	srv := httptest.NewServer(http.HandlerFunc(server.handler))
	defer srv.Close()
	home, notes := pickerTestHome(t, "", pickerSection(srv.URL, 3000, ""))
	check := func(want int) {
		t.Helper()
		if files, notice, _ := pickNotes(t, home); len(files) != 1 || notice != "" {
			t.Fatalf("files %v notice %s", files, notice)
		}
		if reqs, _ := server.sent(); len(reqs) != want {
			t.Fatalf("got %d requests, want %d", len(reqs), want)
		}
	}
	check(1)
	check(1)
	paths, err := filepath.Glob(filepath.Join(home, "indexes", "brief-picker", "*"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("picker cache: %v %v", paths, err)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil || bytes.Contains(data, []byte(".md")) || bytes.Contains(data, []byte("Acme")) {
		t.Fatalf("expected only digest and indexes: %v", err)
	}
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(paths[0], past, past); err != nil {
		t.Fatal(err)
	}
	check(2)
	if err := os.WriteFile(paths[0], []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	check(3)
	writeNote(t, notes, "garden-hose.md", "garden hose", "the updated description", "")
	check(4)
	in := pickerTestInput
	in.Task += " tomorrow"
	if keys, notice := StartOrientBriefPicker(home, in).wait(); len(keys) != 1 || notice != "" {
		t.Fatalf("new task returned %v, %s", keys, notice)
	}
	if reqs, _ := server.sent(); len(reqs) != 5 {
		t.Fatalf("task changed, got %d requests, want 5", len(reqs))
	}
	setPickerSection(t, home, strings.ReplaceAll(pickerSection(srv.URL, 3000, ""), "picker-test", "other-model"))
	check(6)
}

func TestPickerCacheRetriesFailures(t *testing.T) {
	for _, reply := range []pickerPartReply{{status: 503}, {content: "bad json"}, {content: `{"pick":[]}`}} {
		t.Run(fmt.Sprint(reply), func(t *testing.T) {
			server := &pickerServer{part: answerByPart(map[string]pickerPartReply{"note-000.md": reply, "note-030.md": reply})}
			srv := httptest.NewServer(http.HandlerFunc(server.handler))
			defer srv.Close()
			home := pickerPartsHome(t, srv.URL, 3000, 60)
			for range 2 {
				pickNotes(t, home)
			}
			if reqs, _ := server.sent(); len(reqs) != 4 {
				t.Fatalf("missing retry: %d requests", len(reqs))
			}
		})
	}
}

func TestPickerCacheBindsOrderToEndpointAndRequest(t *testing.T) {
	root := t.TempDir()
	index := []pickerEntry{{key: "one"}, {key: "two"}}
	body := [][]byte{[]byte("first"), []byte("last")}
	original := newPickerCache(root, "a", "key", body, index)
	original.save([]string{"one", "two"})
	for _, other := range []pickerCache{
		newPickerCache(root, "b", "key", body, index),
		newPickerCache(root, "a", "changed", body, index),
		newPickerCache(root, "a", "key", body[:1], index),
		newPickerCache(root, "a", "key", body, []pickerEntry{index[1], index[0]}),
	} {
		other.path = original.path
		if keys := other.load(); len(keys) > 0 {
			t.Fatalf("slot collision returned %v", keys)
		}
	}
	raw, err := os.ReadFile(original.path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(original.path, bytes.ReplaceAll(raw, []byte("[0,1]"), []byte("[1,0]")), 0600); err != nil {
		t.Fatal(err)
	}
	if keys := original.load(); len(keys) > 0 {
		t.Fatalf("corrupted order returned %v", keys)
	}
}

func TestPickerCacheRetriesPartialReplies(t *testing.T) {
	server := &pickerServer{part: answerByPart(map[string]pickerPartReply{
		"note-000.md": {content: `{"pick":["note-010.md"]}`},
		"note-030.md": {status: http.StatusServiceUnavailable},
	})}
	srv := httptest.NewServer(http.HandlerFunc(server.handler))
	defer srv.Close()
	home := pickerPartsHome(t, srv.URL, 3000, 60)
	for range 2 {
		files, notice, _ := pickNotes(t, home)
		if len(files) != 1 || files[0] != "note-010.md" || !strings.Contains(notice, "partly off") {
			t.Fatalf("partial reply: %v %q", files, notice)
		}
	}
	if reqs, _ := server.sent(); len(reqs) != 4 {
		t.Fatalf("partial reply reused after %d calls", len(reqs))
	}
}

func BenchmarkPickerCacheHit(b *testing.B) {
	index := make([]pickerEntry, 1100)
	for i := range index {
		index[i].key = fmt.Sprintf("/notes/entry-%04d.md", i)
	}
	bodies := [][]byte{make([]byte, 68000), make([]byte, 68000), make([]byte, 68000), make([]byte, 68000)}
	root := b.TempDir()
	newPickerCache(root, "endpoint", "key", bodies, index).save([]string{index[7].key, index[900].key})
	b.ReportAllocs()
	for b.Loop() {
		if keys := newPickerCache(root, "endpoint", "key", bodies, index).load(); len(keys) != 2 {
			b.Fatal(keys)
		}
	}
}
