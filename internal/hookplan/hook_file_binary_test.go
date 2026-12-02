package hookplan

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const hookFileDriver = `const [opencodePath, ompPath, cwd] = process.argv.slice(2)
const plugin = (await import(opencodePath)).default
const hooks: Record<string, (input: unknown) => Promise<unknown>> = {}
const register = async (name: string, fn: (input: unknown) => Promise<unknown>) => {
  hooks[name] = fn
  return { dispose() {} }
}
await plugin.setup({
  location: { directory: cwd },
  session: { hook: register },
  tool: { hook: register },
  event: { subscribe: () => ({ async *[Symbol.asyncIterator]() {} }) },
})
await hooks.prompt({ sessionID: "s1", messageID: "m1", prompt: { text: "hello" } })
const omp = (await import(ompPath)).default
const handlers: Record<string, (payload: unknown, ctx: unknown) => unknown> = {}
omp({ on: (name: string, fn: (payload: unknown, ctx: unknown) => unknown) => { handlers[name] = fn } })
handlers.session_start({}, { cwd, sessionManager: { getSessionId: () => "s2", getSessionFile: () => undefined } })
`

func TestInitWritesTheProgramPathIntoTheOpenCodeAndOhMyPiHookFiles(t *testing.T) {
	base := t.TempDir()
	scratch := t.TempDir()
	binary := filepath.Join(scratch, "my programs", "compound")
	calls := filepath.Join(scratch, "calls.log")
	writeFileForTest(t, binary, "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '"+calls+"'\nprintf '{}\\n'\n")
	if err := os.Chmod(binary, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallSetupHarnesses(base, binary, []string{"opencode", "oh-my-pi"}, false, nil); err != nil {
		t.Fatal(err)
	}
	quoted, err := json.Marshal(binary)
	if err != nil {
		t.Fatal(err)
	}
	want := "const INSTALLED_COMPOUND_BIN = " + string(quoted)
	opencode := filepath.Join(base, OpenCodePluginRelPath)
	omp := filepath.Join(base, OmpShimRelPath)
	for _, path := range []string{opencode, omp} {
		if body := readFileForTest(t, path); !strings.Contains(body, want) {
			t.Fatalf("%s does not carry the program's full path (%s)", path, want)
		}
	}
	if rows, err := OwnedFileHarnessRows(base, binary, func(string) (string, error) { return "/found", nil }); err != nil || len(rows) != 2 || rows[0].Action != "ok" || rows[1].Action != "ok" {
		t.Fatalf("the doctor must see the files init wrote as current: %+v %v", rows, err)
	}

	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Log("bun is not on this machine; the run through the installed files is skipped")
		return
	}
	driver := filepath.Join(scratch, "driver.ts")
	writeFileForTest(t, driver, hookFileDriver)
	emptyPath := filepath.Join(scratch, "empty-path")
	if err := os.Mkdir(emptyPath, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bun, driver, opencode, omp, scratch)
	cmd.Dir = scratch
	cmd.Env = []string{"PATH=" + emptyPath, "HOME=" + base, "TMPDIR=" + scratch}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bun run through the installed files: %v\n%s", err, out)
	}
	got := readFileForTest(t, calls)
	for _, call := range []string{"hook session-start --live --harness opencode", "hook user-prompt-submit --live --harness opencode", "hook session-start --live --harness oh_my_pi"} {
		if !strings.Contains(got, call+"\n") {
			t.Fatalf("with the program's folder off PATH the installed hooks did not run %q; calls:\n%s", call, got)
		}
	}
}

func TestInitRefreshesAnEarlierOpenCodePluginAndOhMyPiHookInPlace(t *testing.T) {
	base := t.TempDir()
	binary := filepath.Join(t.TempDir(), "compound")
	earlier := map[string]string{
		OpenCodePluginRelPath: "// compound-owned: opencode-plugin@1\nexport default {}\n",
		OmpShimRelPath:        "// compound-owned: oh-my-pi-hook-shim@2\nexport default function compoundHook() {}\n",
	}
	for rel, body := range earlier {
		writeFileForTest(t, filepath.Join(base, rel), body)
	}
	report, err := InstallSetupHarnesses(base, binary, []string{"opencode", "oh-my-pi"}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range report.Entries {
		if entry.Action != "updated" {
			t.Fatalf("%s: action %s, want updated", entry.Harness, entry.Action)
		}
	}
	if body := readFileForTest(t, filepath.Join(base, OpenCodePluginRelPath)); !strings.HasPrefix(body, OpenCodePluginMarker+"\n") || !strings.Contains(body, binary) {
		t.Fatal("the earlier OpenCode plugin was not replaced by the current one with the program's path")
	}
	if body := readFileForTest(t, filepath.Join(base, OmpShimRelPath)); !strings.HasPrefix(body, OmpShimMarker+"\n") || !strings.Contains(body, binary) {
		t.Fatal("the earlier oh-my-pi hook was not replaced by the current one with the program's path")
	}
}
