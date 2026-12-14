package doctor

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type historyRow struct {
	ID int
}

func historyFixture(t testing.TB, n, size int) string {
	t.Helper()
	root := t.TempDir()
	padding := strings.Repeat("x", size)
	for i := range n {
		path := filepath.Join(root, fmt.Sprintf("%04d.json", i))
		body := fmt.Sprintf(`{"ID":%d,"data":%q}`, i, padding)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestHistoryPreservesWalkOrderAcrossBatches(t *testing.T) {
	root := historyFixture(t, 517, 8)
	var want, got []int
	for i := range 517 {
		want = append(want, i)
	}
	for _, name := range []string{"0123x.json", "0222.tmp"} {
		body := `{"ID":-1}`
		if strings.HasSuffix(name, ".json") {
			body += "{"
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	WalkHistory(root, func(row historyRow) { got = append(got, row.ID) })
	if !slices.Equal(got, want) {
		t.Fatalf("history order or filtering changed: %v", got)
	}
}

type historyProbe struct {
	ID    int               `json:"id"`
	Name  string            `json:"name"`
	Peers []json.RawMessage `json:"peers"`
}

func historyReference(root string) []string {
	var out []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		var row historyProbe
		if json.Unmarshal(data, &row) == nil {
			out = append(out, historyProbeKey(row))
		}
		return nil
	})
	return out
}

func historyProbeKey(row historyProbe) string {
	peers := make([]string, len(row.Peers))
	for i, p := range row.Peers {
		peers[i] = string(p)
	}
	return fmt.Sprintf("%d|%s|%q|%v", row.ID, row.Name, peers, row.Peers == nil)
}

func TestHistoryMatchesSerialReadAndDecodeOnDamagedFiles(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	big := strings.Repeat("y", 200000)
	damaged := map[string]string{
		"torn":          `{"id":-1,"name":"torn","peers":["a"`,
		"invalid":       `{"id":-2,"name":"invalid",}`,
		"trailing":      `{"id":-3,"name":"trailing"}{`,
		"empty":         ``,
		"wrongtype":     `{"id":"-4","name":"wrongtype"}`,
		"notobject":     `[-5]`,
		"badpeers":      `{"id":-6,"name":"badpeers","peers":{"x":1}}`,
		"bareword":      `nope`,
		"cutstring":     `{"id":-7,"name":"cut`,
		"nul":           "{\"id\":-8,\"name\":\"nul\"}\x00",
		"rawcontrol":    "{\"id\":-9,\"name\":\"a\nb\"}",
		"bom":           "\xef\xbb\xbf{\"id\":-10,\"name\":\"bom\"}",
		"bigtorn":       `{"id":-11,"name":"` + big,
		"duplicate":     `{"id":10,"name":"first","name":"second","id":11}`,
		"case":          `{"ID":12,"Name":"case","PEERS":[1,{"a":[2]}]}`,
		"badutf8":       "{\"id\":13,\"name\":\"\xff\xfe\"}",
		"surrogate":     `{"id":14,"name":"\ud800"}`,
		"nullpeers":     `{"id":15,"name":"nullpeers","peers":null}`,
		"emptypeers":    `{"id":16,"name":"emptypeers","peers":[]}`,
		"foreign":       `{"schema_version":"other","unrelated":{"deep":[1,2,3]}}`,
		"whitespace":    " \n\t{\"id\":17,\"name\":\"ws\"} \n",
		"bigvalid":      `{"id":18,"name":"bigvalid","pad":"` + big + `"}`,
		"smallafterbig": `{"id":19}`,
	}
	n := 0
	for day := range 4 {
		dir := fmt.Sprintf("2026-12-%02d", day+1)
		for i := range 300 {
			n++
			write(filepath.Join(dir, fmt.Sprintf("c_%04d.json", i)),
				fmt.Sprintf(`{"id":%d,"name":"n%d","pad":%q,"peers":[%d]}`, n, n, strings.Repeat("p", (i*7919)%20000), i%3))
		}
		for name, body := range damaged {
			write(filepath.Join(dir, name+".json"), body)
		}
	}
	write("2026-12-02/ignored.tmp", `{"id":-12}`)
	if err := os.MkdirAll(filepath.Join(root, "2026-12-03", "dir.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "2026-12-01"), filepath.Join(root, "2026-12-04", "link.json")); err != nil {
		t.Fatal(err)
	}
	write("2026-12-04/locked.json", `{"id":20,"name":"locked"}`)
	if err := os.Chmod(filepath.Join(root, "2026-12-04", "locked.json"), 0); err != nil {
		t.Fatal(err)
	}
	want := historyReference(root)
	if len(want) < 1200 {
		t.Fatalf("reference decoded too few rows: %d", len(want))
	}
	for _, key := range want {
		if strings.HasPrefix(key, "-") {
			t.Fatalf("reference accepted a damaged file: %s", key)
		}
	}
	for range 3 {
		var got []string
		WalkHistory(root, func(row historyProbe) { got = append(got, historyProbeKey(row)) })
		if !slices.Equal(got, want) {
			t.Fatalf("WalkHistory differs from a serial ReadFile+Unmarshal walk: got %d rows, want %d", len(got), len(want))
		}
	}
}

func TestHistoryMissingRootVisitsNothing(t *testing.T) {
	called := false
	WalkHistory(filepath.Join(t.TempDir(), "absent"), func(historyRow) { called = true })
	if called {
		t.Fatal("missing root produced a row")
	}
}

func BenchmarkWalkHistory(b *testing.B) {
	root := historyFixture(b, 512, 32768)
	for b.Loop() {
		n := 0
		WalkHistory(root, func(row historyRow) { n++ })
		if n != 512 {
			b.Fatal(n)
		}
	}
}
