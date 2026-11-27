package arch

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	stdstrconv "strconv"
	"strings"
	"testing"
	"testing/fstest"
)

func TestFalsifier4And6_NoForbiddenImports(t *testing.T) {
	if err := checkActivityImports(os.DirFS("..")); err != nil {
		t.Fatal(err)
	}
}

func checkActivityImports(internal fs.FS) error {
	forbidden := map[string]string{
		"compound/internal/mem":        "activity mints zero auto memory candidates (F4)",
		"compound/internal/candidates": "activity mints zero auto memory candidates (F4)",
		"compound/internal/eventstore": "activity segments land only under observed/activity/, never in the event store (F6)",
	}
	fset := token.NewFileSet()
	for _, dir := range []string{"activity", "activity/tier1", "activity/tier1/source", "adapter/awstream"} {
		entries, err := fs.ReadDir(internal, dir)
		if err != nil {
			return err
		}
		scanned := 0
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			filename := path.Join(dir, name)
			body, err := fs.ReadFile(internal, filename)
			if err != nil {
				return err
			}
			file, err := parser.ParseFile(fset, filename, body, parser.ImportsOnly)
			if err != nil {
				return err
			}
			scanned++
			for _, imp := range file.Imports {
				dependency, err := stdstrconv.Unquote(imp.Path.Value)
				if err != nil {
					return fmt.Errorf("%s: %w", filename, err)
				}
				if reason, bad := forbidden[dependency]; bad {
					return fmt.Errorf("%s imports forbidden package %q — %s", filename, dependency, reason)
				}
			}
		}
		if scanned == 0 {
			return fmt.Errorf("%s contains no production Go files", dir)
		}
	}
	return nil
}

func TestActivityImportGuardCoverage(t *testing.T) {
	files := fstest.MapFS{}
	allowed := &fstest.MapFile{Data: []byte("package fixture\nimport _ \"time\"")}
	blocked := &fstest.MapFile{Data: []byte("package fixture\nimport _ \"compound/internal/mem\"")}
	dependencies := map[string]string{
		"activity/drain.go":               "compound/internal/mem",
		"activity/tier1/collector.go":     "compound/internal/candidates",
		"activity/tier1/source/editor.go": "compound/internal/eventstore",
		"adapter/awstream/normalize.go":   "compound/internal/mem",
	}
	for name := range dependencies {
		files[name] = allowed
	}
	for _, name := range []string{"activity/drain_test.go", "activity/_ignored.go", "activity/.hidden.go", "activity/testdata/sample.go", "activity/tier1/source/separate/package.go"} {
		files[name] = blocked
	}
	if err := checkActivityImports(files); err != nil {
		t.Fatal(err)
	}
	for name, dependency := range dependencies {
		files[name] = &fstest.MapFile{Data: []byte("package fixture\nimport _ `" + dependency + "`")}
		err := checkActivityImports(files)
		if err == nil || !strings.Contains(err.Error(), name+" imports forbidden package "+stdstrconv.Quote(dependency)) {
			t.Fatalf("expected %s to report %s, got %v", name, dependency, err)
		}
		files[name] = allowed
	}
	delete(files, "activity/drain.go")
	if err := checkActivityImports(files); err == nil || !strings.Contains(err.Error(), "activity contains no production Go files") {
		t.Fatalf("expected an empty production package to fail, got %v", err)
	}
}
