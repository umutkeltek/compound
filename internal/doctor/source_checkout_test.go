package doctor

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsCompoundSourceCheckout(t *testing.T) {
	cases := map[string]struct {
		gomod string
		want  bool
	}{
		"compound module":     {gomod: "module compound\n\ngo 1.24\n", want: true},
		"someone else module": {gomod: "module example.invalid/tasklist\n", want: false},
		"no go.mod":           {gomod: "", want: false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.gomod != "" {
				if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(tc.gomod), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := IsCompoundSourceCheckout(dir); got != tc.want {
				t.Fatalf("IsCompoundSourceCheckout = %v, want %v", got, tc.want)
			}
		})
	}
}
