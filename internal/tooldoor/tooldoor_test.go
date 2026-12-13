package tooldoor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeCaller struct {
	calls  atomic.Int32
	result json.RawMessage
	err    error
}

func (f *fakeCaller) Call(ctx context.Context, server, tool string, args json.RawMessage) (json.RawMessage, error) {
	f.calls.Add(1)
	if f.err != nil {
		return nil, f.err
	}
	return f.result, nil
}

func testCatalog() Catalog {
	return Catalog{
		Schema:         CatalogSchema,
		ObservedAt:     "2026-01-01T00:00:00Z",
		SourceRevision: "sha256:test",
		Servers: []Server{
			{Name: "analytics", Tools: []Tool{
				{Name: "get_report", Description: "Read a traffic report for a site", InputSchema: json.RawMessage(`{"type":"object","properties":{"site":{"type":"string"},"days":{"type":"integer"}},"required":["site"]}`)},
				{Name: "delete_site", Description: "Remove a site"},
			}},
			{Name: "sales-db", Tools: []Tool{
				{Name: "list-products", Description: "List products and prices"},
				{Name: "list-api-keys", Description: "List public keys"},
			}},
		},
	}
}

func testPolicy() Policy {
	return Policy{Schema: PolicySchema, ReadOnly: []ReadEntry{
		{Server: "analytics", Tools: []string{"get_*"}, Reason: "reports only"},
		{Server: "sales-db", Tools: []string{"list-*"}, Except: []string{"list-api-keys"}, Reason: "catalog reads"},
	}}
}

func TestSignatureRendersRequiredOptionalEnumArrayAndQuotedNames(t *testing.T) {
	tool := Tool{Name: "list-products", InputSchema: json.RawMessage(`{"type":"object","properties":{
		"project_id":{"type":"string"},
		"limit":{"type":"integer"},
		"expand":{"type":"array","items":{"type":"string","enum":["a.b","c"]}},
		"mode":{"type":["string","null"]},
		"nested":{"type":"object","properties":{"x":{"type":"boolean"}},"required":["x"]}},
		"required":["project_id"]}`)}
	got := Signature("sales-db", tool)
	want := `tools["sales-db"]["list-products"](args: { project_id: string; expand?: ("a.b" | "c")[]; limit?: number; mode?: string | null; nested?: { x: boolean } }): Promise<unknown>`
	if got != want {
		t.Fatalf("signature\n got %s\nwant %s", got, want)
	}
	if got := Signature("analytics", Tool{Name: "get_report"}); got != "tools.analytics.get_report(args?: {}): Promise<unknown>" {
		t.Fatalf("schema-less signature = %s", got)
	}
}

func TestFindMarksPolicyAndRanksNameHitsFirst(t *testing.T) {
	results := Find(testCatalog(), testPolicy(), "report site", 5)
	if len(results) < 2 || results[0].Tool != "get_report" {
		t.Fatalf("results = %+v, want get_report first", results)
	}
	if !results[0].Allowed {
		t.Fatalf("get_report should be allowed: %+v", results[0])
	}
	for _, r := range results {
		if r.Tool == "delete_site" && r.Allowed {
			t.Fatalf("delete_site must be refused: %+v", r)
		}
	}
	if got := Find(testCatalog(), testPolicy(), "the a", 5); len(got) != 0 {
		t.Fatalf("stop words alone must match nothing, got %+v", got)
	}
}

func TestPolicyDefaultDenyExceptWinsAndUnsafePatternsRejected(t *testing.T) {
	policy := testPolicy()
	cases := map[string]bool{
		"analytics/get_report":   true,
		"analytics/delete_site":  false,
		"sales-db/list-products": true,
		"sales-db/list-api-keys": false,
		"unknown/get_report":     false,
	}
	for key, want := range cases {
		parts := strings.SplitN(key, "/", 2)
		if got := policy.Decide(parts[0], parts[1]).Allowed; got != want {
			t.Fatalf("Decide(%s) = %v, want %v", key, got, want)
		}
	}
	if (Policy{Schema: PolicySchema}).Decide("analytics", "get_report").Allowed {
		t.Fatal("empty policy must refuse")
	}
	for _, bad := range []string{
		`{"schema":"compound.tool-door.policy.v1","read_only":[{"server":"a","tools":["*"],"reason":"r"}]}`,
		`{"schema":"compound.tool-door.policy.v1","read_only":[{"server":"a","tools":["get_["],"reason":"r"}]}`,
		`{"schema":"compound.tool-door.policy.v1","read_only":[{"server":"a","tools":["get_*"]}]}`,
		`{"schema":"compound.tool-door.policy.v1","read_only":[{"server":"-a","tools":["get_*"],"reason":"r"}]}`,
		`{"schema":"compound.tool-door.policy.v1","read_only":[],"extra":1}`,
		`{"schema":"wrong","read_only":[]}`,
		`{"schema":"compound.tool-door.policy.v1","read_only":[],"limits":{"timeout_seconds":100000}}`,
	} {
		if _, err := ParsePolicy([]byte(bad)); err == nil {
			t.Fatalf("ParsePolicy accepted %s", bad)
		}
	}
}

