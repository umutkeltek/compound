package home

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

func referenceLoadOperationalArchiveIndex(data []byte) ([]OperationalArchiveEntry, error) {
	if len(data) > 0 && data[len(data)-1] != '\n' {
		return nil, fmt.Errorf("operational archive index must end with newline")
	}
	active := map[string]OperationalArchiveEntry{}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var entry OperationalArchiveEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			return nil, fmt.Errorf("parse operational archive index line %d: %w", i+1, err)
		}
		if entry.SchemaVersion != OperationalArchiveSchemaVersion {
			return nil, fmt.Errorf("operational archive index line %d schema_version must be %s, got %q", i+1, OperationalArchiveSchemaVersion, entry.SchemaVersion)
		}
		switch entry.Operation {
		case "archived":
			if prior, ok := active[entry.ID]; ok && prior.Operation == "archived" {
				return nil, fmt.Errorf("operational archive index line %d has repeated active archived operation %s (prior path %s)", i+1, entry.ID, prior.OriginalPath)
			}
			active[entry.ID] = entry
		case "archived_pending":
			if prior, ok := active[entry.ID]; ok && (prior.Operation == "archived_pending" || prior.Operation == "archived") {
				return nil, fmt.Errorf("operational archive index line %d has repeated pending operation %s (prior line was %s)", i+1, entry.ID, prior.Operation)
			}
			active[entry.ID] = entry
		case "archived_rolled_back", "restored":
			delete(active, entry.ID)
		default:
			return nil, fmt.Errorf("operational archive index line %d has unknown operation %q", i+1, entry.Operation)
		}
	}
	out := make([]OperationalArchiveEntry, 0, len(active))
	for _, entry := range active {
		out = append(out, entry)
	}
	slices.SortFunc(out, func(a, b OperationalArchiveEntry) int {
		if a.Kind != b.Kind {
			return strings.Compare(a.Kind, b.Kind)
		}
		if a.OriginalPath != b.OriginalPath {
			return strings.Compare(a.OriginalPath, b.OriginalPath)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

func writeOperationalArchiveIndexForTest(t testing.TB, data []byte) string {
	t.Helper()
	h := t.TempDir()
	path := OperationalArchiveIndexPath(h)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return h
}

func archiveIndexTestLine(id, operation, kind, original string) string {
	return fmt.Sprintf(`{"schema_version":%q,"id":%q,"operation":%q,"created_at":"2026-07-02T11:55:32Z","kind":%q,"status":"judged","original_path":%q,"archive_path":"archives/operational/files/%s","size":1930,"sha256":"0b0d9bf261a0e8ea860846848db38095e8462a6365722d3879bfd4162f76d1df"}`,
		OperationalArchiveSchemaVersion, id, operation, kind, original, original)
}

func archiveIndexDecodeCases() []string {
	sv := OperationalArchiveSchemaVersion
	return []string{
		archiveIndexTestLine("oparch_a", "archived", "review", "reviews/a/x.json"),
		`{}`,
		`{"schema_version":"` + sv + `"}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived","size":0}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived","size":-0}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived","size":-12}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived","size":01}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived","size":1.0}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived","size":1e3}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived","size":99999999999999999999}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived","size":"12"}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived","size":null}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived","size":-}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived","size":}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived","size":12,}`,
		`{"schema_version":"` + sv + `", "id":"a","operation":"archived"}`,
		`{ "schema_version":"` + sv + `","id":"a","operation":"archived"}`,
		`{"schema_version" : "` + sv + `","id":"a","operation":"archived"}`,
		`{"schema_version":"` + sv + `","id":"a\"b","operation":"archived"}`,
		`{"schema_version":"` + sv + `","id":"a\\b","operation":"archived"}`,
		`{"schema_version":"` + sv + `","id":"aéb","operation":"archived"}`,
		`{"schema_version":"` + sv + `","id":"aéb","operation":"archived"}`,
		"{\"schema_version\":\"" + sv + "\",\"id\":\"a\xffb\",\"operation\":\"archived\"}",
		"{\"schema_version\":\"" + sv + "\",\"id\":\"a\tb\",\"operation\":\"archived\"}",
		"{\"schema_version\":\"" + sv + "\",\"id\":\"a\x7fb\",\"operation\":\"archived\"}",
		`{"schema_version":"` + sv + `","id":"a","id":"b","operation":"archived"}`,
		`{"schema_version":"` + sv + `","ID":"a","operation":"archived"}`,
		`{"schema_version":"` + sv + `","Kind":"review","kind":"work","operation":"archived","id":"a"}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived","extra":"x"}`,
		`{"schema_version":"` + sv + `","id":null,"operation":"archived"}`,
		`{"schema_version":"` + sv + `","id":7,"operation":"archived"}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived"}x`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived"`,
		`{"schema_version":"` + sv + `","id":"a",,"operation":"archived"}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived",}`,
		`{"schema_version":"` + sv + `","id":"a" "operation":"archived"}`,
		`{"schema_version":"` + sv + `","id":"a","operation":"archived}`,
		`{"schema_version":"` + sv + `","id":"","operation":""}`,
		`{"":"x"}`,
		`{"schema_version"}`,
		`{"schema_version":}`,
		`{,}`,
		`{"a"}`,
		`[]`,
		`null`,
		`"x"`,
		`}`,
		`{`,
	}
}

func TestOperationalArchiveIndexLineDecodeMatchesJSON(t *testing.T) {
	for _, line := range archiveIndexDecodeCases() {
		assertArchiveIndexLineDecodeMatchesJSON(t, line)
	}
}

func FuzzOperationalArchiveIndexLineDecode(f *testing.F) {
	for _, line := range archiveIndexDecodeCases() {
		f.Add(line)
	}
	f.Fuzz(func(t *testing.T, line string) {
		assertArchiveIndexLineDecodeMatchesJSON(t, line)
	})
}

func assertArchiveIndexLineDecodeMatchesJSON(t *testing.T, line string) {
	t.Helper()
	var want OperationalArchiveEntry
	wantErr := json.Unmarshal([]byte(line), &want)
	var got OperationalArchiveEntry
	got.ID = "stale"
	gotErr := decodeOperationalArchiveIndexLine(line, &got)
	if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
		t.Fatalf("line %q: error = %v, want %v", line, gotErr, wantErr)
	}
	if wantErr == nil && got != want {
		t.Fatalf("line %q: entry = %+v, want %+v", line, got, want)
	}
}

func TestArchiveIndexPlainASCIIMatchesByteCheck(t *testing.T) {
	plain := func(line string) bool {
		for i := 0; i < len(line); i++ {
			if c := line[i]; c == '\\' || c < 0x20 || c > 0x7e {
				return false
			}
		}
		return true
	}
	base := []byte("abcdefghijklmnopqrstuvw")
	for length := 0; length <= len(base); length++ {
		for pos := 0; pos < length; pos++ {
			for value := 0; value < 256; value++ {
				line := append([]byte(nil), base[:length]...)
				line[pos] = byte(value)
				if got, want := archiveIndexPlainASCII(string(line)), plain(string(line)); got != want {
					t.Fatalf("line %q: got %v want %v", line, got, want)
				}
				for second := 0; second < 256; second += 17 {
					other := append([]byte(nil), line...)
					other[length-1-pos] = byte(second)
					if got, want := archiveIndexPlainASCII(string(other)), plain(string(other)); got != want {
						t.Fatalf("line %q: got %v want %v", other, got, want)
					}
				}
			}
		}
	}
}

func TestLoadOperationalArchiveIndexMatchesReference(t *testing.T) {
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
	}
	cases := map[string]string{
		"empty":           "",
		"blank lines":     "\n\n  \n",
		"valid":           strings.Join(valid, "\n") + "\n",
		"crlf and blanks": "\r\n" + strings.Join(valid, "\r\n\n") + "\r\n",
		"no newline":      valid[0],
		"bad json":        valid[0] + "\n{\"schema_version\":\n",
		"bad schema":      valid[0] + "\n" + strings.Replace(valid[2], sv, "compound.operational_archive.v0.0", 1) + "\n",
		"repeated":        valid[2] + "\n" + valid[2] + "\n",
		"pending twice":   valid[0] + "\n" + valid[0] + "\n",
		"pending after":   valid[1] + "\n" + valid[0] + "\n",
		"unknown op":      strings.Replace(valid[2], `"archived"`, `"moved"`, 1) + "\n",
		"size type":       strings.Replace(valid[2], `"size":1930`, `"size":"1930"`, 1) + "\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			want, wantErr := referenceLoadOperationalArchiveIndex([]byte(body))
			got, gotErr := LoadOperationalArchiveIndex(writeOperationalArchiveIndexForTest(t, []byte(body)))
			if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
				t.Fatalf("error = %v, want %v", gotErr, wantErr)
			}
			if len(got) == 0 && len(want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("entries differ:\n got %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestLoadOperationalArchiveIndexOrdersTiesByID(t *testing.T) {
	lines := []string{
		archiveIndexTestLine("oparch_c", "archived", "review", "reviews/area/x.json"),
		archiveIndexTestLine("oparch_a", "archived_pending", "review", "reviews/area/x.json"),
		archiveIndexTestLine("oparch_b", "archived", "review", "reviews/area/x.json"),
		archiveIndexTestLine("oparch_d", "archived", "lease", "reviews/area/x.json"),
	}
	h := writeOperationalArchiveIndexForTest(t, []byte(strings.Join(lines, "\n")+"\n"))
	for range 5 {
		got, err := LoadOperationalArchiveIndex(h)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, entry := range got {
			ids = append(ids, entry.ID)
		}
		if strings.Join(ids, ",") != "oparch_d,oparch_a,oparch_b,oparch_c" {
			t.Fatalf("order = %v", ids)
		}
	}
}

func TestReadAllPresizedMatchesReadAll(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 4099)
	for _, size := range []int64{-1, 0, 1, 512, int64(len(payload)) - 1, int64(len(payload)), int64(len(payload)) + 7} {
		got, err := readAllPresized(iotest.OneByteReader(bytes.NewReader(payload)), size)
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("size %d one byte: len %d err %v", size, len(got), err)
		}
		got, err = readAllPresized(bytes.NewReader(payload), size)
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("size %d: len %d err %v", size, len(got), err)
		}
	}
	got, err := readAllPresized(iotest.TimeoutReader(bytes.NewReader(payload[:10])), 64)
	if err != iotest.ErrTimeout || !bytes.Equal(got, payload[:10]) {
		t.Fatalf("timeout reader: %q %v", got, err)
	}
}

func BenchmarkLoadOperationalArchiveIndex(b *testing.B) {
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
		entries, err := LoadOperationalArchiveIndex(h)
		if err != nil || len(entries) != 60000 {
			b.Fatalf("entries %d err %v", len(entries), err)
		}
	}
}
