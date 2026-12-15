package authority

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

var retirementLsofCandidates = []string{"lsof", "/usr/sbin/lsof", "/usr/bin/lsof"}

func retirementQuarantineHolders(ctx context.Context, path, original string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("resolve worktree quarantine %s: %w", path, err)
	}
	bin := ""
	for _, candidate := range retirementLsofCandidates {
		if found, err := exec.LookPath(candidate); err == nil {
			bin = found
			break
		}
	}
	if bin == "" {
		return fmt.Errorf("lsof is not available, so no process can be ruled out inside %s", path)
	}
	out, err := exec.CommandContext(ctx, bin, "-n", "-P", "-w", "-F", "pn").Output()
	if err != nil {
		return fmt.Errorf("lsof could not list open files, so no process can be ruled out inside %s: %w", path, err)
	}
	pid := ""
	var holders []string
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid = line[1:]
		case 'n':
			name := line[1:]
			if retirementPathWithin(name, real) || retirementPathWithin(name, path) || retirementPathWithin(name, original) {
				holders = append(holders, "pid "+pid+" "+name)
			}
		}
	}
	if len(holders) > 0 {
		if len(holders) > 5 {
			holders = append(holders[:5], fmt.Sprintf("and %d more", len(holders)-5))
		}
		return fmt.Errorf("processes still use the worktree: %s", strings.Join(holders, "; "))
	}
	return nil
}

func retirementPathWithin(name, root string) bool {
	return name == root || strings.HasPrefix(name, root+string(filepath.Separator))
}

func retirementHiddenIndexEntries(ctx context.Context, git WorktreeRetirementGit, path string) (bool, error) {
	out, err := git.Run(ctx, path, "ls-files", "-v")
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(out, "\n") {
		if len(line) < 2 || line[1] != ' ' {
			continue
		}
		if tag := line[0]; tag == 'S' || (tag >= 'a' && tag <= 'z') {
			return true, nil
		}
	}
	return false, nil
}
