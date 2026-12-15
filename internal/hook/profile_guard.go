package hook

import (
	"fmt"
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
		return fmt.Errorf("%s is not the installed compound (%s), so it may not change your own profiles under %s, even with --force; run the installed compound, or use --check to read only", exe, home.InstalledCompoundPath(account), target)
	}
	return nil
}
