package contract

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestLaw_HookAttestation_OnlyRegularHandlerBytesProveReadiness(t *testing.T) {
	c := ctlawStart(t)
	home := c.dir()
	t.Setenv("COMPOUND_HOME", home)
	t.Setenv("HOME", home)

	type ctlawHandler struct {
		ref, path, invocation string
	}
	handlers := []ctlawHandler{
		{"$HOME/a/.local/bin/compound", filepath.Join(home, "a/.local/bin/compound"), "${HOME}/a/.local/bin/compound"},
		{"$HOME/b with spaces/.local/bin/compound", filepath.Join(home, "b with spaces/.local/bin/compound"), ""},
		{"$HOME/c/.local/bin/compound", filepath.Join(home, "c/.local/bin/compound"), "~/c/.local/bin/compound"},
	}
	handlers[1].invocation = "'" + handlers[1].path + "'"
	commands := make([]map[string]string, 0, len(handlers))
	for _, handler := range handlers {
		commands = append(commands, map[string]string{
			"type": "command", "command": handler.invocation + " hook pre-tool-use --enforce",
		})
		if err := os.MkdirAll(filepath.Dir(handler.path), 0o755); err != nil {
			c.fail("create handler directory: %v", err)
		}
	}
	target := filepath.Join(home, "regular")
	c.write(target, "symlink target")
	config, err := json.Marshal(map[string]any{
		"hooks": map[string]any{"PreToolUse": []map[string]any{{"hooks": commands}}},
	})
	if err != nil {
		c.fail("encode config: %v", err)
	}

	var invocations []string
	for step := 0; step < c.cases(36); step++ {
		var expected []string
		for i, handler := range handlers {
			if err := os.Remove(handler.path); err != nil && !os.IsNotExist(err) {
				c.fail("reset handler: %v", err)
			}
			state := c.rng.IntN(4)
			switch step {
			case 0:
				state = 0
			case 1:
				state = min(i, 1)
			case 2:
				state = min(i, 2)
			case 3:
				state = []int{0, 1, 3}[i]
			}
			revision := ""
			switch state {
			case 0:
				body := fmt.Sprintf("hook %d generation %d\x00", i, step)
				c.write(handler.path, body)
				revision = ctlawDigest(body)
			case 1:
			case 2:
				if err := os.Symlink(target, handler.path); err != nil {
					c.fail("create symlink: %v", err)
				}
			case 3:
				if err := os.Mkdir(handler.path, 0o755); err != nil {
					c.fail("create directory at handler path: %v", err)
				}
			}
			expected = append(expected, revision)
		}

		paddedConfig := append(append([]byte(nil), config...), []byte(fmt.Sprintf("\n%*s", step, ""))...)
		observed, err := parseObservedHarnessHooks(paddedConfig, hookInstallationSource{Harness: "codex", Ref: "fixture"}, home)
		if err != nil || len(observed) != len(handlers) {
			c.fail("step %d: observed %d handlers, want %d: %v", step, len(observed), len(handlers), err)
		}
		wantStatus := "native_blocking"
		manifest := InstalledHooksManifest{}
		for i, row := range observed {
			if row.HandlerRef != handlers[i].ref || row.HandlerRevision != expected[i] {
				c.fail("step %d: handler %d ref=%q revision=%q, want ref=%q revision=%q", step, i, row.HandlerRef, row.HandlerRevision, handlers[i].ref, expected[i])
			}
			if step == 0 {
				invocations = append(invocations, row.InvocationRevision)
			}
			if row.InvocationRevision == "" || row.InvocationRevision != invocations[i] {
				c.fail("step %d: same invocation got revision=%q, want %q", step, row.InvocationRevision, invocations[i])
			}
			manifest.Hooks = append(manifest.Hooks, InstalledHook{
				Harness: "codex", Name: "PreToolUse", Event: "PreToolUse", Ref: handlers[i].ref, Status: "current",
			})
			if expected[i] == "" {
				wantStatus = "handler_unavailable"
			}
		}
		attestInstalledHookHandlersAtHome(&manifest, home)
		for i, row := range manifest.Hooks {
			wantRevision := expected[i]
			if wantRevision == "" {
				wantRevision = "unavailable:concrete-handler"
			}
			if row.Revision != wantRevision {
				c.fail("step %d: imported handler %d revision=%q, want %q", step, i, row.Revision, wantRevision)
			}
		}
		rows := InstalledHookGateReadiness(manifest, map[string]bool{"codex": true})
		if len(rows) != 1 || rows[0].Status != wantStatus || rows[0].Installed != (wantStatus == "native_blocking") {
			c.fail("step %d: readiness=%+v, want one %s row", step, rows, wantStatus)
		}
	}
}
