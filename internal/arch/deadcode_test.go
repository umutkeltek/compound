package arch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeadcodeRejectsNewUncalledFunction(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"deadcode.mod", "deadcode.sum"} {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		write("internal/arch/"+name, string(b))
	}
	write("go.mod", "module compound\n\ngo 1.27.1\n")
	write("internal/arch/deadcode-baseline.txt", "compound/internal/sample Old\n")
	write("cmd/sample/main.go", `package main
import "compound/internal/sample"
func main(){ sample.Live() }
`)
	const original = `package sample
func Old(){}
func Live(){}
`
	write("internal/sample/sample.go", original)
	if err := checkDeadcode(root); err != nil {
		t.Fatal(err)
	}
	write("internal/sample/sample.go", "\n"+original+"func Planted(){}\n")
	if err := checkDeadcode(root); err == nil || err.Error() != "new unreachable functions: compound/internal/sample Planted" {
		t.Fatalf("planted function verdict: %v", err)
	}
	write("internal/sample/sample.go", strings.Replace(original, "Live(){}", "Live(){ Old() }", 1))
	if err := checkDeadcode(root); err != nil {
		t.Fatal(err)
	}
}

func TestDeadcodeBaseline(t *testing.T) {
	if err := checkDeadcode(repoRoot); err != nil {
		t.Fatal(err)
	}
}
