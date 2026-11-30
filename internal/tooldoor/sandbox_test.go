package tooldoor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func realSandbox(t *testing.T) DenoSandbox {
	t.Helper()
	bins := ResolveBinaries()
	if bins.Sandbox == "" || bins.Deno == "" {
		t.Skip("needs macOS sandbox-exec and deno")
	}
	return DenoSandbox{Deno: bins.Deno, Profile: bins.Sandbox}
}

func launchRaw(t *testing.T, sandbox DenoSandbox, port int, script string, timeout time.Duration) SandboxResult {
	t.Helper()
	result, err := sandbox.launch(context.Background(), SandboxRequest{Script: script, GatewayPort: port, GatewayToken: "t", Timeout: timeout})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestSandboxBlocksFileReadsEvenThroughStaticImport(t *testing.T) {
	sandbox := realSandbox(t)
	secretDir := t.TempDir()
	secret := filepath.Join(secretDir, "secret.json")
	if err := os.WriteFile(secret, []byte(`{"key":"FILE-SECRET-41"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	ownSource := filepath.Join(wd, "sandbox_test.go")
	scripts := map[string]string{
		"api read":          fmt.Sprintf(`try { console.log(await Deno.readTextFile(%q)) } catch (e) { console.log("denied", e.name) }`, secret),
		"static json":       fmt.Sprintf(`import s from %q with { type: "json" }; console.log(JSON.stringify(s));`, secret),
		"static text home":  fmt.Sprintf(`import s from %q with { type: "text" }; console.log(s);`, ownSource),
		"dynamic json":      fmt.Sprintf(`const m = await import(%q, { with: { type: "json" } }); console.log(JSON.stringify(m.default));`, secret),
		"write outside run": fmt.Sprintf(`try { await Deno.writeTextFile(%q, "x"); console.log("WROTE") } catch (e) { console.log("denied", e.name) }`, filepath.Join(secretDir, "w")),
	}
	for name, script := range scripts {
		result := launchRaw(t, sandbox, 9, script, 20*time.Second)
		all := result.Stdout + result.Stderr
		if strings.Contains(all, "FILE-SECRET-41") || strings.Contains(all, "realSandbox") || strings.Contains(all, "WROTE") {
			t.Fatalf("%s escaped the sandbox: %s", name, all)
		}
	}
	if _, err := os.Stat(filepath.Join(secretDir, "w")); err == nil {
		t.Fatal("sandbox wrote outside its run folder")
	}
}

func TestSandboxHidesEnvironmentAndBlocksOtherNetworkAndProcesses(t *testing.T) {
	sandbox := realSandbox(t)
	t.Setenv("TOOL_DOOR_TEST_SECRET", "ENV-SECRET-23")
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer other.Close()
	script := fmt.Sprintf(`
try { console.log("env", Deno.env.get("TOOL_DOOR_TEST_SECRET")) } catch (e) { console.log("env denied", e.name) }
try { console.log("envall", JSON.stringify(Deno.env.toObject())) } catch (e) { console.log("envall denied", e.name) }
try { await fetch(%q); console.log("REACHED") } catch (e) { console.log("net denied", e.name) }
try { new Deno.Command("/bin/echo", { args: ["RAN"] }).outputSync(); console.log("RAN") } catch (e) { console.log("run denied", e.name) }
`, other.URL)
	result := launchRaw(t, sandbox, 9, script, 20*time.Second)
	all := result.Stdout + result.Stderr
	for _, leak := range []string{"ENV-SECRET-23", "REACHED", "RAN\n"} {
		if strings.Contains(all, leak) {
			t.Fatalf("sandbox leak %q: %s", leak, all)
		}
	}
	if hits.Load() != 0 {
		t.Fatal("sandbox reached a local server that is not the gateway")
	}
	if !strings.Contains(result.Stdout, "env denied") || !strings.Contains(result.Stdout, "net denied") {
		t.Fatalf("expected explicit denials, got: %s", all)
	}
}

func TestSandboxStopsARunawayScriptAtTheTimeLimit(t *testing.T) {
	sandbox := realSandbox(t)
	started := time.Now()
	result := launchRaw(t, sandbox, 9, `console.log("start"); while (true) {}`, 2*time.Second)
	if !result.TimedOut {
		t.Fatalf("runaway script not marked timed out: %+v", result)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second+killGrace+3*time.Second {
		t.Fatalf("runaway script ran %s", elapsed)
	}
}

func TestDoorRunsARealScriptThroughTheGatewayEndToEnd(t *testing.T) {
	sandbox := realSandbox(t)
	caller := &fakeCaller{result: json.RawMessage(`{"rows":[{"clicks":7},{"clicks":5}]}`)}
	door := &Door{
		HomePath: t.TempDir(),
		Catalog:  testCatalog(),
		Policy:   LoadedPolicy{Policy: testPolicy(), Revision: "sha256:p", Present: true},
		Caller:   caller,
		Sandbox:  sandbox,
	}
	script := `
const r = await tools.analytics.get_report({ site: "example.invalid" });
const total = r.rows.reduce((sum, row) => sum + row.clicks, 0);
let refused = "";
try { await tools.analytics.delete_site({}); } catch (e) { refused = String(e.message).split(":")[0]; }
console.log(JSON.stringify({ total, refused }));
`
	outcome, err := door.Run(context.Background(), RunOptions{Script: script, Caller: "test", Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(outcome.Output) != `{"total":12,"refused":"refused analytics.delete_site"}` {
		t.Fatalf("output = %q errors = %q", outcome.Output, outcome.Errors)
	}
	if caller.calls.Load() != 1 || len(outcome.Calls) != 2 || outcome.Calls[1].Decision != decisionRefused {
		t.Fatalf("calls = %+v (caller %d)", outcome.Calls, caller.calls.Load())
	}
}

func TestSandboxProfileNeverOpensHomebrewConfigOrParentFolders(t *testing.T) {
	profile := SandboxProfile("/opt/homebrew/Cellar/deno/9.9.9/bin/deno", "/private/var/folders/x/T/compound-tool-door-1", 4321)
	for _, want := range []string{
		`(subpath "/opt/homebrew/Cellar")`,
		`(subpath "/opt/homebrew/opt")`,
		`(literal "/opt/homebrew")`,
		`(allow network-outbound (remote ip "localhost:4321"))`,
		`(allow file-read* file-write* (subpath "/private/var/folders/x/T/compound-tool-door-1"))`,
		"(deny process-exec)",
	} {
		if !strings.Contains(profile, want) {
			t.Fatalf("profile lacks %s:\n%s", want, profile)
		}
	}
	for _, forbidden := range []string{`(subpath "/opt/homebrew")`, `(subpath "/opt")`, `(subpath "/Users`} {
		if strings.Contains(profile, "(allow file-read* (literal") && strings.Contains(strings.SplitN(profile, "(allow file-read* (literal", 2)[1], forbidden) {
			t.Fatalf("profile opens %s:\n%s", forbidden, profile)
		}
	}
}
