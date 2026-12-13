package arch

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func checkDeadcode(root string) error {
	baseline, err := os.ReadFile(filepath.Join(root, "internal/arch/deadcode-baseline.txt"))
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for line := range strings.Lines(string(baseline)) {
		known[strings.TrimSpace(line)] = true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "tool", "-modfile=internal/arch/deadcode.mod", "deadcode", "-f", `{{range .Funcs}}{{printf "%s %s\n" $.Path .Name}}{{end}}`, "./cmd/...", "./internal/...")
	cmd.Dir = root
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return fmt.Errorf("deadcode: %w: %s", err, exit.Stderr)
		}
		return err
	}
	var added []string
	for line := range strings.Lines(string(out)) {
		name := strings.TrimSpace(line)
		if name != "" && !known[name] && !known[runtime.GOOS+" "+name] {
			added = append(added, name)
		}
	}
	if len(added) > 0 {
		return fmt.Errorf("new unreachable functions: %s", strings.Join(added, ", "))
	}
	return nil
}
