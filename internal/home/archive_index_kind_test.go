package home

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func filterOperationalArchiveEntries(entries []OperationalArchiveEntry, kind string) []OperationalArchiveEntry {
	var out []OperationalArchiveEntry
	for _, entry := range entries {
		if entry.Kind == kind {
			out = append(out, entry)
		}
	}
	return out
}

func checkOperationalArchiveIndexOfKind(t *testing.T, h, body string) {
	t.Helper()
	full, fullErr := LoadOperationalArchiveIndex(h)
	want, wantErr := referenceLoadOperationalArchiveIndex([]byte(body))
	if fmt.Sprint(fullErr) != fmt.Sprint(wantErr) {
		t.Fatalf("full error = %v, want %v\n%s", fullErr, wantErr, body)
	}
	if len(full)+len(want) > 0 && !reflect.DeepEqual(full, want) {
		t.Fatalf("full entries differ:\n got %+v\nwant %+v", full, want)
	}
	for _, kind := range []string{"review", "work", "Review", "memory-candidate", ""} {
		got, active, err := LoadOperationalArchiveIndexOfKind(h, kind)
		if fmt.Sprint(err) != fmt.Sprint(fullErr) {
			t.Fatalf("kind %q error = %v, want %v\n%s", kind, err, fullErr, body)
		}
		if active != (len(full) > 0) {
			t.Fatalf("kind %q active = %v, full has %d entries", kind, active, len(full))
		}
		wantKind := filterOperationalArchiveEntries(full, kind)
		if len(got)+len(wantKind) > 0 && !reflect.DeepEqual(got, wantKind) {
			t.Fatalf("kind %q entries differ:\n got %+v\nwant %+v", kind, got, wantKind)
		}
	}
}

func TestLoadOperationalArchiveIndexOfKindMatchesFilteredFullLoad(t *testing.T) {
	sv := OperationalArchiveSchemaVersion
	valid := []string{
		archiveIndexTestLine("oparch_1", "archived_pending", "work", "work/work/b.json"),
		archiveIndexTestLine("oparch_1", "archived", "work", "work/work/b.json"),
		archiveIndexTestLine("oparch_2", "archived", "review", "reviews/area/x.json"),
		archiveIndexTestLine("oparch_3", "archived", "review", "reviews/area/x.md"),
		archiveIndexTestLine("oparch_4", "archived", "review", "reviews/area/x.json"),
		archiveIndexTestLine("oparch_5", "archived_pending", "memory-candidate", "inbox/m/1.json"),
		archiveIndexTestLine("oparch_5", "archived_rolled_back", "memory-candidate", "inbox/m/1.json"),
		archiveIndexTestLine("oparch_6", "archived", "lease", "leases/a.json"),
		archiveIndexTestLine("oparch_6", "restored", "lease", "leases/a.json"),
		`{"schema_version":"` + sv + `", "id":"oparch_7","operation":"archived","kind":"review","original_path":"reviews/area/café.json"}`,
		`{"schema_version":"` + sv + `","id":"oparch_8","operation":"archived","kind":"Review","original_path":"reviews/area/y.json","ID":"oparch_9"}`,
		archiveIndexTestLine("oparch_10", "archived_pending", "review", "reviews/area/z.json"),
		archiveIndexTestLine("oparch_10", "archived", "work", "work/work/z.json"),
		archiveIndexTestLine("oparch_11", "archived_pending", "work", "work/work/w.json"),
		archiveIndexTestLine("oparch_11", "archived", "review", "reviews/area/w.json"),
		archiveIndexTestLine("oparch_12", "archived", "review", "reviews/area/r.json"),
		archiveIndexTestLine("oparch_12", "restored", "review", "reviews/area/r.json"),
		archiveIndexTestLine("oparch_12", "archived", "work", "work/work/r.json"),
	}
	onlyRemoved := []string{valid[7], valid[8], valid[5], valid[6]}
	cases := map[string]string{
		"empty":               "",
		"blank lines":         "\n\n  \n",
		"valid":               strings.Join(valid, "\n") + "\n",
		"crlf and blanks":     "\r\n" + strings.Join(valid, "\r\n\n") + "\r\n",
		"only removed":        strings.Join(onlyRemoved, "\n") + "\n",
		"only other kinds":    valid[0] + "\n" + valid[1] + "\n",
		"no newline":          valid[0],
		"bad json":            valid[2] + "\n{\"schema_version\":\n",
		"bad schema":          valid[0] + "\n" + strings.Replace(valid[2], sv, "compound.operational_archive.v0.0", 1) + "\n",
		"repeated":            valid[2] + "\n" + valid[2] + "\n",
		"repeated other kind": valid[1] + "\n" + strings.Replace(valid[1], `"kind":"work"`, `"kind":"review"`, 1) + "\n",
		"pending twice":       valid[0] + "\n" + valid[0] + "\n",
		"pending after":       valid[1] + "\n" + valid[0] + "\n",
		"unknown op":          strings.Replace(valid[2], `"archived"`, `"moved"`, 1) + "\n",
		"size type":           strings.Replace(valid[2], `"size":1930`, `"size":"1930"`, 1) + "\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			checkOperationalArchiveIndexOfKind(t, writeOperationalArchiveIndexForTest(t, []byte(body)), body)
		})
	}
	t.Run("missing", func(t *testing.T) {
		got, active, err := LoadOperationalArchiveIndexOfKind(t.TempDir(), "review")
		if err != nil || active || got != nil {
			t.Fatalf("missing index = %v %v %v", got, active, err)
		}
	})
}

