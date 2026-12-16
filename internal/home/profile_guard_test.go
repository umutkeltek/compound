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
		filepath.Join(a.home, "Projects", "repo", ".claude", "settings"+".local.json"),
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

var profileNameLiterals = []string{".claude", ".claude.json", ".codex", ".omp", "opencode", ".switchback", "settings.json", "settings" + ".local.json", "hooks.json"}

var fileMutators = []string{"WriteFile", "Create", "CreateTemp", "OpenFile", "Rename", "Remove", "RemoveAll", "Mkdir", "MkdirAll", "Symlink", "Link", "Chmod", "Truncate"}

var anyReceiverMutators = []string{"OpenFile", "Rename", "Remove", "RemoveAll", "Mkdir", "MkdirAll", "Symlink", "Link", "WriteFile", "Chtimes", "Lchown", "Chown"}

var functionValuedMutators = []string{"createTemp", "rename", "remove", "removeAll", "writeFile", "mkdirAll", "openFile", "symlink"}

var syscallMutatorPrefixes = []string{"Open", "Creat", "Rename", "Unlink", "Mkdir", "Symlink", "Link", "Chmod", "Fchmod", "Truncate", "Ftruncate", "Exchangedata", "Clonefile", "Rmdir"}

var handleWriters = []string{"Write", "WriteString", "WriteAt", "ReadFrom", "Truncate", "Chmod"}

var handleOpeners = []string{"OpenFile", "Create", "CreateTemp", "createTemp", "openFile"}

var profileWriterPackages = []string{"hookplan", "profiles"}

var profileWriterFiles = []string{
	"internal/harness/permissions.go",
	"internal/contract/instructions.go",
	"internal/act/file_artifact_mutation.go",
	"internal/act/config_key_mutation.go",
}

var mustGuard = map[string][]string{
	"internal/hookplan/install.go":           {"lockProfileSettings", "writeHookConfigAtomically", "removeHookConfig"},
	"internal/hookplan/owned_file.go":        {"publishOwnedFile", "uninstall"},
	"internal/hookplan/claude_plugin.go":     {"ClearClaudePluginOff", "writeClaudePluginFile"},
	"internal/hookplan/skill_bundles.go":     {"openSkillsTarget"},
	"internal/profiles/profiles.go":          {"Sync"},
	"internal/harness/skill_adapter.go":      {"InstallSkillAdapters"},
	"internal/harness/codex_subscription.go": {"writeCodexSubscriptionSnapshot"},
	"internal/harness/permissions.go":        {"ApplyPermissions", "recoverPermissionApplyPending", "beginPermissionTargetPublication", "beginPermissionRecoveryPublication", "cleanupPublishedPermissionRecovery", "cleanupUnusedPermissionRecovery", "cleanupInterruptedPermissionCreation", "quarantineAndRemovePermissionLeaf", "writePermissionRootedReplacement", "writePermissionFileAtomicMode"},
	"internal/contract/instructions.go":      {"materializeInstructionBlockWithFS"},
	"internal/act/file_artifact_mutation.go": {"open", "restorePreImage"},
	"internal/act/config_key_mutation.go":    {"publishMode"},
	"internal/home/atomic_write.go":          {"WriteFileAtomic"},
	"internal/home/rooted_cas.go":            {"beginRootedFileCAS"},
	"internal/home/rooted_file.go":           {"EnsureRootedDirectoryDurable", "writeRootedNewFileDurable", "RemoveRootedRegularFileDurableValidated", "RecoverRootedRegularFileRemovalDurableValidated", "RemoveRootedRegularFileIfCurrent"},
}

