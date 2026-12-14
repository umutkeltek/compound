package home

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

func checkOperationalArchiveIndexMentioning(t *testing.T, h, body string, values []string) {
	t.Helper()
	full, fullErr := LoadOperationalArchiveIndex(h)
	for _, value := range values {
		got, err := LoadOperationalArchiveIndexMentioning(h, value)
		if got == nil && err == nil {
			for _, entry := range full {
				if entry.OriginalPath == value {
					t.Fatalf("value %q skipped but index holds %+v\n%s", value, entry, body)
				}
			}
			continue
		}
		if fmt.Sprint(err) != fmt.Sprint(fullErr) || !reflect.DeepEqual(got, full) {
			t.Fatalf("value %q = %+v %v, want %+v %v\n%s", value, got, err, full, fullErr, body)
		}
	}
}

func TestLoadOperationalArchiveIndexMentioningMatchesFullLoad(t *testing.T) {
	sv := OperationalArchiveSchemaVersion
	long := "work/work/work_memory_refresh_0f6b2f9ea8a1efb9_r3.json"
	valid := []string{
		archiveIndexTestLine("oparch_1", "archived", "work", "work/work/b.json"),
		archiveIndexTestLine("oparch_2", "archived", "work", "rework/work/b.json"),
		archiveIndexTestLine("oparch_3", "archived", "work", "x/"+long),
		archiveIndexTestLine("oparch_4", "archived", "work", long),
		archiveIndexTestLine("oparch_4", "restored", "work", long),
		archiveIndexTestLine("oparch_5", "archived", "review", "work/work/c.json"),
	}
	escaped := `{"schema_version":"` + sv + `","id":"oparch_6","operation":"archived","kind":"work","original_path":"work\/work\/e.json"}`
	unicode := `{"schema_version":"` + sv + `","id":"oparch_7","operation":"archived","kind":"work","original_path":"work/work/\u0066.json"}`
	spaced := `{"schema_version":"` + sv + `", "id":"oparch_8","operation":"archived","kind":"work","original_path": "work/work/s.json"}`
	values := []string{
		"work/work/b.json", "work/work/c.json", "work/work/e.json", "work/work/f.json", "work/work/s.json",
		"work/work/missing.json", long, "work/work/memory_refresh_0f6b2f9ea8a1efb9_r3.json",
		"work/work/q\".json", "work/work/café.json", "", "b.json",
	}
	cases := map[string]string{
		"empty":       "",
		"valid":       strings.Join(valid, "\n") + "\n",
		"restored":    valid[3] + "\n" + valid[4] + "\n",
		"tail only":   valid[1] + "\n" + valid[2] + "\n",
		"escaped":     valid[0] + "\n" + escaped + "\n",
		"unicode":     unicode + "\n",
		"spaced":      spaced + "\n",
		"no newline":  valid[0],
		"bad json":    valid[0] + "\n{\"schema_version\":\n",
		"bad schema":  strings.Replace(valid[0], sv, "compound.operational_archive.v0.0", 1) + "\n",
		"repeated":    valid[0] + "\n" + valid[0] + "\n",
		"unknown op":  strings.Replace(valid[5], `"archived"`, `"moved"`, 1) + "\n",
		"crlf blanks": "\r\n" + strings.Join(valid, "\r\n\n") + "\r\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			checkOperationalArchiveIndexMentioning(t, writeOperationalArchiveIndexForTest(t, []byte(body)), body, values)
		})
	}
	t.Run("skips the parse", func(t *testing.T) {
		h := writeOperationalArchiveIndexForTest(t, []byte(cases["valid"]))
		for _, value := range []string{"work/work/missing.json", "work/work/memory_refresh_0f6b2f9ea8a1efb9_r3.json"} {
			got, err := LoadOperationalArchiveIndexMentioning(h, value)
			if err != nil || got != nil {
				t.Fatalf("value %q = %v %v, want a skipped parse", value, got, err)
			}
		}
		for _, value := range []string{"work/work/b.json", long} {
			got, err := LoadOperationalArchiveIndexMentioning(h, value)
			if err != nil || len(got) == 0 {
				t.Fatalf("value %q = %v %v, want the parsed index", value, got, err)
			}
		}
		h = writeOperationalArchiveIndexForTest(t, []byte(cases["unicode"]))
		got, err := LoadOperationalArchiveIndexMentioning(h, "work/work/f.json")
		if err != nil || len(got) != 1 || got[0].OriginalPath != "work/work/f.json" {
			t.Fatalf("escaped value = %v %v, want the parsed entry", got, err)
		}
	})
	t.Run("missing", func(t *testing.T) {
		got, err := LoadOperationalArchiveIndexMentioning(t.TempDir(), "work/work/b.json")
		if err != nil || got != nil {
			t.Fatalf("missing index = %v %v", got, err)
		}
	})
}

func TestLoadOperationalArchiveIndexMentioningRandomJournals(t *testing.T) {
	rng := rand.New(rand.NewSource(20261214))
	ops := []string{"archived", "archived", "archived_pending", "archived_rolled_back", "restored"}
	var values []string
	for i := range 6 {
		values = append(values, fmt.Sprintf("work/work/work_item_with_a_long_name_%d.json", i))
	}
	for round := range 300 {
		var buf strings.Builder
		for range rng.Intn(12) {
			original := values[rng.Intn(len(values))]
			if rng.Intn(5) == 0 {
				original = "x" + original
			}
			line := archiveIndexTestLine(fmt.Sprintf("oparch_%d", rng.Intn(5)), ops[rng.Intn(len(ops))], "work", original)
			if rng.Intn(10) == 0 {
				line = strings.ReplaceAll(line, "work/work/", `work\/work\/`)
			}
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
		body := buf.String()
		t.Run(fmt.Sprint(round), func(t *testing.T) {
			checkOperationalArchiveIndexMentioning(t, writeOperationalArchiveIndexForTest(t, []byte(body)), body, values)
		})
	}
}
