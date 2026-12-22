package authority

import (
	"compound/internal/authority/gitrepository"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var (
	retirementLsofCandidates    = []string{"lsof", "/usr/sbin/lsof", "/usr/bin/lsof"}
	retirementHolderScanTimeout = 30 * time.Second
)

func retirementQuarantineHolders(ctx context.Context, path string, others ...string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("resolve worktree quarantine %s: %w", path, err)
	}
	roots := []string{real, path}
	for _, other := range others {
		if strings.TrimSpace(other) != "" {
			roots = append(roots, other)
		}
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
	scanCtx, cancel := context.WithTimeout(ctx, retirementHolderScanTimeout)
	defer cancel()
	cmd := gitrepository.LSOFCommand(scanCtx, bin, "-n", "-P", "-w", "-F", "pn")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if scanCtx.Err() != nil {
		return fmt.Errorf("lsof did not finish within %s, so no process can be ruled out inside %s", retirementHolderScanTimeout, path)
	}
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
			raw := line[1:]
			decoded := decodeRetirementLsofName(raw)
			for _, root := range roots {
				if retirementPathWithin(raw, root) || retirementPathWithin(decoded, root) {
					holders = append(holders, "pid "+pid+" "+strconv.Quote(decoded))
					break
				}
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

func decodeRetirementLsofName(name string) string {
	if !strings.Contains(name, `\`) {
		return name
	}
	var out strings.Builder
	for i := 0; i < len(name); i++ {
		if name[i] != '\\' || i+1 >= len(name) {
			out.WriteByte(name[i])
			continue
		}
		switch next := name[i+1]; next {
		case '\\':
			out.WriteByte('\\')
		case 't':
			out.WriteByte('\t')
		case 'n':
			out.WriteByte('\n')
		case 'r':
			out.WriteByte('\r')
		case 'b':
			out.WriteByte('\b')
		case 'f':
			out.WriteByte('\f')
		case 'x':
			if i+3 < len(name) {
				if value, err := strconv.ParseUint(name[i+2:i+4], 16, 8); err == nil {
					out.WriteByte(byte(value))
					i += 3
					continue
				}
			}
			out.WriteByte(name[i])
			continue
		default:
			out.WriteByte(name[i])
			continue
		}
		i++
	}
	return out.String()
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