var unguardedWriters = map[string]string{
	"internal/corpus/refresh.go Refresh":                       "opencode is a transcript format name here; it writes Compound corpus state",
	"internal/hookplan/delivery.go writeDeliveryReport":        "writes Compound home delivery reports",
	"internal/hookplan/delivery.go withDeliveryStateLock":      "locks Compound home delivery state",
	"internal/hookplan/delivery.go writeDeliveryState":         "writes Compound home delivery state",
	"internal/hookplan/delivery.go writePrivateJSONAtomic":     "writes Compound home delivery state and roster records",
	"internal/hookplan/owned_file.go readOwnedFile":            "opens read-only",
	"internal/act/config_key_mutation.go snapshot":             "opens read-only",
	"internal/harness/permissions.go removePermissionPending":  "removes the pending record under the Compound home",
	"internal/hookplan/skill_bundles.go installSkillBundle":    "writes inside the root that openSkillsTarget opens only after GuardProfileWrite",
	"internal/hookplan/skill_bundles.go lockSkillsTarget":      "writes inside the root that openSkillsTarget opens only after GuardProfileWrite",
	"internal/hookplan/skill_bundles.go removeOwnManifestTemp": "writes inside the root that openSkillsTarget opens only after GuardProfileWrite",
	"internal/hookplan/skill_bundles.go removeOwnTemp":         "writes inside the root that openSkillsTarget opens only after GuardProfileWrite",
	"internal/hookplan/skill_bundles.go removeSkillBundle":     "writes inside the root that openSkillsTarget opens only after GuardProfileWrite",
	"internal/hookplan/skill_bundles.go saveSkillsManifest":    "writes inside the root that openSkillsTarget opens only after GuardProfileWrite",
	"internal/hookplan/skill_bundles.go writeSkillFile":        "writes inside the root that openSkillsTarget opens only after GuardProfileWrite",
}

type writerScan struct {
	unguarded []string
	guarded   map[string]bool
}

var guardCalls = []string{"GuardProfileWrite", "GuardOutputPath", "CreateOutputDir", "OpenOutputFile", "WriteOutputFile", "WriteOutputFileWithParents", "OpenOutputRoot", "CreateOutputTemp"}

func isGuardCall(call *ast.CallExpr) bool {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return slices.Contains(guardCalls, fn.Name)
	case *ast.SelectorExpr:
		return slices.Contains(guardCalls, fn.Sel.Name)
	}
	return false
}

func fileHandleParams(fn *ast.FuncDecl) map[string]bool {
	handles := map[string]bool{}
	for _, list := range []*ast.FieldList{fn.Recv, fn.Type.Params} {
		if list == nil {
			continue
		}
		for _, field := range list.List {
			star, ok := field.Type.(*ast.StarExpr)
			if !ok {
				continue
			}
			sel, ok := star.X.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "File" {
				continue
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "os" {
				for _, name := range field.Names {
					handles[name.Name] = true
				}
			}
		}
	}
	return handles
}

func isMutatingCall(call *ast.CallExpr, handles map[string]bool) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	name := sel.Sel.Name
	if id, ok := sel.X.(*ast.Ident); ok {
		switch {
		case id.Name == "os" && slices.Contains(fileMutators, name):
			return true
		case id.Name == "syscall" || id.Name == "unix":
			for _, prefix := range syscallMutatorPrefixes {
				if strings.HasPrefix(name, prefix) {
					return true
				}
			}
			return false
		case handles[id.Name] && slices.Contains(handleWriters, name):
			return true
		}
	}
	return slices.Contains(anyReceiverMutators, name) || slices.Contains(functionValuedMutators, name)
}

func opensHandle(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && slices.Contains(handleOpeners, sel.Sel.Name)
}

