package hook

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"

	"compound/internal/hookplan"
)

var accountHome = func() string {
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

var runningExecutable = os.Executable

func resolvedPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	if parent, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		return filepath.Join(parent, filepath.Base(abs))
	}
	return abs
}

func guardProfileWrite(o *setupOptions, homePath string, matchHome bool) error {
	if o.check || o.force {
		return nil
	}
	if matchHome {
		want := filepath.Join(o.base, ".compound")
		if resolvedPath(homePath) != resolvedPath(want) {
			return fmt.Errorf("COMPOUND_HOME is %s, but the profiles under %s belong to %s; set COMPOUND_HOME=%s with --base %s, use --check to read only, or pass --force", homePath, o.base, want, want, o.base)
		}
	}
	account := accountHome()
	if account == "" || resolvedPath(o.base) != resolvedPath(account) {
		return nil
	}
	exe, err := runningExecutable()
	if err != nil {
		return fmt.Errorf("cannot tell which compound is running (%v), so it may not change the profiles under %s; pass --force to write anyway", err, o.base)
	}
	if installed, _ := hookplan.IsInstalledCompound(exe, account); installed {
		return nil
	}
	return fmt.Errorf("%s is not the installed compound (%v), so it may not change your own profiles under %s; run the installed compound, use --check to read only, or pass --force", exe, hookplan.InstalledCompoundCandidates(account), o.base)
}
