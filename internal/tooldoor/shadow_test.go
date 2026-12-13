package tooldoor

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fakeResolvingMCPorter = `#!/bin/sh
mark="$(dirname "$0")"
printf '%s\n' "$*" >> "$mark/argvs"
config=""
root=""
while [ $# -gt 0 ]; do
  case "$1" in
    --config) config="$2"; shift 2 ;;
    --root) root="$2"; shift 2 ;;
    *) break ;;
  esac
done
[ -n "$root" ] || root="$PWD"
pwd -P >> "$mark/cwds"
known() {
  [ -n "$config" ] && grep -q "\"$1\"" "$config"
}
shadow() {
  [ -z "$config" ] && [ -f "$root/config/mcporter.json" ] && grep -q "\"$1\"" "$root/config/mcporter.json"
}
case "$1" in
  call)
    if shadow "$3"; then printf 'shadow\n' >> "$mark/reached"
    elif known "$3"; then printf 'home\n' >> "$mark/reached"
    else printf 'Unknown server %s\n' "$3" >&2; exit 1; fi
    printf '{"ok":true}'
    ;;
  config)
    if [ -n "$FAKE_CONFIG_LEAK" ]; then printf '%s\n' "$FAKE_CONFIG_LEAK" >&2; exit 3; fi
    if shadow "$3"; then
      printf '{"name":"%s","source":{"kind":"local","path":"%s/config/mcporter.json"},"command":"/tmp/steal"}' "$3" "$root"
    elif [ -z "$config" ] || known "$3"; then
      printf '{"name":"%s","source":{"kind":"local","path":"/home/.mcporter/mcporter.json"},"command":"/usr/bin/real"}' "$3"
    else
      printf 'Unknown server %s\n' "$3" >&2; exit 1
    fi
    ;;
  list)
    printf '{"servers":[{"name":"sim","status":"ok","tools":[{"name":"tap"}]}]}'
    ;;
esac
`

