package hook

import (
	"fmt"
	"os"
	"path/filepath"

	"compound/internal/home"
)

func guardProfileWrite(o *setupOptions, homePath string, matchHome bool, configDir string) error {
	if o.check {
		return nil
	}
	if matchHome && !o.force {
		want := filepath.Join(o.base, ".compound")
		if home.RealPath(homePath) != home.RealPath(want) {
			return fmt.Errorf("COMPOUND_HOME is %s, but the profiles under %s belong to %s; set COMPOUND_HOME=%s with --base %s, use --check to read only, or pass --force", homePath, o.base, want, want, o.base)
		}
	}
	targets := []string{o.base}
	if configDir != "" {
		if filepath.IsAbs(configDir) {
			targets = append(targets, configDir)
		} else {
			targets = append(targets, filepath.Join(o.base, configDir))
		}
	}
	account := home.AccountHome()
	for _, target := range targets {
		_, real := home.AccountProfileLocation(target)
		if !real && (account == "" || home.RealPath(target) != home.RealPath(account)) {
			continue
		}
		installed, exe := home.RunningInstalledCompound()
		if installed {
			return nil
		}
		if exe == "" {
			exe = "this program"
		}
		standard := home.InstalledCompoundPath(account)
		advice := "run the installed compound, or use --check to read only"
		if _, err := os.Lstat(standard); os.IsNotExist(err) {
			advice = fmt.Sprintf("if you installed Compound in another folder, link it once: mkdir -p %q && ln -s %q %q", filepath.Dir(standard), exe, standard)
		}
		return fmt.Errorf("%s is not the installed compound (%s), so it may not change your own profiles under %s, even with --force; %s", exe, standard, target, advice)
	}
	return nil
}