func scanProfileWriters(name, file string, src any) (writerScan, error) {
	out := writerScan{guarded: map[string]bool{}}
	parsed, err := parser.ParseFile(token.NewFileSet(), file, src, 0)
	if err != nil {
		return out, err
	}
	strict := slices.Contains(profileWriterPackages, parsed.Name.Name) || slices.Contains(profileWriterFiles, name)
	for _, decl := range parsed.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		handles := fileHandleParams(fn)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if assign, ok := n.(*ast.AssignStmt); ok && len(assign.Rhs) == 1 && opensHandle(assign.Rhs[0]) {
				if id, ok := assign.Lhs[0].(*ast.Ident); ok {
					handles[id.Name] = true
				}
			}
			return true
		})
		named := false
		firstGuard, firstMutation := token.NoPos, token.NoPos
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BasicLit:
				if v, err := strconv.Unquote(x.Value); x.Kind == token.STRING && err == nil && slices.Contains(profileNameLiterals, v) {
					named = true
				}
			case *ast.CallExpr:
				if isGuardCall(x) && firstGuard == token.NoPos {
					firstGuard = x.Pos()
				}
				if isMutatingCall(x, handles) && firstMutation == token.NoPos {
					firstMutation = x.Pos()
				}
			}
			return true
		})
		guarded := firstGuard != token.NoPos && (firstMutation == token.NoPos || firstGuard < firstMutation)
		if guarded {
			out.guarded[fn.Name.Name] = true
		}
		if firstMutation != token.NoPos && !guarded && (named || strict) {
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
	probe, err := scanProfileWriters("internal/harness/permissions.go", "probe.go", `package probe
import "os"
func write(base string) error { return os.WriteFile(filepath.Join(base, ".claude", "settings.json"), nil, 0o600) }
func guarded(path string) error {
	if err := home.GuardProfileWrite(path); err != nil {
		return err
	}
	return os.WriteFile(path+"/settings.json", nil, 0o600)
}
func late(path string) error {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return err
	}
	return home.GuardProfileWrite(path)
}
func rooted(root *os.Root) error { return root.Rename("a", "b") }
func handle(f *os.File) error { _, err := f.Write(nil); return err }
func opened(root *os.Root) error {
	f, err := root.OpenFile("a", os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString("x")
	return err
}
func unixRename(dir int) error { return unix.Renameat(dir, "a", dir, "b") }
func valued(ops fsOps) error { return ops.rename("a", "b") }
func reads(root *os.Root, f *os.File) error { _, err := root.Open("a"); f.Read(nil); return err }`)
	want := []string{"write", "late", "rooted", "handle", "opened", "unixRename", "valued"}
	for i := range want {
		want[i] = "internal/harness/permissions.go " + want[i]
	}
	if err != nil || !slices.Equal(probe.unguarded, want) {
		t.Fatalf("the scan does not see every unguarded writer: %v %v", probe.unguarded, err)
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

func TestSharedWriteHelpersRefuseRealProfilesFromAScratchBuild(t *testing.T) {
	a := newGuardAccount(t)
	dir := filepath.Join(a.home, ".claude")
	settings := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settings, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot := func() []string {
		var out []string
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil {
				body, _ := os.ReadFile(path)
				out = append(out, path+"="+string(body))
			}
			return nil
		})
		return out
	}
	before := snapshot()
	refused := func(name string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "not the installed compound") {
			t.Errorf("%s: err %v, want a refusal", name, err)
		}
		if after := snapshot(); !slices.Equal(before, after) {
			t.Errorf("%s changed the profile: %v", name, after)
		}
	}
	refused("atomic write", WriteFileAtomic(settings, []byte("x"), 0o600))
	refused("rooted new file", WriteRootedNewFileDurable(a.home, filepath.Join(dir, "new.json"), "test", []byte("x"), 0o600))
	refused("rooted immutable file", WriteRootedImmutableFileDurable(a.home, filepath.Join(dir, "new.json"), "test", []byte("x"), 0o600))
	refused("rooted directory", EnsureRootedDirectoryDurable(a.home, filepath.Join(dir, "sub"), "test", 0o755))
	refused("rooted removal", RemoveRootedRegularFileDurable(a.home, settings, "test"))
	refused("rooted recovery removal", RecoverRootedRegularFileRemovalDurableValidated(a.home, settings, "test", nil))
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	info, err := root.Lstat("settings.json")
	if err != nil {
		t.Fatal(err)
	}
	refused("rooted removal if current", RemoveRootedRegularFileIfCurrent(root, "settings.json", "test", []byte("{}\n"), info))
	_, err = BeginRootedFileCAS(root, "settings.json", ".recovery", []byte("{}\n"), info, []byte("x"), info)
	refused("rooted CAS", err)

	elsewhere := filepath.Join(t.TempDir(), "state.json")
	if err := WriteFileAtomic(elsewhere, []byte("ok"), 0o600); err != nil {
		t.Fatalf("a write outside the profiles was refused: %v", err)
	}
	a.runAs(a.installed)
	if err := WriteFileAtomic(settings, []byte("{\"ok\":true}\n"), 0o600); err != nil {
		t.Fatalf("the installed compound was refused: %v", err)
	}
}
