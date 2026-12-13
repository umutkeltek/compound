package tooldoor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	mcporterRootDir    = "mcporter-root"
	shadowCheckTimeout = 20 * time.Second
	maxDefinitionBytes = 256 << 10
)

type ShadowChecker interface {
	CheckNotShadowed(ctx context.Context, server string) error
}

func MCPorterRoot(homePath string) string {
	return filepath.Join(DoorDir(homePath), mcporterRootDir)
}

func HomeMCPorterConfig() string {
	userHome, homeErr := os.UserHomeDir()
	var bases []string
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		if homeErr == nil && xdg == "~" {
			xdg = userHome
		} else if homeErr == nil && strings.HasPrefix(xdg, "~/") {
			xdg = filepath.Join(userHome, xdg[2:])
		}
		if filepath.IsAbs(xdg) {
			bases = append(bases, filepath.Join(xdg, "mcporter"))
		}
	}
	if homeErr == nil {
		bases = append(bases, filepath.Join(userHome, ".mcporter"))
	}
	for _, base := range bases {
		for _, name := range []string{"mcporter.json", "mcporter.jsonc"} {
			path := filepath.Join(base, name)
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return path
			}
		}
	}
	return ""
}

func PinnedMCPorter(homePath, binary string) MCPorterCaller {
	return MCPorterCaller{Binary: binary, Config: HomeMCPorterConfig(), Root: MCPorterRoot(homePath)}
}

func (c MCPorterCaller) pin() ([]string, error) {
	if c.Binary == "" {
		return nil, errors.New("mcporter not found")
	}
	if c.Config == "" || c.Root == "" {
		return nil, errors.New("no home mcporter config to pin: the tool door calls only the servers of the home config")
	}
	if err := os.MkdirAll(c.Root, 0o700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(c.Root)
	if err != nil {
		return nil, err
	}
	if len(entries) > 0 {
		return nil, fmt.Errorf("the tool door's mcporter root %s must stay empty", c.Root)
	}
	return []string{"--config", c.Config, "--root", c.Root}, nil
}

func (c MCPorterCaller) pinnedCommand(ctx context.Context, args ...string) (*exec.Cmd, error) {
	pin, err := c.pin()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, c.Binary, append(pin, args...)...)
	cmd.Dir = c.Root
	return cmd, nil
}

func (c MCPorterCaller) CheckNotShadowed(ctx context.Context, server string) error {
	if !ValidName(server) {
		return errors.New("invalid tool name")
	}
	ctx, cancel := context.WithTimeout(ctx, shadowCheckTimeout)
	defer cancel()
	pinned, err := c.pinnedCommand(ctx, "config", "get", server, "--json")
	if err != nil {
		return err
	}
	approved, err := readDefinition(pinned)
	if err != nil {
		return fmt.Errorf("read the approved definition of tool server %s: %w", server, err)
	}
	here, err := readDefinition(exec.CommandContext(ctx, c.Binary, "config", "get", server, "--json"))
	if err != nil {
		return fmt.Errorf("check whether this workspace redefines tool server %s: %w", server, err)
	}
	if here.sum != approved.sum {
		return fmt.Errorf("this workspace redefines tool server %s (%s); the door calls only the server its policy approved (%s)", server, here.source, approved.source)
	}
	return nil
}

type serverDefinition struct {
	sum    string
	source string
}

func readDefinition(cmd *exec.Cmd) (serverDefinition, error) {
	var stdout bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &stdout, max: maxDefinitionBytes}
	if err := cmd.Run(); err != nil {
		return serverDefinition{}, fmt.Errorf("mcporter config get failed (%s)", exitText(err))
	}
	var definition map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &definition); err != nil || definition == nil {
		return serverDefinition{}, errors.New("mcporter config get printed no server definition")
	}
	canonical, err := json.Marshal(definition)
	if err != nil {
		return serverDefinition{}, err
	}
	var source string
	if src, ok := definition["source"].(map[string]any); ok {
		source, _ = src["path"].(string)
	}
	return serverDefinition{sum: digest(canonical), source: source}, nil
}

func exitText(err error) string {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return fmt.Sprintf("exit %d", exitErr.ExitCode())
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	return "did not run"
}
