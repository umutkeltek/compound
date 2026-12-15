package home

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
)

var AccountHome = func() string {
	if u, err := user.Current(); err == nil && strings.TrimSpace(u.HomeDir) != "" {
		return u.HomeDir
	}
	home, _ := os.UserHomeDir()
	return home
}

var RunningExecutable = os.Executable

var accountProfileRoots = [][]string{
	{".claude"},
	{".claude.json"},
	{".codex"},
	{".config", "opencode"},
	{".omp"},
}

func RegisterProfileRoots(rel ...string) bool {
	for _, r := range rel {
		accountProfileRoots = append(accountProfileRoots, strings.Split(filepath.ToSlash(r), "/"))
	}
	return true
}

func InstalledCompoundPath(account string) string {
	if strings.TrimSpace(account) == "" {
		return ""
	}
	return filepath.Join(account, ".local", "bin", "compound")
}

func RealPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = filepath.Clean(path)
	}
	rest := ""
	for cur := abs; ; cur = filepath.Dir(cur) {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(resolved, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		rest = filepath.Join(filepath.Base(cur), rest)
	}
}

func IsInstalledCompoundPath(program, account string) bool {
	installed := InstalledCompoundPath(account)
	if installed == "" || strings.TrimSpace(program) == "" {
		return false
	}
	want, err := filepath.EvalSymlinks(installed)
	if err != nil {
		return false
	}
	got, err := filepath.EvalSymlinks(program)
	if err != nil {
		return false
	}
	return samePath(got, want)
}

func RunningInstalledCompound() (bool, string) {
	exe, err := RunningExecutable()
	if err != nil {
		return false, ""
	}
	return IsInstalledCompoundPath(exe, AccountHome()), exe
}

func AccountProfileLocation(path string) (string, bool) {
	account := strings.TrimSpace(AccountHome())
	if account == "" {
		return "", false
	}
	lexical, err := filepath.Abs(path)
	if err != nil {
		lexical = filepath.Clean(path)
	}
	dests := []string{lexical, RealPath(path)}
	for _, parts := range accountProfileRoots {
		plain := filepath.Join(append([]string{account}, parts...)...)
		for _, root := range []string{plain, RealPath(plain)} {
			for _, dest := range dests {
				if samePath(dest, root) || hasPathPrefix(dest, root) {
					return plain, true
				}
			}
		}
	}
	return "", false
}

func GuardProfileWrite(path string) error {
	root, real := AccountProfileLocation(path)
	if !real {
		return nil
	}
	installed, exe := RunningInstalledCompound()
	if installed {
		return nil
	}
	if exe == "" {
		exe = "this program"
	}
	return fmt.Errorf("%s is inside the account's own profile %s, and %s is not the installed compound (%s), so it may not change it; run the installed compound, or point --base, --config-dir and HOME at a temporary folder", path, root, exe, InstalledCompoundPath(AccountHome()))
}

func samePath(a, b string) bool {
	if runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func hasPathPrefix(path, root string) bool {
	prefix := strings.TrimSuffix(root, string(filepath.Separator)) + string(filepath.Separator)
	if runtime.GOOS == "darwin" {
		return strings.HasPrefix(strings.ToLower(path), strings.ToLower(prefix))
	}
	return strings.HasPrefix(path, prefix)
}
