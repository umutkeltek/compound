package tooldoor

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

const (
	envMCPorter = "COMPOUND_TOOL_DOOR_MCPORTER"
	envDeno     = "COMPOUND_TOOL_DOOR_DENO"
)

type Binaries struct {
	MCPorter string
	Deno     string
	Sandbox  string
}

func ResolveBinaries() Binaries {
	return Binaries{
		MCPorter: findBinary(envMCPorter, "mcporter"),
		Deno:     findBinary(envDeno, "deno"),
		Sandbox:  sandboxExec(),
	}
}

func sandboxExec() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	if info, err := os.Stat("/usr/bin/sandbox-exec"); err == nil && !info.IsDir() {
		return "/usr/bin/sandbox-exec"
	}
	return ""
}

func findBinary(envName, name string) string {
	if override := os.Getenv(envName); override != "" {
		if executable(override) {
			return override
		}
		return ""
	}
	if found, err := exec.LookPath(name); err == nil {
		return found
	}
	candidates := []string{"/opt/homebrew/bin", "/usr/local/bin"}
	if userHome, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(userHome, ".local", "bin"), filepath.Join(userHome, ".deno", "bin"), filepath.Join(userHome, ".bun", "bin"))
	}
	for _, dir := range candidates {
		path := filepath.Join(dir, name)
		if executable(path) {
			return path
		}
	}
	return ""
}

func executable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

func runQuiet(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = nil
	cmd.Stdin = nil
	err := cmd.Run()
	return stdout.Bytes(), err
}
