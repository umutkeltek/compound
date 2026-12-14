package hookplan

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/harness"
)

func TestRepeatedInstallWithRenamedBinaryKeepsOneSessionEnd(t *testing.T) {
	base := t.TempDir()
	t.Setenv("COMPOUND_HOME", filepath.Join(base, ".compound"))
	for _, name := range []string{"claude-code", "codex"} {
		path := filepath.Join(base, ConfigRel(name, "global"))
		foreign := HookCommandForEvent("/other/wrapper", name, "SessionEnd")
		writeJSONFile(t, path, map[string]any{"hooks": map[string]any{"SessionEnd": []any{map[string]any{"hooks": []any{map[string]string{"type": "command", "command": foreign}}}}}})
		install := func() []byte {
			t.Helper()
			if _, err := InstallHooks(base, "/test/compound-alt", "global", []string{name}, false); err != nil {
				t.Fatal(err)
			}
			return installedSettings(t, base, name)
		}
		first, second := install(), install()
		if !bytes.Equal(first, second) || !bytes.Contains(second, []byte(foreign)) || bytes.Count(second, []byte("compound-alt' hook session-end")) != 1 {
			t.Errorf("%s second install changed or lost hooks: %s", name, second)
		}
	}
}

func TestHarnessCheckNativeClaudeHooks(t *testing.T) {
	base := t.TempDir()
	homePath := filepath.Join(base, ".compound")
	t.Setenv("HOME", base)
	t.Setenv("COMPOUND_HOME", homePath)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("LANES_JSON", filepath.Join(base, "none"))
	writePromptBriefingHome(t, homePath, "true")
	binary := filepath.Join(base, "bin", "compound")
	if err := os.MkdirAll(filepath.Dir(binary), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, []byte("fixture"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallHooks(base, binary, "global", []string{"claude-code"}, false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, ConfigRel("claude-code", "global"))
	seat := filepath.Join(base, ".switchback", "config", "claude", "seat1")
	profile := map[string]any{"oauthAccount": map[string]any{"id": "fixture"}, "mcpServers": map[string]any{"compound": map[string]string{"command": "compound"}}}
	writeJSONFile(t, filepath.Join(base, ".claude.json"), profile)
	writeJSONFile(t, filepath.Join(seat, ".claude.json"), profile)
	clean := installedSettings(t, base, "claude-code")
	seatPath := filepath.Join(seat, "settings.json")
	writeJSONFile(t, seatPath, readJSON(t, path))
	check := func(who string, fail bool, want ...string) {
		t.Helper()
		var out, stderr bytes.Buffer
		exit := harness.RunWiringCommand("check", []string{"--harness", "claude-code", "--json"}, WiringHookPlan(), &out, &stderr)
		var result struct{ Rows []harness.WiringRow }
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatalf("exit %d: %s %v", exit, stderr.String(), err)
		}
		for _, row := range result.Rows {
			if row.Home != who || row.Fact != harness.FactContext {
				continue
			}
			if fail && (exit != 1 || row.Status != harness.WiringFail) || !fail && row.Status != harness.WiringPass {
				t.Fatalf("exit %d: %+v", exit, row)
			}
			for _, s := range want {
				if !strings.Contains(row.Found, s) {
					t.Fatalf("missing %q in %+v", s, row)
				}
			}
			return
		}
		t.Fatalf("no context row for %s", who)
	}
	for who, target := range map[string]string{"default": path, "seat1": seatPath} {
		check(who, false)
		for _, event := range []string{"SessionStart", "PreToolUse", "PostToolUse", "UserPromptSubmit", "SessionEnd"} {
			doc := readJSON(t, target)
			hooks := doc["hooks"].(map[string]any)
			hooks[event] = []any{map[string]any{"hooks": []any{map[string]string{"type": "command", "command": "other-tool"}}}}
			if event == "UserPromptSubmit" {
				groups := hooks["SessionEnd"].([]any)
				hooks["SessionEnd"] = append(groups, groups[0])
			}
			writeJSONFile(t, target, doc)
			want := []string{event}
			if event == "UserPromptSubmit" {
				want = append(want, "SessionEnd")
			}
			check(who, true, want...)
			if err := os.WriteFile(target, clean, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	writePromptBriefingHome(t, homePath, "false")
	doc := readJSON(t, path)
	delete(doc["hooks"].(map[string]any), "UserPromptSubmit")
	writeJSONFile(t, path, doc)
	check("default", false)
}