func TestLoadOperationalArchiveIndexOfKindRandomJournals(t *testing.T) {
	rng := rand.New(rand.NewSource(20261214))
	ops := []string{"archived", "archived", "archived_pending", "archived_rolled_back", "restored"}
	kinds := []string{"review", "review", "work", "memory-candidate", "Review"}
	for round := range 400 {
		var buf strings.Builder
		ids := 1 + rng.Intn(6)
		for range rng.Intn(14) {
			id := fmt.Sprintf("oparch_%d", rng.Intn(ids))
			kind := kinds[rng.Intn(len(kinds))]
			original := fmt.Sprintf("reviews/area%d/item_%d.json", rng.Intn(2), rng.Intn(4))
			line := archiveIndexTestLine(id, ops[rng.Intn(len(ops))], kind, original)
			switch rng.Intn(40) {
			case 0:
				line = strings.Replace(line, `"size":1930`, `"size":"1930"`, 1)
			case 1:
				line = strings.Replace(line, `{"schema_version"`, `{ "schema_version"`, 1)
			case 2:
				line = "  " + line
			}
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
		body := buf.String()
		t.Run(fmt.Sprint(round), func(t *testing.T) {
			checkOperationalArchiveIndexOfKind(t, writeOperationalArchiveIndexForTest(t, []byte(body)), body)
		})
	}
}

func TestLoadOperationalArchiveIndexOfKindRereadsChangedIndex(t *testing.T) {
	first := archiveIndexTestLine("oparch_a", "archived", "review", "reviews/area/a.json") + "\n"
	h := writeOperationalArchiveIndexForTest(t, []byte(first))
	path := OperationalArchiveIndexPath(h)
	ids := func() []string {
		t.Helper()
		got, _, err := LoadOperationalArchiveIndexOfKind(h, "review")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, entry := range got {
			out = append(out, entry.ID+"="+entry.OriginalPath)
		}
		return out
	}
	if got := ids(); !reflect.DeepEqual(got, []string{"oparch_a=reviews/area/a.json"}) {
		t.Fatalf("first = %v", got)
	}
	appended := first + archiveIndexTestLine("oparch_b", "archived", "review", "reviews/area/b.json") + "\n"
	if err := os.WriteFile(path, []byte(appended), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ids(); !reflect.DeepEqual(got, []string{"oparch_a=reviews/area/a.json", "oparch_b=reviews/area/b.json"}) {
		t.Fatalf("after append = %v", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	rewritten := strings.Replace(appended, "reviews/area/b.json", "reviews/area/c.json", 2)
	if len(rewritten) != len(appended) {
		t.Fatal("rewrite changed size")
	}
	if err := os.WriteFile(path, []byte(rewritten), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got := ids(); !reflect.DeepEqual(got, []string{"oparch_a=reviews/area/a.json", "oparch_b=reviews/area/c.json"}) {
		t.Fatalf("after same-size rewrite = %v", got)
	}
	if err := os.Truncate(path, int64(len(first)+20)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOperationalArchiveIndexOfKind(h, "review"); err == nil || err.Error() != "operational archive index must end with newline" {
		t.Fatalf("truncated index error = %v", err)
	}
	if err := os.Truncate(path, int64(len(first))); err != nil {
		t.Fatal(err)
	}
	if got := ids(); !reflect.DeepEqual(got, []string{"oparch_a=reviews/area/a.json"}) {
		t.Fatalf("after truncate to first line = %v", got)
	}
}

func TestLoadOperationalArchiveIndexOfKindEntriesOwnTheirStrings(t *testing.T) {
	var buf bytes.Buffer
	pad := strings.Repeat("p", 200)
	for i := 0; buf.Len() < 32<<20; i++ {
		kind := "work"
		if i%5000 == 0 {
			kind = "review"
		}
		buf.WriteString(archiveIndexTestLine(fmt.Sprintf("oparch_%07d", i), "archived", kind, fmt.Sprintf("reviews/%s/%07d.json", pad, i)))
		buf.WriteByte('\n')
	}
	size := buf.Len()
	h := writeOperationalArchiveIndexForTest(t, buf.Bytes())
	buf = bytes.Buffer{}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	got, active, err := LoadOperationalArchiveIndexOfKind(h, "review")
	if err != nil || !active || len(got) == 0 {
		t.Fatalf("load = %d %v %v", len(got), active, err)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	retained := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	if retained > int64(size)/4 {
		t.Fatalf("%d review entries keep %d heap bytes after GC for a %d byte index", len(got), retained, size)
	}
	runtime.KeepAlive(got)
}

func BenchmarkLoadOperationalArchiveIndexOfKind(b *testing.B) {
	var buf bytes.Buffer
	kinds := []string{"memory-candidate", "memory-candidate", "memory-candidate", "work", "review"}
	for i := range 60000 {
		kind := kinds[i%len(kinds)]
		original := fmt.Sprintf("inbox/%s/item_%06d.json", kind, i)
		id := fmt.Sprintf("oparch_%06d", i)
		if i%3 == 0 {
			buf.WriteString(archiveIndexTestLine(id, "archived_pending", kind, original))
			buf.WriteByte('\n')
		}
		buf.WriteString(archiveIndexTestLine(id, "archived", kind, original))
		buf.WriteByte('\n')
	}
	h := writeOperationalArchiveIndexForTest(b, buf.Bytes())
	b.SetBytes(int64(buf.Len()))
	b.ReportAllocs()
	for b.Loop() {
		entries, active, err := LoadOperationalArchiveIndexOfKind(h, "review")
		if err != nil || !active || len(entries) != 12000 {
			b.Fatalf("entries %d active %v err %v", len(entries), active, err)
		}
	}
}