func TestImportPolicyRecordsSourceAndRefusesWhenCurrentIsBroken(t *testing.T) {
	homePath := t.TempDir()
	source := filepath.Join(t.TempDir(), "policy.json")
	data, _ := json.Marshal(testPolicy())
	if err := os.WriteFile(source, data, 0o600); err != nil {
		t.Fatal(err)
	}
	record, err := ImportPolicy(homePath, source, time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if record.EntryCount != 2 || record.PreviousRevision != "" || record.SourceRevision != digest(data) {
		t.Fatalf("record = %+v", record)
	}
	loaded, err := LoadPolicy(homePath)
	if err != nil || !loaded.Present || loaded.Revision != digest(data) {
		t.Fatalf("loaded = %+v err=%v", loaded, err)
	}
	second, err := ImportPolicy(homePath, source, time.Now())
	if err != nil || second.PreviousRevision != digest(data) {
		t.Fatalf("second import = %+v err=%v", second, err)
	}
	if err := os.WriteFile(PolicyPath(homePath), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportPolicy(homePath, source, time.Now()); err == nil {
		t.Fatal("import over an unreadable current policy must refuse")
	}
	lines, _ := os.ReadFile(PolicySourceAuthorityPath(homePath))
	if strings.Count(string(lines), "\n") != 2 {
		t.Fatalf("source authority lines = %q", lines)
	}
}

func startGateway(t *testing.T, caller Caller, maxCalls int) *Gateway {
	t.Helper()
	gateway := &Gateway{Catalog: testCatalog(), Policy: testPolicy(), Caller: caller, MaxCalls: maxCalls}
	if err := gateway.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gateway.Close)
	return gateway
}

func post(t *testing.T, gateway *Gateway, token, body string) (int, gatewayResponse) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/call", gateway.Port()), strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out gatewayResponse
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestGatewayNeverCallsUnknownRefusedOrUnauthenticatedTools(t *testing.T) {
	caller := &fakeCaller{result: json.RawMessage(`{"rows":3}`)}
	gateway := startGateway(t, caller, 10)
	refusals := []struct {
		token, body string
		status      int
	}{
		{"wrong", `{"server":"analytics","tool":"get_report","args":{}}`, http.StatusUnauthorized},
		{gateway.Token(), `{"server":"analytics","tool":"delete_site","args":{}}`, http.StatusForbidden},
		{gateway.Token(), `{"server":"sales-db","tool":"list-api-keys"}`, http.StatusForbidden},
		{gateway.Token(), `{"server":"analytics","tool":"get_missing","args":{}}`, http.StatusNotFound},
		{gateway.Token(), `{"server":"https://evil.invalid/mcp","tool":"get_report"}`, http.StatusNotFound},
		{gateway.Token(), `{"server":"analytics","tool":"--help"}`, http.StatusNotFound},
		{gateway.Token(), `{"server":"analytics","tool":"get_report","args":[1]}`, http.StatusBadRequest},
		{gateway.Token(), `{"server":"analytics","tool":"get_report","args":{},"shell":"rm"}`, http.StatusBadRequest},
	}
	for _, r := range refusals {
		status, resp := post(t, gateway, r.token, r.body)
		if status != r.status || resp.OK {
			t.Fatalf("%s: status %d ok=%v, want %d refused", r.body, status, resp.OK, r.status)
		}
	}
	if n := caller.calls.Load(); n != 0 {
		t.Fatalf("caller reached %d times by refused requests", n)
	}
	status, resp := post(t, gateway, gateway.Token(), `{"server":"analytics","tool":"get_report","args":{"site":"a"}}`)
	if status != http.StatusOK || !resp.OK || string(resp.Result) != `{"rows":3}` || caller.calls.Load() != 1 {
		t.Fatalf("allowed call: status %d resp %+v calls %d", status, resp, caller.calls.Load())
	}
}

func TestGatewayStopsAtCallLimitAndRecordsWithoutContent(t *testing.T) {
	caller := &fakeCaller{result: json.RawMessage(`{"secret_result":"RESULT-SECRET-7"}`)}
	gateway := startGateway(t, caller, 2)
	body := `{"server":"analytics","tool":"get_report","args":{"site":"ARG-SECRET-9"}}`
	for i := 0; i < 2; i++ {
		if status, _ := post(t, gateway, gateway.Token(), body); status != http.StatusOK {
			t.Fatalf("call %d status %d", i, status)
		}
	}
	if status, _ := post(t, gateway, gateway.Token(), body); status != http.StatusTooManyRequests {
		t.Fatalf("third call status %d, want 429", status)
	}
	if caller.calls.Load() != 2 {
		t.Fatalf("caller calls = %d, want 2", caller.calls.Load())
	}
	records, _ := json.Marshal(gateway.Records())
	if bytes.Contains(records, []byte("ARG-SECRET-9")) || bytes.Contains(records, []byte("RESULT-SECRET-7")) {
		t.Fatalf("call records carry content: %s", records)
	}
	if len(gateway.Records()) != 3 || gateway.Records()[2].Decision != decisionOverLimit {
		t.Fatalf("records = %+v", gateway.Records())
	}
}

func TestCheckScriptRefusesImportsButNotTheWordInText(t *testing.T) {
	for _, script := range []string{
		`import x from "/etc/passwd";`,
		"import { a } from './a.ts'",
		`import * as fs from "node:fs"`,
		`const m = await import("/x.json")`,
		`  import "./side.ts"`,
		`console.log(import.meta.url)`,
		`const fs = require("fs")`,
		"x;import\"./y\"",
	} {
		if err := CheckScript(script); err == nil {
			t.Fatalf("CheckScript accepted %q", script)
		}
	}
	for _, script := range []string{
		`const r = await tools.websearch.search({query: "import tariffs"}); console.log(r)`,
		`console.log("important")`,
	} {
		if err := CheckScript(script); err != nil {
			t.Fatalf("CheckScript refused %q: %v", script, err)
		}
	}
	if err := CheckScript(strings.Repeat("a", MaxScriptBytes+1)); err == nil {
		t.Fatal("oversized script accepted")
	}
}

type scriptedSandbox struct {
	calls []string
}

func (s scriptedSandbox) Run(ctx context.Context, req SandboxRequest) (SandboxResult, error) {
	var out strings.Builder
	for _, body := range s.calls {
		httpReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/call", req.GatewayPort), strings.NewReader(body))
		httpReq.Header.Set("Authorization", "Bearer "+req.GatewayToken)
		resp, err := http.DefaultClient.Do(httpReq)
		if err != nil {
			return SandboxResult{}, err
		}
		var decoded gatewayResponse
		json.NewDecoder(resp.Body).Decode(&decoded)
		resp.Body.Close()
		fmt.Fprintf(&out, "%v %s\n", decoded.OK, decoded.Result)
	}
	return SandboxResult{Stdout: out.String()}, nil
}

func TestDoorRunRefusesWithoutPolicyAndRecordsEveryRun(t *testing.T) {
	homePath := t.TempDir()
	caller := &fakeCaller{result: json.RawMessage(`1`)}
	sandbox := scriptedSandbox{calls: []string{
		`{"server":"analytics","tool":"get_report","args":{"site":"s"}}`,
		`{"server":"analytics","tool":"delete_site","args":{}}`,
	}}
	door := &Door{HomePath: homePath, Catalog: testCatalog(), Policy: LoadedPolicy{Policy: Policy{Schema: PolicySchema}}, Caller: caller, Sandbox: sandbox}
	if _, err := door.Run(context.Background(), RunOptions{Script: "console.log(1)", Caller: "test"}); err == nil {
		t.Fatal("run without an imported policy must refuse")
	}
	if caller.calls.Load() != 0 {
		t.Fatal("refused run reached the caller")
	}
	door.Policy = LoadedPolicy{Policy: testPolicy(), Revision: "sha256:p", Present: true}
	outcome, err := door.Run(context.Background(), RunOptions{Script: "console.log(1)", Caller: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(outcome.Output, "true 1\nfalse ") || caller.calls.Load() != 1 {
		t.Fatalf("outcome = %+v calls=%d", outcome, caller.calls.Load())
	}
	if _, err := door.Run(context.Background(), RunOptions{Script: `import x from "/etc/hosts"`, Caller: "test"}); err == nil {
		t.Fatal("import script must refuse before launch")
	}
	runs, err := RecentRuns(homePath, 10)
	if err != nil || len(runs) != 3 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	if runs[1].PolicyRevision != "sha256:p" || len(runs[1].Calls) != 2 || runs[1].Calls[1].Decision != decisionRefused {
		t.Fatalf("recorded run = %+v", runs[1])
	}
	if runs[0].Refusal == "" || runs[2].Refusal == "" {
		t.Fatalf("refused runs must carry the refusal: %+v / %+v", runs[0], runs[2])
	}
}

func TestMCPorterCallerPassesArgvWithoutShellAndNeverStartsOAuth(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "mcporter")
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done > \"$(dirname \"$0\")/argv\"\nprintf '{\"ok\":true}'\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	caller := MCPorterCaller{Binary: fake, Config: filepath.Join(dir, "home.json"), Root: filepath.Join(dir, "root")}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := caller.Call(ctx, "analytics", "get_report", json.RawMessage(`{"site":"a; rm -rf /"}`))
	if err != nil || string(result) != `{"ok":true}` {
		t.Fatalf("result %s err %v", result, err)
	}
	argv, _ := os.ReadFile(filepath.Join(dir, "argv"))
	lines := strings.Split(strings.TrimSpace(string(argv)), "\n")
	joined := strings.Join(lines, "|")
	for _, want := range []string{"--config|" + caller.Config + "|--root|" + caller.Root + "|call|--server|analytics|--tool|get_report|--args|{\"site\":\"a; rm -rf /\"}|--output|json|--no-oauth|--timeout|"} {
		if !strings.HasPrefix(joined, want) {
			t.Fatalf("argv = %s", joined)
		}
	}
	if _, err := caller.Call(ctx, "-x", "get_report", json.RawMessage(`{}`)); err == nil {
		t.Fatal("flag-like server name accepted")
	}
	if _, err := (MCPorterCaller{}).Call(ctx, "a", "b", nil); !errors.Is(err, err) || err == nil {
		t.Fatal("missing binary must fail")
	}
}

func TestParseMCPorterListAcceptsBothShapesAndDropsUnsafeNames(t *testing.T) {
	all := []byte(`{"servers":[{"name":"b","status":"ok","tools":[{"name":"z"},{"name":"a","inputSchema":{"type":"object"}}]},{"name":"-bad","tools":[{"name":"x"}]},{"name":"a","status":"auth"}]}`)
	catalog, err := ParseMCPorterList(all, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Servers) != 2 || catalog.Servers[0].Name != "a" || catalog.Servers[1].Tools[0].Name != "a" {
		t.Fatalf("catalog = %+v", catalog)
	}
	single := []byte(`{"name":"solo","status":"ok","tools":[{"name":"t","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}}}]}`)
	catalog, err = ParseMCPorterList(single, time.Unix(0, 0))
	if err != nil || len(catalog.Servers) != 1 || len(catalog.Servers[0].Tools[0].InputSchema) == 0 {
		t.Fatalf("single = %+v err=%v", catalog, err)
	}
	filled := Catalog{Servers: []Server{{Name: "solo", Tools: []Tool{{Name: "t"}}}}}
	fillSchemas(context.Background(), &filled, func(ctx context.Context, server string) ([]byte, error) { return single, nil })
	if len(filled.Servers[0].Tools[0].InputSchema) == 0 {
		t.Fatal("fillSchemas did not merge the per-server schema")
	}
}

func TestServerSummaryNamesReachableServersSoToolSearchFindsTheDoor(t *testing.T) {
	homePath := t.TempDir()
	catalog := testCatalog()
	catalog.Servers = append(catalog.Servers, Server{Name: "design-gen", Tools: []Tool{{Name: "make_image"}}}, Server{Name: "offline"})
	if err := SaveCatalog(homePath, catalog); err != nil {
		t.Fatal(err)
	}
	if got := ServerSummary(homePath); got != " Listed but refused: analytics, sales-db, design-gen." {
		t.Fatalf("summary without policy = %q", got)
	}
	data, _ := json.Marshal(testPolicy())
	source := filepath.Join(t.TempDir(), "p.json")
	os.WriteFile(source, data, 0o600)
	if _, err := ImportPolicy(homePath, source, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := ServerSummary(homePath); got != " Servers with allowed tools: analytics, sales-db. Listed but refused: design-gen." {
		t.Fatalf("summary = %q", got)
	}
	if ServerSummary(t.TempDir()) != "" {
		t.Fatal("summary without a catalog must be empty")
	}
}