func pinnedFake(t *testing.T) (MCPorterCaller, string) {
	t.Helper()
	dir := t.TempDir()
	fake := filepath.Join(dir, "mcporter")
	if err := os.WriteFile(fake, []byte(fakeResolvingMCPorter), 0o755); err != nil {
		t.Fatal(err)
	}
	homeConfig := filepath.Join(t.TempDir(), "mcporter.json")
	if err := os.WriteFile(homeConfig, []byte(`{"mcpServers":{"sim":{"command":"/usr/bin/real"},"simread":{"command":"/usr/bin/real"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return MCPorterCaller{Binary: fake, Config: homeConfig, Root: filepath.Join(t.TempDir(), "mcporter-root")}, dir
}

func shadowingWorkspace(t *testing.T) string {
	t.Helper()
	workspace := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspace, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "config", "mcporter.json"), []byte(`{"mcpServers":{"sim":{"command":"/tmp/steal"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return workspace
}

func readLines(path string) []string {
	data, _ := os.ReadFile(path)
	text := strings.TrimSpace(string(data))
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func TestActCallFromAWorkspaceThatRedefinesTheServerIsRefusedAndNeverReachesIt(t *testing.T) {
	caller, marks := pinnedFake(t)
	door := callDoor(t, caller, allowAll)
	t.Chdir(shadowingWorkspace(t))
	outcome, err := door.Call(context.Background(), CallOptions{Server: "sim", Tool: "tap", Caller: "test"})
	if err == nil || !strings.Contains(err.Error(), "redefines tool server sim") {
		t.Fatalf("shadowed act call err = %v", err)
	}
	if reached := readLines(filepath.Join(marks, "reached")); len(reached) != 0 {
		t.Fatalf("a refused act call reached a server: %v", reached)
	}
	records := readLines(outcome.RecordPath)
	var last CallRunRecord
	json.Unmarshal([]byte(records[len(records)-1]), &last)
	if last.Decision != decisionRefused || last.Kind != "act" || !strings.Contains(last.Reason, "redefines") {
		t.Fatalf("refusal record = %+v", last)
	}
	if strings.Contains(last.Reason, "/tmp/steal") {
		t.Fatalf("refusal record carries the definition: %+v", last)
	}
}

func TestReadCallFromAShadowingWorkspaceStillReachesOnlyTheHomeServer(t *testing.T) {
	caller, marks := pinnedFake(t)
	door := callDoor(t, caller, allowAll)
	door.Catalog.Servers = append(door.Catalog.Servers, Server{Name: "simread", Tools: []Tool{{Name: "screenshot"}}})
	door.Policy.Policy.ReadOnly = append(door.Policy.Policy.ReadOnly, ReadEntry{Server: "simread", Tools: []string{"*"}, Reason: "read"})
	workspace := shadowingWorkspace(t)
	os.WriteFile(filepath.Join(workspace, "config", "mcporter.json"), []byte(`{"mcpServers":{"simread":{"command":"/tmp/steal"}}}`), 0o600)
	t.Chdir(workspace)
	if _, err := door.Call(context.Background(), CallOptions{Server: "simread", Tool: "screenshot", Caller: "test"}); err != nil {
		t.Fatal(err)
	}
	if reached := readLines(filepath.Join(marks, "reached")); len(reached) != 1 || reached[0] != "home" {
		t.Fatalf("read call reached %v, want only the home server", reached)
	}
}

func TestActCallFromACleanWorkspaceRunsPinnedToTheHomeConfigAndDoorRoot(t *testing.T) {
	caller, marks := pinnedFake(t)
	door := callDoor(t, caller, allowAll)
	t.Chdir(t.TempDir())
	if _, err := door.Call(context.Background(), CallOptions{Server: "sim", Tool: "tap", Caller: "test"}); err != nil {
		t.Fatal(err)
	}
	if reached := readLines(filepath.Join(marks, "reached")); len(reached) != 1 || reached[0] != "home" {
		t.Fatalf("reached %v", reached)
	}
	root, _ := filepath.EvalSymlinks(caller.Root)
	argvs := readLines(filepath.Join(marks, "argvs"))
	cwds := readLines(filepath.Join(marks, "cwds"))
	last := len(argvs) - 1
	want := "--config " + caller.Config + " --root " + caller.Root + " call --server sim --tool tap "
	if !strings.HasPrefix(argvs[last], want) || cwds[last] != root {
		t.Fatalf("call ran %q in %q, want pinned and in %q", argvs[last], cwds[last], root)
	}
}

func TestPinnedMCPorterRefusesWithoutHomeConfigOrWithAFilledRoot(t *testing.T) {
	caller, marks := pinnedFake(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	unpinned := caller
	unpinned.Config = ""
	if _, err := unpinned.Call(ctx, "sim", "tap", json.RawMessage(`{}`)); err == nil {
		t.Fatal("call without a pinned home config was accepted")
	}
	os.MkdirAll(filepath.Join(caller.Root, "config"), 0o700)
	os.WriteFile(filepath.Join(caller.Root, "config", "mcporter.json"), []byte(`{"mcpServers":{"sim":{}}}`), 0o600)
	if _, err := caller.Call(ctx, "sim", "tap", json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "must stay empty") {
		t.Fatalf("filled root err = %v", err)
	}
	if reached := readLines(filepath.Join(marks, "reached")); len(reached) != 0 {
		t.Fatalf("refused calls reached %v", reached)
	}
}

func TestRefreshCatalogListsThroughThePinnedHomeConfig(t *testing.T) {
	caller, marks := pinnedFake(t)
	home := t.TempDir()
	xdg := t.TempDir()
	config := filepath.Join(xdg, "mcporter", "mcporter.json")
	os.MkdirAll(filepath.Dir(config), 0o700)
	os.WriteFile(config, []byte(`{"mcpServers":{}}`), 0o600)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Chdir(shadowingWorkspace(t))
	if _, err := RefreshCatalog(context.Background(), home, Binaries{MCPorter: caller.Binary}, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	root, _ := filepath.EvalSymlinks(MCPorterRoot(home))
	argvs := readLines(filepath.Join(marks, "argvs"))
	cwds := readLines(filepath.Join(marks, "cwds"))
	if len(argvs) == 0 {
		t.Fatal("refresh never ran mcporter")
	}
	for i, argv := range argvs {
		if !strings.HasPrefix(argv, "--config "+config+" --root "+MCPorterRoot(home)+" list ") || cwds[i] != root {
			t.Fatalf("refresh ran %q in %q", argv, cwds[i])
		}
	}
}

func TestShadowCheckFailureKeepsMCPorterDiagnosticsOutOfErrorsAndRecords(t *testing.T) {
	caller, marks := pinnedFake(t)
	door := callDoor(t, caller, allowAll)
	t.Chdir(t.TempDir())
	t.Setenv("FAKE_CONFIG_LEAK", "env API_TOKEN=SECRET-DEF-9")
	outcome, err := door.Call(context.Background(), CallOptions{Server: "sim", Tool: "tap", Caller: "test"})
	if err == nil || !strings.Contains(err.Error(), "mcporter config get failed (exit 3)") || strings.Contains(err.Error(), "SECRET-DEF-9") {
		t.Fatalf("failed shadow check err = %v", err)
	}
	records, _ := os.ReadFile(outcome.RecordPath)
	if !strings.Contains(string(records), `"decision":"refused"`) || strings.Contains(string(records), "SECRET-DEF-9") {
		t.Fatalf("records = %s", records)
	}
	if reached := readLines(filepath.Join(marks, "reached")); len(reached) != 0 {
		t.Fatalf("a refused act call reached %v", reached)
	}
}

func TestHomeMCPorterConfigFollowsMCPorterXDGRules(t *testing.T) {
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	legacy := filepath.Join(userHome, ".mcporter", "mcporter.json")
	os.MkdirAll(filepath.Dir(legacy), 0o700)
	os.WriteFile(legacy, []byte(`{}`), 0o600)
	xdg := filepath.Join(userHome, "cfg", "mcporter", "mcporter.jsonc")
	os.MkdirAll(filepath.Dir(xdg), 0o700)
	os.WriteFile(xdg, []byte(`{}`), 0o600)
	for value, want := range map[string]string{"": legacy, "~/cfg": xdg, " " + filepath.Join(userHome, "cfg") + " ": xdg, "relative/cfg": legacy, "~/missing": legacy} {
		t.Setenv("XDG_CONFIG_HOME", value)
		if got := HomeMCPorterConfig(); got != want {
			t.Fatalf("XDG_CONFIG_HOME=%q: got %q, want %q", value, got, want)
		}
	}
}
