package gitrepository

import (
	"context"
	"os/exec"
	"runtime"
)

const lsofBoundedShell = `ulimit -n 1024 2>/dev/null; exec "$0" "$@"`

func LSOFCommand(ctx context.Context, binary string, args ...string) *exec.Cmd {
	path, err := exec.LookPath(binary)
	if err != nil || runtime.GOOS != "linux" {
		return exec.CommandContext(ctx, binary, args...)
	}
	return exec.CommandContext(ctx, "/bin/sh", append([]string{"-c", lsofBoundedShell, path}, args...)...)
}
