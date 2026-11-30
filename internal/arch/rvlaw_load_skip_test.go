package arch

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	strconvpkg "strconv"
	"strings"
	"testing"
)

const rvlawLoadSkipBaseline = "rvlaw-load-skip-baseline.tsv"

var rvlawLoadSignal = regexp.MustCompile(`(?i)(load_?av(g|erage)|^load[0-9]*$|loadskip|busy|contention|overload)`)

func rvlawIsSkipCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch sel.Sel.Name {
	case "Skip", "Skipf", "SkipNow":
		return true
	}
	return false
}

func rvlawReadsLoad(nodes ...ast.Node) bool {
	found := false
	for _, node := range nodes {
		if node == nil {
			continue
		}
		ast.Inspect(node, func(n ast.Node) bool {
			if found {
				return false
			}
			switch v := n.(type) {
			case *ast.Ident:
				found = rvlawLoadSignal.MatchString(v.Name)
			case *ast.BasicLit:
				if v.Kind == token.STRING {
					if text, err := strconvpkg.Unquote(v.Value); err == nil {
						found = strings.Contains(strings.ToLower(text), "loadavg")
					}
				}
			}
			return !found
		})
	}
	return found
}

func rvlawLoadGuards(stack []ast.Node) []ast.Node {
	var guards []ast.Node
	for _, node := range stack {
		switch v := node.(type) {
		case *ast.IfStmt:
			if v.Init != nil {
				guards = append(guards, v.Init)
			}
			guards = append(guards, v.Cond)
		case *ast.SwitchStmt:
			if v.Init != nil {
				guards = append(guards, v.Init)
			}
			if v.Tag != nil {
				guards = append(guards, v.Tag)
			}
		case *ast.CaseClause:
			for _, expr := range v.List {
				guards = append(guards, expr)
			}
		}
	}
	return guards
}

func rvlawCountLoadSkips(fset *token.FileSet, src []byte, name string) (int, error) {
	file, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return 0, err
	}
	count := 0
	var stack []ast.Node
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		if call, ok := n.(*ast.CallExpr); ok && rvlawIsSkipCall(call) {
			if rvlawReadsLoad(rvlawLoadGuards(stack)...) {
				count++
			}
		}
		stack = append(stack, n)
		return true
	})
	return count, nil
}

func rvlawScanLoadSkips(root string, trees ...string) (map[string]int, error) {
	out := map[string]int{}
	fset := token.NewFileSet()
	for _, tree := range trees {
		base := filepath.Join(root, tree)
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				if name := entry.Name(); name == "testdata" || name == "node_modules" || name == "vendor" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(entry.Name(), "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			n, err := rvlawCountLoadSkips(fset, src, path)
			if err != nil {
				return err
			}
			if n > 0 {
				rel, err := filepath.Rel(root, path)
				if err != nil {
					return err
				}
				out[filepath.ToSlash(rel)] = n
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func rvlawReadLoadSkipBaseline(path string) (map[string]int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		file, countText, ok := strings.Cut(line, "\t")
		if !ok {
			return nil, fmt.Errorf("baseline line %q is not <file><TAB><count>", line)
		}
		n, err := strconvpkg.Atoi(countText)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("baseline line %q has no positive count", line)
		}
		out[file] = n
	}
	return out, nil
}

func rvlawCompareLoadSkips(found, baseline map[string]int) (grown, shrunk []string) {
	for file, n := range found {
		if n > baseline[file] {
			grown = append(grown, fmt.Sprintf("%s: %d load-based skip(s), baseline allows %d", file, n, baseline[file]))
		}
	}
	for file, allowed := range baseline {
		if found[file] < allowed {
			shrunk = append(shrunk, fmt.Sprintf("%s: %d load-based skip(s) left, baseline still allows %d", file, found[file], allowed))
		}
	}
	sort.Strings(grown)
	sort.Strings(shrunk)
	return grown, shrunk
}

func TestLaw_TestSkip_NeverOnMachineLoad(t *testing.T) {
	root := clockGuardRepoRoot(t)
	found, err := rvlawScanLoadSkips(root, "adapters", "cmd", "internal", "scripts")
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := rvlawReadLoadSkipBaseline(filepath.Join(root, "internal", "arch", rvlawLoadSkipBaseline))
	if err != nil {
		t.Fatalf("read load-skip baseline: %v", err)
	}
	grown, shrunk := rvlawCompareLoadSkips(found, baseline)
	var problems []string
	if len(grown) > 0 {
		problems = append(problems, "a test skips when the machine is busy. A skipped test is a test nobody sees fail. Do not read load average, compare load with the CPU count or probe for a busy machine before t.Skip. Measure CPU time of the work under test (syscall.Getrusage), or count the work done, and assert that number instead of wall time.\n  "+strings.Join(grown, "\n  "))
	}
	if len(shrunk) > 0 {
		problems = append(problems, "the baseline may only shrink: lower or remove these lines in internal/arch/"+rvlawLoadSkipBaseline+" in the same commit.\n  "+strings.Join(shrunk, "\n  "))
	}
	if len(problems) > 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
}

func TestLaw_TestSkip_LoadDetectorExact(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int
	}{
		{"load average init", "if load, ok := loadAverageOneMinute(); ok && load > 4 { t.Skip(\"busy\") }", 1},
		{"nested under breaker", "if tripped { if load, ok := probeLoadavg(); ok && load > 2 { t.Skipf(\"x\") }; t.Fatal(\"y\") }", 1},
		{"busy probe", "if machineBusy() { t.SkipNow() }", 1},
		{"proc file", "if raw, _ := os.ReadFile(\"/proc/loadavg\"); len(raw) > 0 { b.Skip() }", 1},
		{"switch on overload", "switch { case overloaded(): t.Skip() }", 1},
		{"cpu count alone", "if runtime.NumCPU() < 2 { t.Skip(\"needs two cpus\") }", 0},
		{"short mode", "if testing.Short() { t.Skip(\"the machine is busy\") }", 0},
		{"fixture loader", "if err := loadFixture(); err != nil { t.Skip(err) }", 0},
		{"skip not under load", "if load := 3; load > 2 { t.Log(\"x\") }; t.Skip()", 0},
		{"two skips", "if loadavg() > 1 { t.Skip() }; if isBusy { t.Skip() }", 2},
	}
	for _, tc := range cases {
		src := "package sample\n\nfunc TestSample(t *testing.T) {\n" + tc.body + "\n}\n"
		got, err := rvlawCountLoadSkips(token.NewFileSet(), []byte(src), "sample_test.go")
		if err != nil {
			t.Fatalf("%s: parse: %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("%s: counted %d load-based skips, want %d", tc.name, got, tc.want)
		}
	}
	grown, shrunk := rvlawCompareLoadSkips(map[string]int{"a_test.go": 2, "c_test.go": 1}, map[string]int{"a_test.go": 1, "b_test.go": 1})
	if len(grown) != 2 || len(shrunk) != 1 || !strings.HasPrefix(shrunk[0], "b_test.go") {
		t.Fatalf("compare: grown=%q shrunk=%q", grown, shrunk)
	}
}
