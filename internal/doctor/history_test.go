package doctor

import (
	"fmt"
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
