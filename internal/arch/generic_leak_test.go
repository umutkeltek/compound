package arch

import (
	"os"
	"strings"
	"testing"
	"unicode"
)

func TestGenericLeakPrefilter(t *testing.T) {
	email := "person@" + "synthetic.tld"
	families := []string{"Uſerſ", "HOME", "hOmE"}
	for _, name := range []string{"Users", "home"} {
		first := rune(name[0])
		for r := first; ; {
			families = append(families, string(r)+name[1:])
			r = unicode.SimpleFold(r)
			if r == first {
				break
			}
		}
	}
	for _, family := range families {
		path := "/" + family + "/synthetic"
		for _, tc := range []struct{ line, want string }{
			{path, path},
			{"n/a " + path, path},
			{"person@example.com " + path, path},
			{path + " " + email, email},
			{email, email},
			{"a@b /", ""},
			{"relative" + path, ""},
		} {
			if got := findGenericLeak(tc.line); got != tc.want {
				t.Errorf("findGenericLeak(%q) = %q, want %q", tc.line, got, tc.want)
			}
		}
	}
}

func BenchmarkFindGenericLeak(b *testing.B) {
	src, err := os.ReadFile("arch.go")
	if err != nil {
		b.Fatal(err)
	}
	lines := strings.Split(string(src), "\n")
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for b.Loop() {
		for _, line := range lines {
			findGenericLeak(line)
		}
	}
}
