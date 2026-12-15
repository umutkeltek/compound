package home

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var _ = RegisterProfileRoots(filepath.Join(".switchback", "config", "claude"), filepath.Join(".switchback", "config", "codex"))

type guardAccount struct {
	home, installed, scratch string
}

func newGuardAccount(t *testing.T) guardAccount {
	t.Helper()
	root := t.TempDir()
	a := guardAccount{home: filepath.Join(root, "account"), scratch: filepath.Join(root, "scratch", "compound")}
	a.installed = filepath.Join(a.home, ".local", "bin", "compound")
	for _, dir := range []string{
		filepath.Join(a.home, ".claude"),
		filepath.Join(a.home, ".codex"),
		filepath.Join(a.home, ".switchback", "config", "claude", "seat1"),
		filepath.Dir(a.installed),
		filepath.Dir(a.scratch),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{a.installed, a.scratch} {
		if err := os.WriteFile(file, []byte("binary"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	savedHome, savedExe := AccountHome, RunningExecutable
	t.Cleanup(func() { AccountHome, RunningExecutable = savedHome, savedExe })
	AccountHome = func() string { return a.home }
	a.runAs(a.scratch)
	return a
}

func (a guardAccount) runAs(exe string) {
	RunningExecutable = func() (string, error) { return exe, nil }
}

func symlink(t *testing.T, target, link string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	return link
}

func TestGuardProfileWriteRefusesScratchBuildsOnRealProfiles(t *testing.T) {
	a := newGuardAccount(t)
	outside := t.TempDir()
	canon := filepath.Join(outside, "canon")
	if err := os.MkdirAll(canon, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.home, ".claude", "settings.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	real := map[string]string{
		"settings":             filepath.Join(a.home, ".claude", "settings.json"),
		"claude.json":          filepath.Join(a.home, ".claude.json"),
		"profile dir":          filepath.Join(a.home, ".claude"),
		"seat":                 filepath.Join(a.home, ".switchback", "config", "claude", "seat1", "settings.json"),
		"new seat":             filepath.Join(a.home, ".switchback", "config", "claude", "new", "sub", "settings.json"),
		"codex":                filepath.Join(a.home, ".codex", "hooks.json"),
		"opencode":             filepath.Join(a.home, ".config", "opencode", "plugin", "compound.js"),
		"symlinked dir":        filepath.Join(symlink(t, filepath.Join(a.home, ".claude"), filepath.Join(outside, "cfg")), "settings.json"),
		"symlinked seat":       filepath.Join(symlink(t, filepath.Join(a.home, ".switchback", "config", "claude", "seat1"), filepath.Join(outside, "seat")), "settings.json"),
		"symlinked file":       symlink(t, filepath.Join(a.home, ".claude", "settings.json"), filepath.Join(outside, "settings.json")),
		"symlinked home":       filepath.Join(symlink(t, a.home, filepath.Join(outside, "home")), ".claude", "settings.json"),
		"link out of profile":  filepath.Join(symlink(t, canon, filepath.Join(a.home, ".claude", "skills", "Browser")), "SKILL.md"),
		"switchback codex dir": filepath.Join(a.home, ".switchback", "config", "codex", "seat2", "hooks.json"),
	}
	if runtime.GOOS == "darwin" {
		real["other case"] = filepath.Join(a.home, ".CLAUDE", "settings.json")
	}
	notReal := []string{
		filepath.Join(outside, "base", ".claude", "settings.json"),
		filepath.Join(canon, "SKILL.md"),
		filepath.Join(a.home, ".compound", "config", "installed-hooks.yaml"),
		filepath.Join(a.home, "Projects", "repo", ".claude", "settings.local.json"),
		filepath.Join(a.home, ".claude-other", "settings.json"),
	}
	t.Setenv("PATH", filepath.Dir(a.scratch))
	t.Setenv("GOBIN", filepath.Dir(a.scratch))
	for name, path := range real {
		err := GuardProfileWrite(path)
		if err == nil || !strings.Contains(err.Error(), "not the installed compound") {
			t.Errorf("%s %s: err %v, want a refusal", name, path, err)
		}
	}
	for _, path := range notReal {
		if err := GuardProfileWrite(path); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	a.runAs(a.installed)
	for name, path := range real {
		if err := GuardProfileWrite(path); err != nil {
			t.Errorf("installed %s: %v", name, err)
		}
	}
	a.runAs(symlink(t, a.installed, filepath.Join(outside, "bin", "compound")))
	if err := GuardProfileWrite(real["settings"]); err != nil {
		t.Errorf("symlink to the installed compound: %v", err)
	}
	copied := filepath.Join(outside, "copy", "compound")
	if err := os.MkdirAll(filepath.Dir(copied), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copied, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.runAs(copied)
	if err := GuardProfileWrite(real["settings"]); err == nil {
		t.Error("a copy with the installed name passed")
	}
}

func TestInstalledCompoundIgnoresPathAndGobin(t *testing.T) {
	a := newGuardAccount(t)
	t.Setenv("PATH", filepath.Dir(a.scratch))
	t.Setenv("GOBIN", filepath.Dir(a.scratch))
	t.Setenv("HOME", filepath.Dir(filepath.Dir(a.scratch)))
	if installed, _ := RunningInstalledCompound(); installed {
		t.Fatal("PATH, GOBIN and HOME made the scratch build look installed")
	}
	if IsInstalledCompoundPath(a.scratch, a.home) {
		t.Fatal("scratch build counted as installed")
	}
	if err := os.Remove(a.installed); err != nil {
		t.Fatal(err)
	}
	symlink(t, a.scratch, a.installed)
	if !IsInstalledCompoundPath(a.scratch, a.home) {
		t.Fatal("the binary the installed path resolves to is installed")
	}
}

var profileNameLiterals = []string{".claude", ".claude.json", ".codex", ".omp", "opencode", ".switchback", "settings.json", "settings.local.json", "hooks.json"}

var fileMutators = []string{"WriteFile", "Create", "CreateTemp", "OpenFile", "Rename", "Remove", "RemoveAll", "Mkdir", "MkdirAll", "Symlink", "Link", "Chmod", "Truncate", "OpenRoot"}

var profileWriterPackages = []string{"hookplan", "profiles"}

var mustGuard = map[string][]string{
	"internal/hookplan/install.go":           {"lockProfileSettings", "writeHookConfigAtomically", "removeHookConfig"},
	"internal/hookplan/owned_file.go":        {"publishOwnedFile", "uninstall"},
	"internal/hookplan/claude_plugin.go":     {"ClearClaudePluginOff", "writeClaudePluginFile"},
	"internal/hookplan/skill_bundles.go":     {"openSkillsTarget"},
	"internal/profiles/profiles.go":          {"Sync"},
	"internal/harness/skill_adapter.go":      {"InstallSkillAdapters"},
	"internal/harness/codex_subscription.go": {"writeCodexSubscriptionSnapshot"},
}

var unguardedWriters = map[string]string{
	"internal/corpus/refresh.go Refresh":                   "opencode is a transcript format name here; it writes Compound corpus state",
	"internal/hookplan/delivery.go writeDeliveryReport":    "writes Compound home delivery reports",
	"internal/hookplan/delivery.go withDeliveryStateLock":  "locks Compound home delivery state",
	"internal/hookplan/delivery.go writeDeliveryState":     "writes Compound home delivery state",
	"internal/hookplan/delivery.go writePrivateJSONAtomic": "writes Compound home delivery state",
	"internal/hookplan/owned_file.go readOwnedFile":        "opens read-only",
}

type writerScan struct {
	unguarded []string
	guarded   map[string]bool
}

func scanProfileWriters(name, file string, src any) (writerScan, error) {
	out := writerScan{guarded: map[string]bool{}}
	parsed, err := parser.ParseFile(token.NewFileSet(), file, src, 0)
	if err != nil {
		return out, err
	}
	strict := slices.Contains(profileWriterPackages, parsed.Name.Name)
	for _, decl := range parsed.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		named, mutates, guarded := false, false, false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BasicLit:
				if v, err := strconv.Unquote(x.Value); x.Kind == token.STRING && err == nil && slices.Contains(profileNameLiterals, v) {
					named = true
				}
			case *ast.CallExpr:
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); ok && (id.Name == "os" && slices.Contains(fileMutators, sel.Sel.Name) || id.Name == "syscall" && sel.Sel.Name == "Open") {
					mutates = true
				}
				if sel.Sel.Name == "GuardProfileWrite" {
					guarded = true
				}
			case *ast.Ident:
				if x.Name == "GuardProfileWrite" {
					guarded = true
				}
			}
			return true
		})
		if guarded {
			out.guarded[fn.Name.Name] = true
		}
		if mutates && !guarded && (named || strict) {
			out.unguarded = append(out.unguarded, name+" "+fn.Name.Name)
		}
	}
	return out, nil
}

func TestEveryProfileWriterGoesThroughGuardProfileWrite(t *testing.T) {
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	probe, err := scanProfileWriters("probe.go", "probe.go", `package probe
import "os"
func write(base string) error { return os.WriteFile(filepath.Join(base, ".claude", "settings.json"), nil, 0o600) }
func guarded(path string) error {
	if err := home.GuardProfileWrite(path); err != nil {
		return err
	}
	return os.WriteFile(path+"/settings.json", nil, 0o600)
}`)
	if err != nil || !slices.Equal(probe.unguarded, []string{"probe.go write"}) {
		t.Fatalf("the scan does not see an unguarded writer: %v %v", probe.unguarded, err)
	}
	var found []string
	guarded := map[string]map[string]bool{}
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(repo, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, _ := filepath.Rel(repo, path)
			rel = filepath.ToSlash(rel)
			scan, err := scanProfileWriters(rel, path, nil)
			if err != nil {
				return err
			}
			found = append(found, scan.unguarded...)
			guarded[rel] = scan.guarded
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, writer := range found {
		if _, ok := unguardedWriters[writer]; !ok {
			t.Errorf("%s writes files near profile names without home.GuardProfileWrite; route it through the guard or, if it never writes a profile, add it to unguardedWriters with the reason", writer)
		}
	}
	for file, funcs := range mustGuard {
		for _, fn := range funcs {
			if !guarded[file][fn] {
				t.Errorf("%s %s no longer calls home.GuardProfileWrite", file, fn)
			}
		}
	}
}
