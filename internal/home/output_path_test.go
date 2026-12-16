package home

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func profileSnapshot(t *testing.T, dirs ...string) []string {
	t.Helper()
	var out []string
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				out = append(out, path+" error "+err.Error())
				return nil
			}
			info, _ := os.Lstat(path)
			body, _ := os.ReadFile(path)
			out = append(out, path+" "+info.Mode().String()+" "+string(body))
			return nil
		})
	}
	return out
}

func seededProfile(t *testing.T) (guardAccount, string) {
	t.Helper()
	a := newGuardAccount(t)
	t.Setenv("HOME", a.home)
	settings := filepath.Join(a.home, ".claude", "settings.json")
	if err := os.WriteFile(settings, []byte("{\"hooks\":{}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return a, settings
}

func expectOutputRefusal(t *testing.T, name string, err error, before []string, dirs ...string) {
	t.Helper()
	if !errors.Is(err, ErrOutputInProfile) {
		t.Errorf("%s: err %v, want ErrOutputInProfile", name, err)
	}
	if after := profileSnapshot(t, dirs...); !slices.Equal(before, after) {
		t.Errorf("%s changed the profile:\nbefore %v\nafter  %v", name, before, after)
	}
}

func TestGuardOutputPathRefusesProfilesEvenForTheInstalledCompound(t *testing.T) {
	a, settings := seededProfile(t)
	outside := t.TempDir()
	hop := filepath.Join(symlink(t, filepath.Join(a.home, ".claude", "skills"), filepath.Join(outside, "hop")))
	if err := os.MkdirAll(filepath.Join(a.home, ".claude", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	refused := map[string]string{
		"settings":         settings,
		"new file":         filepath.Join(a.home, ".claude", "new", "deep", "out.json"),
		"tilde":            "~/.claude/settings.json",
		"tilde spaced":     " ~/.claude/settings.json",
		"seat":             filepath.Join(a.home, ".switchback", "config", "claude", "seat1", "settings.json"),
		"codex":            filepath.Join(a.home, ".codex", "config.toml"),
		"claude.json":      filepath.Join(a.home, ".claude.json"),
		"symlinked parent": filepath.Join(symlink(t, filepath.Join(a.home, ".claude"), filepath.Join(outside, "cfg")), "settings.json"),
		"symlinked file":   symlink(t, settings, filepath.Join(outside, "out.json")),
		"dotdot via link":  hop + string(filepath.Separator) + ".." + string(filepath.Separator) + "settings.json",
		"profile dir":      filepath.Join(a.home, ".claude"),
	}
	allowed := []string{
		filepath.Join(outside, "report.json"),
		filepath.Join(outside, "new", "dir", "report.json"),
		filepath.Join(a.home, "Projects", "repo", ".claude", "settings"+".local.json"),
		filepath.Join(a.home, ".compound", "reviews", "x.json"),
		filepath.Join(a.home, ".claude-other", "x.json"),
		"",
	}
	for _, exe := range []string{a.scratch, a.installed} {
		a.runAs(exe)
		for name, path := range refused {
			if err := GuardOutputPath(path); !errors.Is(err, ErrOutputInProfile) {
				t.Errorf("%s as %s: err %v, want a refusal", name, exe, err)
			}
		}
		for _, path := range allowed {
			if err := GuardOutputPath(path); err != nil {
				t.Errorf("%q as %s: %v", path, exe, err)
			}
		}
	}
}

func TestOutputDoorRefusalLeavesProfileUntouched(t *testing.T) {
	a, settings := seededProfile(t)
	a.runAs(a.installed)
	profile := filepath.Join(a.home, ".claude")
	outside := t.TempDir()
	link := symlink(t, settings, filepath.Join(outside, "out.json"))
	before := profileSnapshot(t, profile, outside)
	expectOutputRefusal(t, "write", WriteOutputFile(settings, []byte("x"), 0o644), before, profile, outside)
	expectOutputRefusal(t, "write with parents", WriteOutputFileWithParents(filepath.Join(profile, "a", "b", "c.json"), []byte("x"), 0o644), before, profile, outside)
	expectOutputRefusal(t, "mkdir", CreateOutputDir(filepath.Join(profile, "a", "b"), 0o755), before, profile, outside)
	_, err := OpenOutputFile(filepath.Join(profile, "new.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	expectOutputRefusal(t, "open", err, before, profile, outside)
	expectOutputRefusal(t, "write through symlink", WriteOutputFile(link, []byte("x"), 0o644), before, profile, outside)

	target := filepath.Join(outside, "real.json")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	allowedLink := symlink(t, target, filepath.Join(outside, "alias.json"))
	if err := WriteOutputFile(allowedLink, []byte("new"), 0o644); err != nil {
		t.Fatalf("an allowed symlinked output was refused: %v", err)
	}
	if body, _ := os.ReadFile(target); string(body) != "new" {
		t.Fatalf("write through an allowed symlink did not reach its target: %q", body)
	}
	if err := WriteOutputFileWithParents(filepath.Join(outside, "x", "y", "z.json"), []byte("ok"), 0o600); err != nil {
		t.Fatalf("an allowed nested output was refused: %v", err)
	}
	if info, err := os.Stat(filepath.Join(outside, "x", "y", "z.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("allowed output: %v %v", info, err)
	}
	if _, err := OpenOutputFile(filepath.Join(outside, "x", "y", "z.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("O_EXCL on an existing output: %v", err)
	}
	if _, err := OpenOutputFile(allowedLink, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("O_EXCL on a symlink must not follow it: %v", err)
	}
}

func TestResolveHomeRefusesAnExplicitHomeInsideAProfile(t *testing.T) {
	a, _ := seededProfile(t)
	profile := filepath.Join(a.home, ".claude")
	before := profileSnapshot(t, profile)
	inside := filepath.Join(profile, "compound-home")
	_, err := ResolveHome(inside)
	expectOutputRefusal(t, "flag home", err, before, profile)
	t.Setenv("COMPOUND_HOME", inside)
	_, err = ResolveHome("")
	expectOutputRefusal(t, "env home", err, before, profile)
	_, err = Resolve("")
	expectOutputRefusal(t, "resolve", err, before, profile)
	ok := filepath.Join(t.TempDir(), "home")
	t.Setenv("COMPOUND_HOME", ok)
	if got, err := ResolveHome(""); err != nil || got.Path != ok {
		t.Fatalf("an allowed home: %v %v", got, err)
	}
}

func TestOpenOutputRootRefusesProfilesAndHoldsTheAllowedParent(t *testing.T) {
	a, settings := seededProfile(t)
	profile := filepath.Join(a.home, ".claude")
	outside := t.TempDir()
	linked := symlink(t, profile, filepath.Join(outside, "linked"))
	before := profileSnapshot(t, profile)
	for _, path := range []string{settings, filepath.Join(profile, "new.json"), filepath.Join(linked, "new.json"), filepath.Join(a.home, ".claude.json")} {
		_, err := OpenOutputRoot(path)
		expectOutputRefusal(t, "open root of "+path, err, before, profile)
	}
	root, err := OpenOutputRoot(filepath.Join(outside, "report.json"))
	if err != nil {
		t.Fatalf("allowed parent: %v", err)
	}
	defer root.Close()
	f, name, err := CreateOutputTemp(root, "report.json", "publish", 0o600)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if info, err := os.Stat(filepath.Join(outside, name)); err != nil || info.Mode().Perm() != 0o600 || !strings.HasPrefix(name, ".report.json.") {
		t.Fatalf("temp beside the allowed output: %q %v %v", name, info, err)
	}
}

func TestHomeOutputSitesRefuseProfiles(t *testing.T) {
	a, _ := seededProfile(t)
	profile := filepath.Join(a.home, ".claude")
	before := profileSnapshot(t, profile)
	homePath := filepath.Join(t.TempDir(), "home")
	store, err := NewArtifactStore(homePath)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := store.Put([]byte("artifact"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = store.Materialize(ref, filepath.Join(profile, "sub", "artifact.bin"), 0o644)
	expectOutputRefusal(t, "artifact materialize", err, before, profile)
	_, err = beginArchivePublication(homePath, filepath.Join(profile, "sub", "backup.tar.gz"))
	expectOutputRefusal(t, "archive publication", err, before, profile)
	elsewhere := filepath.Join(t.TempDir(), "a", "artifact.bin")
	if _, _, err := store.Materialize(ref, elsewhere, 0o644); err != nil {
		t.Fatalf("materialize outside the profiles: %v", err)
	}
}

var outputFlagLiteral = regexp.MustCompile(`^--((?:[a-z]+-)*(?:out|output|target|dir|export|baseline|root)(?:-[a-z]+)*|env-file)( [A-Z_]+)?$`)

var outputFlagName = regexp.MustCompile(`^((?:[a-z]+-)*(?:out|output|target|dir|export|baseline|root)(?:-[a-z]+)*|env-file)$`)

var flagRegistrars = []string{"String", "StringVar", "Var", "Func", "TextVar"}

var mustUseOutputDoor = map[string][]string{
	"cmd/compound/bench.go":                    {"runBenchConvert"},
	"internal/hook/note_use.go":                {"RunNoteUse"},
	"cmd/compound/latenttax_cli.go":            {"writeLatentTaxFile"},
	"cmd/compound/experiential_smoke.go":       {"runExperientialSmoke", "writeExperientialJSONFile", "writeFrictionsJSONL"},
	"internal/release/public_export.go":        {"ExportPublic"},
	"internal/release/private_audit_export.go": {"ExportPrivateAudit"},
	"internal/product/essence.go":              {"RunEssenceCLI"},
	"internal/act/devdb.go":                    {"MergeEnvFile"},
	"cmd/compound/main.go":                     {"cmdSchema", "recordReviewFinding"},
	"internal/home/artifact_store.go":          {"Materialize"},
	"cmd/compound/console_pair.go":             {"consolePairOutput"},
	"cmd/compound/home_restore_resume.go":      {"writeNewFile"},
	"internal/home/archive.go":                 {"beginArchivePublication"},
	"internal/home/home.go":                    {"explicitHome"},
	"internal/harness/permissions.go":          {"withPermissionApplyLock"},
	"internal/mem/harness_memory_digest.go":    {"WriteHarnessDigestAtomic"},
	"internal/hook/lesson_ledger.go":           {"writeFileAtomic"},
	"cmd/compound/proof_check.go":              {"proofCheckCaptureOutPath", "probeWriteCapability", "proofCheckWriteReportBytesWithCustody"},
}

var outputFlagNonWriters = map[string]string{
	"cmd/compound/console.go acquireConsoleLifecycleLock":                                     "--console-dir is read; the lock lives in the user cache folder",
	"internal/hook/lesson_index.go readLessonIndexBytes":                                      "opens the --out index read-only to compare with the new one",
	"internal/hook/lesson_ledger.go lockLessonIndexBuild":                                     "locks a file under the resolved Compound home, not --out",
	"cmd/compound/memory_engine_config.go clearMemoryEngineConfig":                            "writes the engine config under the resolved Compound home, not --out",
	"cmd/compound/memory_engine_config.go writeMemoryEngineConfig":                            "writes the engine config under the resolved Compound home, not --out",
	"internal/authority/gitrepository/committed_content_compat.go committedDiffCheckOlderGit": "--absolute-git-dir is a git argument",
	"internal/authority/gitrepository/index_lock.go readIndexLockFile":                        "--absolute-git-dir is a git argument",
	"internal/contract/repo_kind_worktree.go readRegularGitMetadata":                          "--absolute-git-dir is a git argument",
	"internal/tooldoor/gateway.go CallWithImages":                                             "--output is an mcporter argument; the image folder comes from the tool door, not a command flag",
	"internal/tooldoor/pin.go pin":                                                            "--root is an mcporter argument; the root is the tool door's own folder",
	"internal/work/work.go Open":                                                              "opens the work store under the resolved Compound home",
}

const outputFlagCallDepth = 3

type outputFunc struct {
	file, flag string
	door, mut  token.Pos
	calls      []string
}

func (f *outputFunc) undoored() bool {
	return f.mut != token.NoPos && (f.door == token.NoPos || f.door > f.mut)
}

func outputFlagIn(n ast.Node) string {
	switch x := n.(type) {
	case *ast.BasicLit:
		if v, err := strconv.Unquote(x.Value); x.Kind == token.STRING && err == nil && outputFlagLiteral.MatchString(v) {
			return v
		}
	case *ast.CallExpr:
		sel, ok := x.Fun.(*ast.SelectorExpr)
		if !ok || !slices.Contains(flagRegistrars, sel.Sel.Name) {
			return ""
		}
		for _, arg := range x.Args {
			if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if v, err := strconv.Unquote(lit.Value); err == nil && outputFlagName.MatchString(v) {
					return "-" + v
				}
				return ""
			}
		}
	}
	return ""
}

func scanOutputFuncs(rel, file string, src any, into map[string]*outputFunc) error {
	parsed, err := parser.ParseFile(token.NewFileSet(), file, src, 0)
	if err != nil {
		return err
	}
	for _, decl := range parsed.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		info := &outputFunc{file: rel}
		handles := fileHandleParams(fn)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if assign, ok := n.(*ast.AssignStmt); ok && len(assign.Rhs) == 1 && opensHandle(assign.Rhs[0]) {
				if id, ok := assign.Lhs[0].(*ast.Ident); ok {
					handles[id.Name] = true
				}
			}
			return true
		})
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if v := outputFlagIn(n); v != "" && info.flag == "" {
				info.flag = v
			}
			if call, ok := n.(*ast.CallExpr); ok {
				if isGuardCall(call) && info.door == token.NoPos {
					info.door = call.Pos()
				}
				if isMutatingCall(call, handles) && info.mut == token.NoPos {
					info.mut = call.Pos()
				}
				if id, ok := call.Fun.(*ast.Ident); ok {
					info.calls = append(info.calls, id.Name)
				}
			}
			return true
		})
		if fn.Recv == nil || into[fn.Name.Name] == nil {
			into[fn.Name.Name] = info
		}
	}
	return nil
}

func undooredOutputWriters(pkg map[string]*outputFunc) []string {
	seen := map[string]bool{}
	var out []string
	add := func(name string, f *outputFunc) {
		key := f.file + " " + name
		if !seen[key] {
			seen[key] = true
			out = append(out, key)
		}
	}
	for name, f := range pkg {
		if f.flag == "" {
			continue
		}
		if f.undoored() {
			add(name, f)
		}
		if f.door != token.NoPos {
			continue
		}
		visited := map[string]bool{name: true}
		next := f.calls
		for depth := 0; depth < outputFlagCallDepth && len(next) > 0; depth++ {
			var deeper []string
			for _, callee := range next {
				c, ok := pkg[callee]
				if !ok || visited[callee] || c.flag != "" {
					continue
				}
				visited[callee] = true
				if c.undoored() {
					add(callee, c)
				}
				if c.door == token.NoPos {
					deeper = append(deeper, c.calls...)
				}
			}
			next = deeper
		}
	}
	slices.Sort(out)
	return out
}

func TestEveryOutputFlagWriterGoesThroughTheOutputDoor(t *testing.T) {
	probe := map[string]*outputFunc{}
	err := scanOutputFuncs("probe.go", "probe.go", `package probe
import ("flag"; "os")
func direct(args []string) error { return os.WriteFile(valueFlag(args, "--out"), nil, 0o644) }
func viaHelper(args []string) error { return save(valueFlag(args, "--report-dir DIR")) }
func save(path string) error { return os.MkdirAll(path, 0o755) }
func registered(fs *flag.FlagSet) error { p := fs.String("out", "", ""); return os.WriteFile(*p, nil, 0o644) }
func doored(args []string) error { return home.WriteOutputFile(valueFlag(args, "--out"), nil, 0o644) }
func guardedHelper(args []string) error { p := valueFlag(args, "--target"); if err := home.GuardOutputPath(p); err != nil { return err }; return save(p) }
func reader(args []string) error { _, err := os.ReadFile(valueFlag(args, "--out")); return err }
func other(args []string) error { return os.WriteFile(valueFlag(args, "--direction"), nil, 0o644) }
func deep(args []string) error { return hop(valueFlag(args, "--report-out")) }
func hop(path string) error { return hopAgain(path) }
func hopAgain(path string) error { return writeLast(path) }
func writeLast(path string) error { return os.WriteFile(path, nil, 0o644) }
func tooDeep(args []string) error { return far1(valueFlag(args, "--far-out")) }
func far1(path string) error { return far2(path) }
func far2(path string) error { return far3(path) }
func far3(path string) error { return far4(path) }
func far4(path string) error { return os.WriteFile(path, nil, 0o644) }
func stops(args []string) error { return doorHop(valueFlag(args, "--stop-out")) }
func doorHop(path string) error { if err := home.GuardOutputPath(path); err != nil { return err }; return afterDoor(path) }
func afterDoor(path string) error { return os.WriteFile(path, nil, 0o644) }`, probe)
	want := []string{"probe.go direct", "probe.go registered", "probe.go save", "probe.go writeLast"}
	if got := undooredOutputWriters(probe); err != nil || !slices.Equal(got, want) {
		t.Fatalf("the output scan does not see every undoored writer: %v %v", got, err)
	}
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	pkgs := map[string]map[string]*outputFunc{}
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(repo, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, _ := filepath.Rel(repo, path)
			rel = filepath.ToSlash(rel)
			dir := filepath.Dir(rel)
			if pkgs[dir] == nil {
				pkgs[dir] = map[string]*outputFunc{}
			}
			return scanOutputFuncs(rel, path, nil, pkgs[dir])
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, pkg := range pkgs {
		for _, writer := range undooredOutputWriters(pkg) {
			if _, ok := outputFlagNonWriters[writer]; !ok {
				t.Errorf("%s writes a path named by a command flag without the output door; route it through home.WriteOutputFile, home.CreateOutputDir or home.GuardOutputPath, or, if it never writes the flag's path, add it to outputFlagNonWriters with the reason", writer)
			}
		}
	}
	for file, funcs := range mustUseOutputDoor {
		pkg := pkgs[filepath.ToSlash(filepath.Dir(file))]
		for _, name := range funcs {
			f := pkg[name]
			if f == nil || f.file != file || f.door == token.NoPos || f.undoored() {
				t.Errorf("%s %s no longer goes through the output door before it writes", file, name)
			}
		}
	}
}
