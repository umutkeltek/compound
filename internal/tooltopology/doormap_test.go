package tooltopology

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/harness"
)

var doorNow = time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)

// syntheticDoorReport mirrors the door-doctor report shape with invented doors.
const syntheticDoorReport = `[
 {"door":"web","status":"PASS","detail":"results returned","use":"websearch \"<query>\"; webfetch <url>"},
 {"door":"store-api","status":"PASS","detail":"key answers","use":"cd <app repo> && env -u HTTPS_PROXY store-cli apps list"},
 {"door":"gui","status":"HUMAN","detail":"helper lacks a grant: Accessibility","use":"Operator: grant it in system settings"},
 {"door":"devices","status":"FAIL","detail":"2 paired device(s), all unavailable","use":"plug in and unlock"}
]`

func dmWriteFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseDoorDoctorNormalizesAndRejectsEmpty(t *testing.T) {
	doors, err := ParseDoorDoctor([]byte(syntheticDoorReport))
	if err != nil {
		t.Fatal(err)
	}
	if len(doors) != 4 || doors[0].Status != StatusPass || doors[2].Status != StatusHuman || doors[3].Status != StatusFail {
		t.Fatalf("doors = %+v", doors)
	}
	odd, _ := ParseDoorDoctor([]byte(`[{"door":"x","status":"MAYBE"}]`))
	if odd[0].Status != StatusUnknown {
		t.Fatalf("unrecognized status must become unknown, got %q", odd[0].Status)
	}
	for _, bad := range []string{`[]`, `{}`, `not json`, `[{"status":"PASS"}]`} {
		if _, err := ParseDoorDoctor([]byte(bad)); err == nil {
			t.Fatalf("report %q must be rejected, a failed source must not read as 'no doors'", bad)
		}
	}
}

func TestScanMCPReadsNamesOnlyNeverCredentials(t *testing.T) {
	dir := t.TempDir()
	dmWriteFile(t, filepath.Join(dir, "a.json"), `{"mcpServers":{"alpha":{"command":"x","env":{"API_TOKEN":"sekret-value-1"}},"beta":{"url":"https://h.example/mcp?key=sekret-value-2"}},"projects":{"/p":{"mcpServers":{"gamma":{}}}}}`)
	dmWriteFile(t, filepath.Join(dir, "c.toml"), "model = \"m\"\n[mcp_servers.delta]\ncommand = \"d\"\n[mcp_servers.delta.env]\nTOKEN = \"sekret-value-3\"\n[mcp_servers.\"eps-1\"]\nurl = \"https://h.example\"\n")
	dmWriteFile(t, filepath.Join(dir, "o.json"), `{"mcp":{"zeta":{"type":"local"}}}`)
	sets, gaps := ScanMCP([]MCPSource{
		{Harness: "h1", Kind: MCPKindJSONServers, Path: filepath.Join(dir, "a.json"), Display: "~/a.json"},
		{Harness: "h2", Kind: MCPKindTOMLServers, Path: filepath.Join(dir, "c.toml"), Display: "~/c.toml"},
		{Harness: "h3", Kind: MCPKindJSONMCP, Path: filepath.Join(dir, "o.json"), Display: "~/o.json"},
		{Harness: "h4", Kind: MCPKindJSONServers, Path: filepath.Join(dir, "absent.json")},
	})
	got := map[string]string{}
	for _, s := range sets {
		got[s.Harness] = strings.Join(s.Servers, ",")
	}
	if got["h1"] != "alpha,beta" || got["h2"] != "delta,eps-1" || got["h3"] != "zeta" {
		t.Fatalf("servers = %v", got)
	}
	if _, ok := got["h4"]; ok {
		t.Fatal("a missing config is a quiet skip, not an empty server set")
	}
	if len(gaps) != 1 || !strings.Contains(gaps[0], "project-scoped") {
		t.Fatalf("project-scoped servers must be reported as a gap, got %v", gaps)
	}
	blob := fmt.Sprintf("%+v %v", sets, gaps)
	for _, secret := range []string{"sekret-value-1", "sekret-value-2", "sekret-value-3", "API_TOKEN"} {
		if strings.Contains(blob, secret) {
			t.Fatalf("snapshot leaked %q", secret)
		}
	}
}

func TestScanMCPMalformedSourceIsAGapNotEmpty(t *testing.T) {
	dir := t.TempDir()
	dmWriteFile(t, filepath.Join(dir, "bad.json"), `{"mcpServers": [`)
	sets, gaps := ScanMCP([]MCPSource{{Harness: "h", Kind: MCPKindJSONServers, Path: filepath.Join(dir, "bad.json")}})
	if len(sets) != 0 || len(gaps) != 1 {
		t.Fatalf("sets=%v gaps=%v", sets, gaps)
	}
}

// OpenCode 2.x reads mcp.<name> and mcp.servers.<name> from one file; the old
// reader reported a server literally named "servers" and missed the real ones.
// Codex and Hermes servers turned off are not servers the harness runs.
func TestScanMCPReadsBothOpenCodeLayoutsAndSkipsServersTurnedOff(t *testing.T) {
	dir := t.TempDir()
	dmWriteFile(t, filepath.Join(dir, "o.json"), `{"mcp":{"servers":{"alpha":{"type":"local"},"off-1":{"type":"local","enabled":false}},"beta":{"type":"remote","url":"https://h.example/?k=sekret-4"}}}`)
	dmWriteFile(t, filepath.Join(dir, "c.toml"), "[mcp_servers.gamma]\ncommand = \"g\"\nenabled_tools = [\"t\"]\n[mcp_servers.off-2]\ncommand = \"o\"\nenabled = false\n")
	dmWriteFile(t, filepath.Join(dir, "h.yaml"), "plugins:\n  enabled: [p]\nmcp_servers:\n  delta:\n    command: d\n  off-3:\n    command: o\n    enabled: false\n")
	sets, gaps := ScanMCP([]MCPSource{
		{Harness: "opencode", Kind: MCPKindJSONMCP, Path: filepath.Join(dir, "o.json")},
		{Harness: "codex", Kind: MCPKindTOMLServers, Path: filepath.Join(dir, "c.toml")},
		{Harness: "hermes", Kind: MCPKindYAMLServers, Path: filepath.Join(dir, "h.yaml")},
	})
	got := map[string]string{}
	for _, s := range sets {
		got[s.Harness] = strings.Join(s.Servers, ",")
	}
	if got["opencode"] != "alpha,beta" || got["codex"] != "gamma" || got["hermes"] != "delta" || len(gaps) != 0 {
		t.Fatalf("servers = %v gaps = %v", got, gaps)
	}
	if strings.Contains(fmt.Sprintf("%+v", sets), "sekret") {
		t.Fatal("snapshot leaked a URL value")
	}
}

// The door map takes its MCP files from the harness registry's wiring facts,
// plus each signed-in Claude seat's own list. Lanes and dormant harnesses are
// not sources.
func TestDefaultMCPSourcesComeFromTheHarnessFacts(t *testing.T) {
	home := "/Users/example"
	homes := []harness.ClaudeHome{
		{Name: "default", Dir: filepath.Join(home, ".claude"), Kind: harness.ClaudeHomeDefault},
		{Name: "seat-a", Dir: filepath.Join(home, "cfg", "seat-a"), Kind: harness.ClaudeHomeNative},
		{Name: "seat-gone", Dir: filepath.Join(home, "cfg", "seat-gone"), Kind: harness.ClaudeHomeNative, Missing: true},
		{Name: "lane-a", Dir: filepath.Join(home, "cfg", "lane-a"), Kind: harness.ClaudeHomeLane},
	}
	var got []string
	for _, src := range DefaultMCPSources(home, homes) {
		got = append(got, src.Harness+"="+src.Kind+"="+src.Display)
		if !strings.HasPrefix(src.Path, home+"/") {
			t.Fatalf("source %+v is not under the home", src)
		}
	}
	want := []string{
		"claude_code=json-mcpServers=~/.claude.json",
		"codex=toml-mcp_servers=~/.codex/config.toml",
		"hermes=yaml-mcp_servers=~/.hermes/config.yaml",
		"opencode=json-mcp=~/.config/opencode/opencode.json",
		"claude_code@seat-a=json-mcpServers=~/cfg/seat-a/.claude.json",
		"mcporter=json-mcpServers=~/.mcporter/mcporter.json",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sources:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The served block names seats whose list differs from their family's instead
// of serving every seat's list.
func TestServedMCPLineNamesSeatsThatDiffer(t *testing.T) {
	line := renderMCPLine([]MCPSet{
		{Harness: "claude_code", Servers: []string{"a", "b"}},
		{Harness: "claude_code@seat-1", Servers: []string{"a"}},
		{Harness: "claude_code@seat-2", Servers: []string{"a", "b"}},
		{Harness: "codex", Servers: []string{"c"}},
	}, budgetMCP)
	if !strings.HasPrefix(line, "MCP: claude_code[a,b] codex[c]; claude_code seats differ: seat-1 (compound harness check)") || strings.Contains(line, "seat-2") {
		t.Fatalf("served MCP line = %q", line)
	}
	if line := renderMCPLine([]MCPSet{{Harness: "h1", Servers: []string{"x"}}}, budgetMCP); line != "MCP: h1[x]" {
		t.Fatalf("no seats, no suffix: %q", line)
	}
}

func TestResolveVersionsWithoutExecuting(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	// A symlink into a versioned install dir.
	real := filepath.Join(root, "cask", "tool-a", "1.4.2", "bin", "tool-a")
	dmWriteFile(t, real, "#!/bin/sh\ntouch "+filepath.Join(root, "EXECUTED")+"\n")
	os.Chmod(real, 0o755)
	os.MkdirAll(bin, 0o755)
	if err := os.Symlink(real, filepath.Join(bin, "tool-a")); err != nil {
		t.Fatal(err)
	}
	// A wrapper script resolved through a vendor version-pin directory.
	dmWriteFile(t, filepath.Join(bin, "claude"), "#!/bin/sh\ntouch "+filepath.Join(root, "EXECUTED")+"\n")
	os.Chmod(filepath.Join(bin, "claude"), 0o755)
	for _, v := range []string{"2.9.0", "2.10.1", "2.10.0"} {
		dmWriteFile(t, filepath.Join(root, ".local/share/claude/versions", v), "x")
	}
	// An unversioned binary falls back to a fingerprint.
	dmWriteFile(t, filepath.Join(bin, "tool-b"), "#!/bin/sh\n")
	os.Chmod(filepath.Join(bin, "tool-b"), 0o755)

	hs := ResolveVersions([]BinarySpec{{"a", "tool-a"}, {"claude_code", "claude"}, {"b", "tool-b"}, {"c", "tool-missing"}}, []string{bin}, root)
	want := []string{"1.4.2", "2.10.1", "", "not-found"}
	for i, h := range hs {
		if want[i] != "" && h.Version != want[i] {
			t.Fatalf("%s version = %q, want %q", h.Harness, h.Version, want[i])
		}
	}
	if !strings.HasPrefix(hs[2].Version, "unversioned@") {
		t.Fatalf("unversioned binary should fingerprint, got %q", hs[2].Version)
	}
	if _, err := os.Stat(filepath.Join(root, "EXECUTED")); err == nil {
		t.Fatal("probe executed a binary; it must only observe")
	}
}

func baseInputs(t *testing.T, root string) Inputs {
	t.Helper()
	cfg := filepath.Join(root, "cfg.json")
	dmWriteFile(t, cfg, `{"mcpServers":{"alpha":{}}}`)
	bin := filepath.Join(root, "bin")
	real := filepath.Join(root, "cask", "tool-a", "1.0.0", "bin", "tool-a")
	dmWriteFile(t, real, "x")
	os.Chmod(real, 0o755)
	os.MkdirAll(bin, 0o755)
	os.Symlink(real, filepath.Join(bin, "tool-a"))
	return Inputs{
		DoorsJSON:       []byte(syntheticDoorReport),
		DoorsObservedAt: doorNow.Add(-time.Hour),
		MCPSources:      []MCPSource{{Harness: "h1", Kind: MCPKindJSONServers, Path: cfg, Display: "~/cfg.json"}},
		Binaries:        []BinarySpec{{"a", "tool-a"}},
		PathDirs:        []string{bin},
		HomeDir:         root,
		Models:          []ModelLane{{Launcher: "lane-one", Route: "vendor/model-1", Harness: "a"}},
		ModelsObserved:  true,
	}
}

func TestRefreshChangedSinceLastTracksVersionAndMCPAndDoorChanges(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	in := baseInputs(t, root)
	first, err := Refresh(home, in, doorNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.ChangedSinceLast) != 0 {
		t.Fatalf("first snapshot has nothing to diff against, got %v", first.ChangedSinceLast)
	}
	// Second snapshot: version string changes, MCP server added, door flips, model moves.
	if err := os.Rename(filepath.Join(root, "cask", "tool-a", "1.0.0"), filepath.Join(root, "cask", "tool-a", "1.1.0")); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(root, "bin", "tool-a"))
	os.Symlink(filepath.Join(root, "cask", "tool-a", "1.1.0", "bin", "tool-a"), filepath.Join(root, "bin", "tool-a"))
	dmWriteFile(t, filepath.Join(root, "cfg.json"), `{"mcpServers":{"alpha":{},"beta":{}}}`)
	in.DoorsJSON = []byte(strings.Replace(syntheticDoorReport, `"door":"web","status":"PASS"`, `"door":"web","status":"FAIL"`, 1))
	in.Models = []ModelLane{{Launcher: "lane-one", Route: "vendor/model-2", Harness: "a"}}
	second, err := Refresh(home, in, doorNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a version 1.0.0->1.1.0", "mcp beta added to h1", "door web pass->fail", "launcher lane-one model vendor/model-1->vendor/model-2"}
	joined := strings.Join(second.ChangedSinceLast, "\n")
	for _, w := range want {
		if !strings.Contains(joined, w) {
			t.Fatalf("changed_since_last missing %q in:\n%s", w, joined)
		}
	}
	// A third refresh that observes nothing new keeps the diff empty but remembers recent changes.
	third, err := Refresh(home, in, doorNow.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(third.ChangedSinceLast) != 0 {
		t.Fatalf("no change since second snapshot, got %v", third.ChangedSinceLast)
	}
	if len(third.RecentChanges) != len(want) {
		t.Fatalf("recent changes must roll forward 72h, got %+v", third.RecentChanges)
	}
	// ...and forgets them after 72h.
	fourth, _ := Refresh(home, in, doorNow.Add(80*time.Hour))
	if len(fourth.RecentChanges) != 0 {
		t.Fatalf("changes older than 72h must age out, got %+v", fourth.RecentChanges)
	}
	if _, err := os.Stat(doorMapPath(home, doorMapPrevious)); err != nil {
		t.Fatalf("previous snapshot must be kept: %v", err)
	}
}

func TestRefreshWithoutDoorReportCarriesDoorsWithOriginalObservationTime(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	in := baseInputs(t, root)
	if _, err := Refresh(home, in, doorNow); err != nil {
		t.Fatal(err)
	}
	in.DoorsJSON, in.DoorsObservedAt = nil, time.Time{}
	in.ModelsObserved = false
	m, err := Refresh(home, in, doorNow.Add(30*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Doors) != 4 || m.DoorsObservedAt != doorNow.Add(-time.Hour).Format(time.RFC3339) {
		t.Fatalf("doors must carry forward unchanged with their original time: %+v %s", m.Doors, m.DoorsObservedAt)
	}
	if len(m.Models) != 1 {
		t.Fatalf("models must carry forward, got %v", m.Models)
	}
	if got := ServeDoorMap(home, doorNow.Add(30*time.Hour), DefaultDoorMapTTL); !strings.Contains(got, "STALE") {
		t.Fatalf("a refresh must not launder old door statuses into fresh ones:\n%s", got)
	}
}

// A fresh install has no door map, and a first-time user has no door report to build one
// from, so the session-start block says nothing rather than asking for one. Corrupt and stale
// snapshots stay visible notices (below): those are maps someone made that went bad.
func TestServeDoorMapMissingServesNothing(t *testing.T) {
	if got := ServeDoorMap(t.TempDir(), doorNow, DefaultDoorMapTTL); got != "" {
		t.Fatalf("missing snapshot must serve nothing, got %q", got)
	}
}

func TestServeDoorMapCorruptIsAVisibleNotice(t *testing.T) {
	home := t.TempDir()
	dmWriteFile(t, SnapshotPath(home), `{"schema_version":"other"}`)
	if got := ServeDoorMap(home, doorNow, DefaultDoorMapTTL); !strings.Contains(got, "unreadable") {
		t.Fatalf("got %q", got)
	}
}

func TestServeDoorMapFreshContainsDoorsRecipesAndChanges(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	in := baseInputs(t, root)
	if _, err := Refresh(home, in, doorNow); err != nil {
		t.Fatal(err)
	}
	dmWriteFile(t, filepath.Join(root, "cfg.json"), `{"mcpServers":{"alpha":{},"beta":{}}}`)
	if _, err := Refresh(home, in, doorNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got := ServeDoorMap(home, doorNow.Add(2*time.Hour), DefaultDoorMapTTL)
	for _, want := range []string{"## Door map", WiringHint + "\n", "doors checked 3h ago", "PASS web: websearch", "HUMAN gui:", "FAIL devices:", "MCP: h1[alpha,beta]", "Models: lane-one=vendor/model-1", "Changed: mcp beta added to h1 (1h)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("served block missing %q:\n%s", want, got)
		}
	}
	// Harness versions stay in `compound doors show`; the served block is for acting.
	if strings.Contains(got, "Versions:") {
		t.Fatalf("served block must not carry the harness Versions line:\n%s", got)
	}
	if len(got) > MaxServedBytes {
		t.Fatalf("served block is %d bytes, cap %d", len(got), MaxServedBytes)
	}
}

func TestServeDoorMapStaleBeyondTTLWithholdsStatuses(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	if _, err := Refresh(home, baseInputs(t, root), doorNow); err != nil {
		t.Fatal(err)
	}
	// doors observed 1h before doorNow; TTL 24h.
	fresh := ServeDoorMap(home, doorNow.Add(22*time.Hour), DefaultDoorMapTTL)
	if strings.Contains(fresh, "STALE") || !strings.Contains(fresh, "PASS web") {
		t.Fatalf("inside TTL must serve statuses:\n%s", fresh)
	}
	stale := ServeDoorMap(home, doorNow.Add(26*time.Hour), DefaultDoorMapTTL)
	if !strings.Contains(stale, "STALE") || strings.Contains(stale, "PASS web") || !strings.Contains(stale, "compound doors refresh") {
		t.Fatalf("beyond TTL must withhold statuses and say how to refresh:\n%s", stale)
	}
}

func TestRenderDoorMapNeverExceedsCapUnderWorstCase(t *testing.T) {
	long := strings.Repeat("longword ", 60)
	m := DoorMap{SchemaVersion: DoorMapSchema, GeneratedAt: doorNow.Format(time.RFC3339)}
	for i := 0; i < 40; i++ {
		st := StatusPass
		if i%5 == 0 {
			st = StatusFail
		}
		m.Doors = append(m.Doors, Door{Name: fmt.Sprintf("door-%02d", i), Status: st, Detail: long, Use: long})
	}
	for h := 0; h < 6; h++ {
		var names []string
		for i := 0; i < 40; i++ {
			names = append(names, fmt.Sprintf("server-%d-%02d", h, i))
		}
		m.MCP = append(m.MCP, MCPSet{Harness: fmt.Sprintf("harness-%d", h), Servers: names})
		m.Harnesses = append(m.Harnesses, HarnessVersion{Harness: fmt.Sprintf("harness-%d", h), Version: "10.20.30-beta.1"})
	}
	for i := 0; i < 50; i++ {
		m.Models = append(m.Models, ModelLane{Launcher: fmt.Sprintf("launcher-%d", i), Route: "vendor/model-name-long"})
		m.RecentChanges = append(m.RecentChanges, Change{What: long, At: doorNow.Format(time.RFC3339)})
	}
	got := RenderDoorMap(m, doorNow, doorNow)
	if len(got) > MaxServedBytes {
		t.Fatalf("worst case rendered %d bytes, cap %d:\n%s", len(got), MaxServedBytes, got)
	}
	if !strings.Contains(got, "FAIL door-00") || !strings.Contains(got, "+") {
		t.Fatalf("failing doors must survive truncation and omissions must be counted:\n%s", got)
	}
	// Multi-byte content must never be cut mid-rune.
	m.Doors[0].Detail = strings.Repeat("é", 400)
	if out := RenderDoorMap(m, doorNow, doorNow); !strings.HasSuffix(out, "") || strings.ToValidUTF8(out, "?") != out {
		t.Fatal("served block is not valid UTF-8 after truncation")
	}
}

func TestRealisticSnapshotFitsWithMostRecipesVisible(t *testing.T) {
	var doors []Door
	for _, n := range []string{"disk", "web", "asc-api", "asc-web", "applescript", "gui", "simulator", "storekit", "devices", "gcloud", "browser", "browser-auth", "images", "helpers"} {
		doors = append(doors, Door{Name: n, Status: StatusPass, Detail: "d", Use: "run the standard command for " + n + " with the usual arguments and flags"})
	}
	m := DoorMap{SchemaVersion: DoorMapSchema, GeneratedAt: doorNow.Format(time.RFC3339), Doors: doors,
		MCP: []MCPSet{{Harness: "claude_code", Servers: []string{"a", "b"}}, {Harness: "codex", Servers: []string{"c", "d", "e"}}}}
	got := RenderDoorMap(m, doorNow, doorNow)
	if len(got) > MaxServedBytes || strings.Count(got, "PASS ") < 10 {
		t.Fatalf("len=%d recipes=%d\n%s", len(got), strings.Count(got, "PASS "), got)
	}
}

// A machine shaped like the operator's: three non-passing doors, twelve
// passing doors whose recipes run up to ~200 bytes, several MCP sets, harness
// versions, fifteen model lanes and recent changes. Every recipe must reach the
// harness whole — a recipe cut by "…" is a door the harness rediscovers by hand.
func TestLiveShapedSnapshotServesEveryRecipeWhole(t *testing.T) {
	recipe := func(name string, n int) string {
		s := "tool-" + name + " --flag <value>"
		for len(s) < n {
			s += " then step"
		}
		return s[:n]
	}
	m := DoorMap{SchemaVersion: DoorMapSchema, GeneratedAt: doorNow.Format(time.RFC3339),
		Doors: []Door{
			{Name: "disk", Status: StatusFail, Detail: strings.Repeat("d", 78)},
			{Name: "store-web", Status: StatusFail, Detail: strings.Repeat("d", 67)},
			{Name: "surface", Status: StatusUnknown, Detail: strings.Repeat("d", 160)},
		}}
	for i, n := range []int{75, 110, 100, 175, 120, 185, 70, 100, 125, 55, 80, 35} {
		name := fmt.Sprintf("door-%02d", i)
		m.Doors = append(m.Doors, Door{Name: name, Status: StatusPass, Detail: "ok", Use: recipe(name, n)})
	}
	m.MCP = []MCPSet{{Harness: "h1", Servers: []string{"a", "b"}}, {Harness: "h2", Servers: []string{"c", "d", "e", "f"}}, {Harness: "bridge", Servers: strings.Fields(strings.Repeat("server ", 23))}}
	for _, h := range []string{"h1", "h2", "h3", "h4"} {
		m.Harnesses = append(m.Harnesses, HarnessVersion{Harness: h, Version: "2.1.309"})
	}
	for i := 0; i < 15; i++ {
		m.Models = append(m.Models, ModelLane{Launcher: fmt.Sprintf("lane-%02d", i), Route: "vendor/model-name"})
		m.RecentChanges = append(m.RecentChanges, Change{What: fmt.Sprintf("lane-%02d route changed", i), At: doorNow.Format(time.RFC3339)})
	}
	got := RenderDoorMap(m, doorNow, doorNow)
	if len(got) > MaxServedBytes {
		t.Fatalf("served %d bytes, cap %d:\n%s", len(got), MaxServedBytes, got)
	}
	for _, d := range m.Doors {
		if d.Status == StatusPass && !strings.Contains(got, "PASS "+d.Name+": "+d.Use+"\n") {
			t.Fatalf("recipe for %s not served whole:\n%s", d.Name, got)
		}
	}
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, "PASS") && strings.HasSuffix(line, "…") {
			t.Fatalf("PASS line cut: %q", line)
		}
	}
	if strings.Contains(got, "Versions:") || !strings.Contains(got, "FAIL disk:") || !strings.Contains(got, "UNKNOWN surface:") {
		t.Fatalf("block must keep non-passing doors and drop harness versions:\n%s", got)
	}
	if !strings.Contains(got, "\n"+WiringHint+"\n") {
		t.Fatalf("a full block must still point at the harness wiring map:\n%s", got)
	}
}

// The wiring pointer rides inside the capped block, survives the worst case,
// and the full drilldown carries it too.
func TestWiringHintIsServedAndShown(t *testing.T) {
	if len(WiringHint) > 100 || !strings.Contains(WiringHint, "compound harness map") || !strings.Contains(WiringHint, "compound harness check") {
		t.Fatalf("hint must be one short line naming both commands: %q", WiringHint)
	}
	long := strings.Repeat("longword ", 60)
	m := DoorMap{SchemaVersion: DoorMapSchema, GeneratedAt: doorNow.Format(time.RFC3339)}
	for i := 0; i < 40; i++ {
		m.Doors = append(m.Doors, Door{Name: fmt.Sprintf("door-%02d", i), Status: StatusFail, Detail: long})
	}
	if got := RenderDoorMap(m, doorNow, doorNow); len(got) > MaxServedBytes || !strings.Contains(got, WiringHint) {
		t.Fatalf("worst case (%d bytes) lost the wiring hint:\n%s", len(got), got)
	}
	if got := FormatDoorMap(m, doorNow); !strings.Contains(got, "\n"+WiringHint+"\n") {
		t.Fatalf("doors show must carry the wiring hint:\n%s", got)
	}
}

// TestNonPassLineIsNotCutWhileBudgetRemains: a non-PASS line carries the cause
// the reader must act on. It may be cut only when the served block has reached
// its cap; a cut line next to unused bytes is a cause hidden for nothing.
func TestNonPassLineIsNotCutWhileBudgetRemains(t *testing.T) {
	cases := map[string]DoorMap{
		"short block": {SchemaVersion: DoorMapSchema, GeneratedAt: doorNow.Format(time.RFC3339), Doors: []Door{
			{Name: "surface", Status: StatusUnknown, Detail: strings.Repeat("cause ", 40)},
			{Name: "web", Status: StatusPass, Use: "search-cli <query>"},
		}},
		"long cause in a full block": {SchemaVersion: DoorMapSchema, GeneratedAt: doorNow.Format(time.RFC3339), Doors: []Door{
			{Name: "disk", Status: StatusFail, Detail: strings.Repeat("d", 78)},
			{Name: "surface", Status: StatusUnknown, Detail: strings.Repeat("cause ", 400)},
		}},
	}
	for i := 0; i < 12; i++ {
		m := cases["long cause in a full block"]
		m.Doors = append(m.Doors, Door{Name: fmt.Sprintf("door-%02d", i), Status: StatusPass, Use: strings.Repeat("step ", 24)})
		cases["long cause in a full block"] = m
	}
	// Several cut lines of uneven length near the cap: one that needs a few
	// bytes must not strand the share the longer ones could still use.
	for pass := 8; pass <= 16; pass += 4 {
		m := DoorMap{SchemaVersion: DoorMapSchema, GeneratedAt: doorNow.Format(time.RFC3339), Doors: []Door{
			{Name: "near", Status: StatusFail, Detail: strings.Repeat("n", 92)},
			{Name: "mid", Status: StatusHuman, Detail: strings.Repeat("m", 130)},
			{Name: "long-a", Status: StatusUnknown, Detail: strings.Repeat("a ", 300)},
			{Name: "long-b", Status: StatusUnknown, Detail: strings.Repeat("b ", 300)},
		}}
		for i := 0; i < pass; i++ {
			m.Doors = append(m.Doors, Door{Name: fmt.Sprintf("door-%02d", i), Status: StatusPass, Use: strings.Repeat("step ", 26)})
		}
		cases[fmt.Sprintf("uneven cuts with %d recipes", pass)] = m
	}
	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			got := RenderDoorMap(m, doorNow, doorNow)
			if len(got) > MaxServedBytes {
				t.Fatalf("served %d bytes, cap %d", len(got), MaxServedBytes)
			}
			for _, line := range strings.Split(got, "\n") {
				if strings.HasPrefix(line, "PASS") || !strings.HasSuffix(line, "…") {
					continue
				}
				if unused := MaxServedBytes - len(got); unused > 8 {
					t.Fatalf("non-PASS line cut to %d bytes while %d of %d bytes are unused: %q", len(line), unused, MaxServedBytes, line)
				}
			}
		})
	}
}

func TestDoorMapFailedRotationKeepsCurrent(t *testing.T) {
	dir := t.TempDir()
	in := baseInputs(t, t.TempDir())
	first, err := Refresh(dir, in, doorNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(doorMapPath(dir, doorMapPrevious), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Refresh(dir, in, doorNow.Add(time.Hour)); err == nil {
		t.Fatal("rotation error was hidden")
	}
	current, err := LoadDoorMap(dir)
	if err != nil || current.GeneratedAt != first.GeneratedAt {
		t.Fatalf("current is %+v, %v", current, err)
	}
}

func TestOlderDoorMapRefreshPreservesNewerObservations(t *testing.T) {
	instant := doorNow.Add(900 * time.Millisecond)
	dir := t.TempDir()
	in := baseInputs(t, t.TempDir())
	first, err := Refresh(dir, in, instant)
	if err != nil {
		t.Fatal(err)
	}
	stale := in
	stale.Models = nil
	if _, err := Refresh(dir, stale, instant.Add(-time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	got, err := LoadDoorMap(dir)
	if err != nil || got.GeneratedAt != first.GeneratedAt || len(got.Models) != len(first.Models) {
		t.Fatalf("stale refresh replaced current: %+v, %v", got, err)
	}
}

func TestDoorMapShowsToolVersionProofAndJobsFromTheDoctorReport(t *testing.T) {
	report := []byte(`[
	  {"door":"preview-tool","status":"PASS","version":"1.2.3","last_proof_at":"2026-10-20T15:05:00+03:00","proof_version":"1.2.2","proof_source":"receipt:preview-fixture","jobs":["Image","video","image",""]},
	  {"door":"frame-tool","status":"FAIL","version":"2.0.1","last_proof_at":"2026-10-19T10:00:00Z","proof_version":"2.0.1","proof_source":"receipt:frame-fixture","jobs":["image"]},
	  {"door":"mail-tool","status":"PASS","version":"5.1.0","last_proof_at":"tomorrow","jobs":["sign-in"]}
	]`)
	home := t.TempDir()
	m, err := Refresh(home, Inputs{DoorsJSON: report}, doorNow)
	if err != nil {
		t.Fatal(err)
	}
	for _, reading := range []string{ServeDoorMap(home, doorNow, 0), FormatDoorMap(m, doorNow)} {
		for _, want := range []string{"preview-tool", "1.2.3", "2026-10-20 on 1.2.2", "2.0.1", "2026-10-19", "image: frame-tool (fail), preview-tool", "video: preview-tool", "sign-in: mail-tool", "proof unknown"} {
			if !strings.Contains(reading, want) {
				t.Errorf("door map lacks %q:\n%s", want, reading)
			}
		}
		if strings.Contains(reading, "tomorrow") {
			t.Errorf("invalid proof stamp leaked: %s", reading)
		}
	}
}

func TestDoorMapKeepsProofOnTheVersionThatRan(t *testing.T) {
	home := t.TempDir()
	first := []byte(`[{"door":"worker","status":"PASS","version":"1.0","last_proof_at":"2026-10-21T10:00:00Z","proof_version":"1.0","proof_source":"receipt:fixture","jobs":["test"]}]`)
	if _, err := Refresh(home, Inputs{DoorsJSON: first}, doorNow); err != nil {
		t.Fatal(err)
	}
	later := doorNow.Add(time.Minute)
	next := []byte(`[{"door":"worker","status":"PASS","version":"2.0","last_proof_at":"2026-10-25T10:00:00Z","proof_version":"2.0","proof_source":"receipt:future"}]`)
	m, err := Refresh(home, Inputs{DoorsJSON: next, DoorsObservedAt: later.Add(5 * 24 * time.Hour)}, later)
	if err != nil {
		t.Fatal(err)
	}
	d := m.Doors[0]
	if d.Version != "2.0" || d.ProofVersion != "1.0" || d.LastProofAt != "2026-10-21T10:00:00Z" || d.ProofSource != "receipt:fixture" {
		t.Fatalf("worker observation %+v", d)
	}
	text := FormatDoorMap(m, later)
	if !strings.Contains(text, "version 1.0->2.0") || !strings.Contains(text, "job options changed") {
		t.Fatalf("changes not surfaced: %s", text)
	}
}

func TestDoorMapCannotAttachProofNewerThanAnOlderObservation(t *testing.T) {
	home := t.TempDir()
	proof := doorNow.Add(-time.Minute).Format(time.RFC3339)
	report := []byte(fmt.Sprintf(`[{"door":"worker","status":"PASS","version":"1.0","last_proof_at":%q,"proof_version":"1.0","proof_source":"receipt:fixture"}]`, proof))
	if _, err := Refresh(home, Inputs{DoorsJSON: report}, doorNow); err != nil {
		t.Fatal(err)
	}
	older := []byte(`[{"door":"worker","status":"FAIL","version":"1.0"}]`)
	observation := doorNow.Add(-2 * time.Minute)
	m, err := Refresh(home, Inputs{DoorsJSON: older, DoorsObservedAt: observation}, doorNow.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if m.DoorsObservedAt == observation.Format(time.RFC3339) && m.Doors[0].LastProofAt != "" {
		t.Fatalf("older observation inherited a later proof: %+v", m.Doors[0])
	}
}

func TestDoorMapServeKeepsModelOptionsAndProofIdentityUnderRecipePressure(t *testing.T) {
	var m DoorMap
	for _, job := range []string{"image", "video", "store pictures", "sign-in"} {
		for i := 0; i < 6; i++ {
			name := fmt.Sprintf("%s-tested-option-%d", strings.ReplaceAll(job, " ", "-"), i)
			m.Doors = append(m.Doors, Door{Name: name, Status: StatusListed, Jobs: []string{job}, Use: strings.Repeat("long checked recipe ", 14)})
		}
	}
	m.Doors = append(m.Doors, Door{Name: "verified-worker", Status: StatusPass, Version: "2.0.0", ProofVersion: "1.0.5",
		LastProofAt: "2026-10-21T10:00:00Z", ProofSource: "receipt:fixture", Use: strings.Repeat("use the qualified worker ", 14)})
	served := RenderDoorMap(m, doorNow, doorNow)
	if len(served) > MaxServedBytes || !strings.Contains(served, "verified-worker [2.0.0, proof 2026-10-21 on 1.0.5]") {
		t.Fatalf("serving clipped a proof identity: %s", served)
	}
	for _, door := range m.Doors[:len(m.Doors)-1] {
		found := false
		for _, line := range strings.Split(served, "\n") {
			if strings.HasPrefix(line, door.Jobs[0]+": ") && strings.Contains(line, door.Name) {
				found = true
			}
		}
		if !found {
			t.Fatalf("job %s lost %s: %s", door.Jobs[0], door.Name, served)
		}
	}
}

func TestDoorMapBudgetKeepsJobHeadingsAndFailingNotice(t *testing.T) {
	m := DoorMap{}
	for _, job := range []string{"image", "sign-in", "store pictures", "video"} {
		for i := range 9 {
			m.Doors = append(m.Doors, Door{
				Name: fmt.Sprintf("%s-tool-%d", job, i), Status: StatusListed, Jobs: []string{job},
				Version: "1.0.0", Use: strings.Repeat("run option ", 12),
			})
		}
	}
	m.Doors = append(m.Doors, Door{Name: "sync", Status: StatusFail, Detail: "last sync failed"})
	short, complete := (SessionDoorMap{m: m, now: doorNow, observed: doorNow, fresh: true}).Within(1150)
	for _, text := range []string{RenderDoorMap(m, doorNow, doorNow), short} {
		for _, want := range []string{"FAIL sync: last sync failed", "image:", "sign-in:", "store pictures:", "video:"} {
			if !strings.Contains(text, want) {
				t.Errorf("door map missing %q:\n%s", want, text)
			}
		}
	}
	if len(short) > 1150 || !complete {
		t.Fatalf("short door map incorrectly sized: %d bytes, complete=%t", len(short), complete)
	}
}

func TestRefreshOrdersEvidenceWithinTheSameSecond(t *testing.T) {
	home := t.TempDir()
	stamp := doorNow.Truncate(time.Second).Add(800 * time.Millisecond)
	report := func(version string, proof time.Time) []byte {
		return []byte(fmt.Sprintf(`[{"door":"fixture","status":"PASS","version":%q,"last_proof_at":%q,"proof_version":%q,"proof_source":"receipt:fixture"}]`, version, proof.Format(time.RFC3339Nano), version))
	}
	m, err := Refresh(home, Inputs{DoorsJSON: report("new", stamp.Add(time.Millisecond)), DoorsObservedAt: stamp}, stamp.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if m.Doors[0].LastProofAt != "" {
		t.Errorf("a later proof was attached to an earlier observation: %+v", m.Doors[0])
	}
	older := stamp.Add(-time.Millisecond)
	m, err = Refresh(home, Inputs{DoorsJSON: report("old", older), DoorsObservedAt: older}, stamp.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if m.Doors[0].Version != "new" || m.DoorsObservedAt != stamp.Format(time.RFC3339Nano) {
		t.Errorf("a later refresh of an older file replaced the newest observation: %+v at %s", m.Doors[0], m.DoorsObservedAt)
	}
}

func TestDoorMapDistinguishesBuildsWithLongSharedVersionPrefix(t *testing.T) {
	prefix := strings.Repeat("a", 60)
	raw := []byte(fmt.Sprintf(`[{"door":"fixture","status":"PASS","version":%q,"last_proof_at":%q,"proof_version":%q,"proof_source":"receipt:fixture"}]`, prefix+"1", doorNow.Format(time.RFC3339), prefix+"2"))
	home := t.TempDir()
	m, err := Refresh(home, Inputs{DoorsJSON: raw}, doorNow)
	if err != nil {
		t.Fatal(err)
	}
	if d := m.Doors[0]; d.Version == d.ProofVersion || !strings.Contains(ServeDoorMap(home, doorNow, 0), " on ") {
		t.Fatalf("the agent was shown a proof for a different build as current: %+v", d)
	}
}

func TestDoorMapDatesLatestCheckSeparatelyFromPriorProof(t *testing.T) {
	home := t.TempDir()
	good := []byte(`[{"door":"worker","status":"PASS","version":"1.0.0","last_proof_at":"2026-10-19T10:00:00Z","proof_version":"1.0.0","proof_source":"receipt:successful-worker"}]`)
	if _, err := Refresh(home, Inputs{DoorsJSON: good}, doorNow); err != nil {
		t.Fatal(err)
	}
	failed := []byte(`[
		{"door":"worker","status":"FAIL","version":"2.0.0","detail":"connection refused","last_check_at":"2026-10-20T15:05:00+03:00","check_source":"doctor:worker connection"},
		{"door":"disk","status":"PASS","last_check_at":"2026-10-20T12:05:00Z","check_source":"doctor:disk capacity"},
		{"door":"skipped","status":"UNKNOWN","last_check_at":"2026-10-20T12:05:00Z","check_source":"doctor:skipped"},
		{"door":"future","status":"FAIL","last_check_at":"2026-10-25T10:00:00Z","check_source":"doctor:future"},
		{"door":"no-source","status":"FAIL","last_check_at":"2026-10-20T12:05:00Z"}
	]`)
	now := doorNow.Add(time.Minute)
	m, err := Refresh(home, Inputs{DoorsJSON: failed, DoorsObservedAt: now.Add(time.Hour)}, now)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(m.Doors[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"2026-10-20T12:05:00Z", "doctor:worker connection", "receipt:successful-worker"} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("snapshot lacks %q: %s", want, encoded)
		}
	}
	shown := FormatDoorMap(m, now)
	served := ServeDoorMap(home, now.Add(time.Hour), 0)
	short, _ := LoadSessionDoorMap(home, now.Add(time.Hour), 0).Within(900)
	for _, reading := range []string{shown, served, short} {
		for _, want := range []string{"FAIL worker", "checked 2026-10-20", "proof 2026-10-19 on 1.0.0", "connection refused"} {
			if !strings.Contains(reading, want) {
				t.Errorf("door map lacks %q:\n%s", want, reading)
			}
		}
		if strings.Contains(reading, "doctor:skipped") || strings.Contains(reading, "2026-10-25") {
			t.Errorf("invalid check leaked: %s", reading)
		}
	}
	if !strings.Contains(shown, "checked: 2026-10-20T12:05:00Z via doctor:disk capacity") ||
		strings.Contains(shown, "PASS disk [proof") || strings.Count(shown, "    checked: ") != 2 {
		t.Fatalf("full snapshot mixed check and proof dates: %s", shown)
	}
}

func TestDoorMapKeepsLateProofAndPointsToRemainingVersionedTools(t *testing.T) {
	var doors []Door
	for i := range 16 {
		doors = append(doors, Door{Name: fmt.Sprintf("older-tool-%02d", i), Status: StatusListed, Version: "1.0",
			Use: strings.Repeat("command ", 12)})
	}
	doors = append(doors, Door{
		Name: "browser-tool", Status: StatusPass, Version: "2.0",
		LastProofAt: "2026-10-20T12:05:00Z", ProofVersion: "2.0", ProofSource: "doctor:read title",
		Jobs: []string{"sign-in"},
	})
	if err := json.Unmarshal([]byte(`{"job_scope":"tab listing only"}`), &doors[len(doors)-1]); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(renderDoorLines(doors, 205, 0), "\n")
	if len(got) > 205 || !strings.Contains(got, "browser-tool [2.0, proof 2026-10-20]") ||
		!strings.Contains(got, "More doors:") ||
		!strings.Contains(got, "compound doors show") {
		t.Fatalf("proof or overflow pointer missing: %s", got)
	}
	if got := renderDoorJobs(doors, 0); len(got) != 1 || got[0] != "sign-in: browser-tool (tab listing only)" {
		t.Fatalf("job scope missing: %v", got)
	}
}

func TestScheduledDoorReportKeepsEvidenceBoundToItsObservation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")
	reportPath := filepath.Join(t.TempDir(), "door-report.json")
	stamp := doorNow.Truncate(time.Second).Add(500 * time.Millisecond)
	prefix := strings.Repeat("x", 60)
	oldBuild, newBuild := prefix+"1", prefix+"2"
	future := stamp.Add(time.Millisecond).Format(time.RFC3339Nano)
	firstProof := stamp.Add(-time.Hour).Format(time.RFC3339Nano)
	failedAt := stamp.Add(-time.Millisecond).Format(time.RFC3339Nano)
	versionedTool := `{"door":"image-tool","status":"LISTED","version":"3.1.0","jobs":["image"]}`
	publish := func(observed, now time.Time, report string) DoorMap {
		t.Helper()
		dmWriteFile(t, reportPath, report)
		if err := os.Chtimes(reportPath, observed, observed); err != nil {
			t.Fatal(err)
		}
		m, err := refreshFromEnvironment(home, doorsFlags{doctorJSON: reportPath}, now)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	publish(stamp.Add(-time.Minute), stamp.Add(-time.Minute), fmt.Sprintf(`[
		{"door":"browser-tool","status":"PASS","version":%q,"last_proof_at":%q,"proof_version":%q,"proof_source":"receipt:first-build"},
		{"door":"failure-tool","status":"FAIL","version":"1.0","last_check_at":%q,"check_source":"doctor:earlier-failure"},
		%s
	]`, oldBuild, firstProof, oldBuild, firstProof, versionedTool))
	m := publish(stamp, stamp.Add(time.Second), fmt.Sprintf(`[
		{"door":"browser-tool","status":"PASS","version":%q,"last_proof_at":%q,"proof_version":%q,"proof_source":"receipt:future"},
		{"door":"failure-tool","status":"FAIL","version":"1.0","last_check_at":%q,"check_source":"doctor:current-failure","last_proof_at":%q,"proof_version":"1.0","proof_source":"receipt:contradictory"},
		{"door":"future-tool","status":"FAIL","last_check_at":%q,"check_source":"doctor:future"},
		%s
	]`, newBuild, future, newBuild, failedAt, failedAt, future, versionedTool))
	browser, failure, futureDoor, added := m.Doors[0], m.Doors[1], m.Doors[2], m.Doors[3]
	if browser.Version != newBuild || browser.ProofVersion != oldBuild || browser.LastProofAt != firstProof {
		t.Errorf("scheduled report confused the builds or attached future proof: %+v", browser)
	}
	if failure.LastProofAt != "" || failure.ProofVersion != "" || failure.ProofSource != "" {
		t.Errorf("failed check gained a passing proof: %+v", failure)
	}
	if futureDoor.LastProofAt != "" || added.Name != "image-tool" || added.Version != "3.1.0" || len(added.Jobs) != 1 {
		t.Errorf("scheduled report produced wrong future or added-tool rows: %+v %+v", futureDoor, added)
	}
	raw, err := json.Marshal(m.Doors)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{failedAt, "doctor:current-failure"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("dated failure omitted %q: %s", want, raw)
		}
	}
	if strings.Contains(string(raw), "doctor:future") {
		t.Errorf("future check survived: %s", raw)
	}
	readback := ServeDoorMap(home, stamp.Add(time.Second), 0)
	for _, want := range []string{"proof 2026-10-21 on a different build", "FAIL failure-tool [1.0, checked 2026-10-21]", "image: image-tool (listed)"} {
		if !strings.Contains(readback, want) {
			t.Errorf("serve omitted %q:\n%s", want, readback)
		}
	}
	delayed := publish(stamp.Add(-time.Millisecond), stamp.Add(2*time.Second), `[{"door":"browser-tool","status":"PASS","version":"obsolete"}]`)
	if delayed.DoorsObservedAt != m.DoorsObservedAt || len(delayed.Doors) != 4 || delayed.Doors[0].Version != newBuild || delayed.Doors[1].LastProofAt != "" || delayed.Doors[3].Name != "image-tool" {
		t.Fatalf("stale scheduled file replaced newer evidence: %+v", delayed)
	}
}

func TestScheduledDoorReportKeepsNewerCheckForTheSameBuildAndScope(t *testing.T) {
	home := t.TempDir()
	good := []byte(`[{"door":"tool","status":"PASS","detail":"read succeeded","version":"1.0","last_check_at":"2026-10-21T10:00:02Z","check_source":"doctor:read","last_proof_at":"2026-10-21T10:00:02Z","proof_version":"1.0","proof_source":"doctor:read"}]`)
	if _, err := Refresh(home, Inputs{DoorsJSON: good}, doorNow); err != nil {
		t.Fatal(err)
	}
	delayed := []byte(`[
		{"door":"tool","status":"FAIL","detail":"old read failed","version":"1.0","last_check_at":"2026-10-21T10:00:01Z","check_source":"doctor:read","jobs":["image"]},
		{"door":"added","status":"LISTED","version":"2.0"}
	]`)
	now := doorNow.Add(time.Minute)
	m, err := Refresh(home, Inputs{DoorsJSON: delayed, DoorsObservedAt: now}, now)
	if err != nil {
		t.Fatal(err)
	}
	row := m.Doors[0]
	if row.Status != StatusPass || row.Detail != "read succeeded" || row.LastCheckAt != "2026-10-21T10:00:02Z" ||
		len(row.Jobs) != 1 || len(m.Doors) != 2 || m.Doors[1].Name != "added" {
		t.Fatalf("delayed check replaced recent evidence or lost incoming inventory: %+v", m.Doors)
	}

	for _, change := range []struct{ from, to string }{
		{`"version":"1.0"`, `"version":"2.0"`},
		{`"check_source":"doctor:read"`, `"check_source":"doctor:another scope"`},
	} {
		t.Run(change.to, func(t *testing.T) {
			home := t.TempDir()
			if _, err := Refresh(home, Inputs{DoorsJSON: good}, doorNow); err != nil {
				t.Fatal(err)
			}
			now := now.Add(time.Minute)
			report := []byte(strings.Replace(string(delayed), change.from, change.to, 1))
			m, err := Refresh(home, Inputs{DoorsJSON: report, DoorsObservedAt: now}, now)
			if err != nil {
				t.Fatal(err)
			}
			if row := m.Doors[0]; row.Status != StatusFail || row.LastCheckAt != "2026-10-21T10:00:01Z" {
				t.Fatalf("different build or scope was overwritten by a prior check: %+v", row)
			}
		})
	}
}

func TestScheduledDoorReportKeepsCurrentRecipeWithDelayedCheck(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")
	path := filepath.Join(home, "scheduled.json")
	now := doorNow.Truncate(time.Second)
	doors := make([]Door, 38)
	for i := range doors {
		doors[i] = Door{Name: fmt.Sprintf("tool-%02d", i), Status: StatusListed}
	}
	check := now.Add(-time.Hour)
	doors[0] = Door{Name: "fixture", Status: StatusPass, Version: "2", Detail: "read succeeded",
		LastCheckAt: check.Format(time.RFC3339Nano), CheckSource: "saved-read", Use: "retired-command"}
	publish := func(at time.Time) DoorMap {
		t.Helper()
		data, err := json.Marshal(doors)
		if err != nil {
			t.Fatal(err)
		}
		dmWriteFile(t, path, string(data))
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		m, err := refreshFromEnvironment(home, doorsFlags{doctorJSON: path}, at)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	publish(now)
	doors[0].Status, doors[0].Detail = StatusFail, "older failure"
	doors[0].LastCheckAt = check.Add(-time.Second).Format(time.RFC3339Nano)
	doors[0].Use, doors[0].Jobs = "current-command", []string{"read"}
	m := publish(now.Add(time.Second))
	if row := m.Doors[0]; row.Status != StatusPass || row.Detail != "read succeeded" ||
		row.Use != "current-command" || len(row.Jobs) != 1 || len(m.Doors) != 38 {
		t.Fatalf("scheduled inventory and latest check: %+v", row)
	}
	if got := FormatDoorMap(m, now.Add(time.Second)); !strings.Contains(got, "use: current-command") {
		t.Fatal("full map omitted the current recipe")
	}
}

func TestLateDoorReportKeepsNewestValidProofForSurvivingDoor(t *testing.T) {
	home := t.TempDir()
	at := doorNow.Truncate(time.Second)
	input := func(version, proof string, observedAt, provedAt time.Time) Inputs {
		report := fmt.Sprintf(`[{"door":"worker","status":"PASS","version":%q,"proof_version":%q,"last_proof_at":%q,"proof_source":%q}]`, version, version, provedAt.Format(time.RFC3339Nano), proof)
		return Inputs{DoorsJSON: []byte(report), DoorsObservedAt: observedAt}
	}
	current := input("current", "receipt:first", at, at.Add(-3*time.Second))
	late := input("prior", "receipt:latest", at.Add(-time.Second), at.Add(-2*time.Second))
	future := input("invalid", "receipt:future", at.Add(-4*time.Second), at.Add(-time.Second))
	var m DoorMap
	for _, report := range []Inputs{current, late, future, late} {
		var err error
		m, err = Refresh(home, report, at.Add(time.Second))
		if err != nil {
			t.Fatal(err)
		}
	}
	if d := m.Doors[0]; d.Version != "current" || d.ProofVersion != "prior" || d.ProofSource != "receipt:latest" || m.DoorsObservedAt != at.Format(time.RFC3339Nano) {
		t.Fatalf("a late report lost the last valid proof or replaced the latest door observation: %+v at %s", d, m.DoorsObservedAt)
	}
}

func TestScheduledRefreshAndDelayedReportKeepInventoryAndIndependentProof(t *testing.T) {
	at := doorNow.Truncate(time.Second)
	oldProof := at.Add(-8 * time.Second).Format(time.RFC3339Nano)
	failAt := at.Add(-6 * time.Second).Format(time.RFC3339Nano)
	contradictoryProof := at.Add(-5 * time.Second).Format(time.RFC3339Nano)
	newProof := at.Add(-4 * time.Second).Format(time.RFC3339Nano)
	prefix := strings.Repeat("identical-prefix-", 4)
	installed, prior := prefix+"installed", prefix+"prior"
	scheduled := fmt.Sprintf(`[
		{"door":"worker","status":"PASS","use":"current-command","version":%q,"last_proof_at":%q,"proof_version":%q,"proof_source":"receipt:old"},
		{"door":"failed","status":"FAIL","version":"2","last_check_at":%q,"check_source":"doctor:failure","last_proof_at":%q,"proof_version":"2","proof_source":"receipt:contradiction"},
		{"door":"added","status":"LISTED","version":"3","jobs":["image"]}
	]`, installed, oldProof, installed, failAt, failAt)
	delayed := fmt.Sprintf(`[
		{"door":"worker","status":"PASS","use":"retired-command","version":%q,"last_proof_at":%q,"proof_version":%q,"proof_source":"receipt:new"},
		{"door":"failed","status":"PASS","version":"2","last_proof_at":%q,"proof_version":"2","proof_source":"receipt:other-report"},
		{"door":"removed","status":"LISTED"}
	]`, prior, newProof, prior, contradictoryProof)
	for _, order := range []string{"delayed-first", "scheduled-first", "overlapping"} {
		t.Run(order, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("PATH", "")
			writeReport := func(name, data string, stamp time.Time) string {
				t.Helper()
				path := filepath.Join(home, name+".json")
				dmWriteFile(t, path, data)
				if err := os.Chtimes(path, stamp, stamp); err != nil {
					t.Fatal(err)
				}
				return path
			}
			scheduledFile := writeReport("scheduled", scheduled, at)
			delayedFile := writeReport("delayed", delayed, at.Add(-3*time.Second))
			scheduledNow := at.Add(2 * time.Second)
			delayedNow := at.Add(time.Second)
			publish := func(path string, now time.Time) {
				t.Helper()
				if _, err := refreshFromEnvironment(home, doorsFlags{doctorJSON: path}, now); err != nil {
					t.Fatal(err)
				}
			}
			switch order {
			case "delayed-first":
				publish(delayedFile, delayedNow)
				publish(scheduledFile, scheduledNow)
			case "scheduled-first":
				publish(scheduledFile, scheduledNow)
				publish(delayedFile, delayedNow)
			case "overlapping":
				start := make(chan struct{})
				results := make(chan error, 2)
				for _, report := range []struct {
					file string
					now  time.Time
				}{{scheduledFile, scheduledNow}, {delayedFile, delayedNow}} {
					go func() {
						<-start
						_, err := refreshFromEnvironment(home, doorsFlags{doctorJSON: report.file}, report.now)
						results <- err
					}()
				}
				close(start)
				for range 2 {
					if err := <-results; err != nil {
						t.Fatal(err)
					}
				}
			}
			assertSnapshot := func(observed time.Time) {
				t.Helper()
				m, err := LoadDoorMap(home)
				if err != nil {
					t.Fatal(err)
				}
				if m.DoorsObservedAt != observed.Format(time.RFC3339Nano) || len(m.Doors) != 3 || m.Doors[2].Name != "added" || strings.Join(m.Doors[2].Jobs, ",") != "image" {
					t.Fatalf("latest scheduled inventory lost: %+v", m)
				}
				if d := m.Doors[0]; d.Version != installed || d.Use != "current-command" || d.ProofVersion != prior || d.LastProofAt != newProof || d.ProofSource != "receipt:new" {
					t.Errorf("scheduled version or delayed proof lost: %+v", d)
				}
				if d := m.Doors[1]; d.Status != StatusFail || d.LastCheckAt != failAt || d.CheckSource != "doctor:failure" || d.LastProofAt != "" || d.ProofVersion != "" || d.ProofSource != "" {
					t.Errorf("dated failure acquired a contradictory proof or lost its date: %+v", d)
				}
				served := ServeDoorMap(home, observed.Add(3*time.Second), 0)
				if !strings.Contains(served, "on a different build") || !strings.Contains(served, "FAIL failed [2, checked ") {
					t.Errorf("served map omitted the build distinction or dated failure:\n%s", served)
				}
			}
			assertSnapshot(at)
			nextObserved := at.Add(3 * time.Second)
			scheduledFile = writeReport("scheduled", scheduled, nextObserved)
			publish(scheduledFile, nextObserved)
			assertSnapshot(nextObserved)
		})
	}
}

func TestScheduledFailureRejectsProofWhenItsLatestCheckWasDelayed(t *testing.T) {
	home := t.TempDir()
	at := doorNow.Truncate(time.Second)
	passAt := at.Add(-4 * time.Second).Format(time.RFC3339Nano)
	failAt := at.Add(-3 * time.Second).Format(time.RFC3339Nano)
	proofAt := at.Add(-2 * time.Second).Format(time.RFC3339Nano)
	scheduled := Inputs{DoorsObservedAt: at, DoorsJSON: []byte(fmt.Sprintf(`[
		{"door":"worker","status":"PASS","version":"2","use":"current-command","last_check_at":%q,"check_source":"doctor:read",
		 "last_proof_at":%q,"proof_version":"2","proof_source":"receipt:unconfirmed"}
	]`, passAt, proofAt))}
	delayed := Inputs{DoorsObservedAt: at.Add(-time.Second), DoorsJSON: []byte(fmt.Sprintf(`[
		{"door":"worker","status":"FAIL","version":"2","use":"retired-command","last_check_at":%q,"check_source":"doctor:read"}
	]`, failAt))}
	for i, report := range []Inputs{scheduled, delayed, scheduled} {
		m, err := Refresh(home, report, at.Add(time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			continue
		}
		if d := m.Doors[0]; d.Status != StatusFail || d.LastCheckAt != failAt || d.Use != "current-command" || d.LastProofAt != "" {
			t.Fatalf("latest failure or current command lost, or contradictory proof retained: %+v", d)
		}
	}
	m, err := LoadDoorMap(home)
	if err != nil {
		t.Fatal(err)
	}
	if d := m.Doors[0]; d.Status != StatusFail || d.LastCheckAt != failAt || d.LastProofAt != "" {
		t.Fatalf("scheduled refresh resurrected stale pass: %+v", d)
	}
}

func TestDoorMapKeepsProofFromDifferentBuildAfterFailure(t *testing.T) {
	at := doorNow.Truncate(time.Second)
	proof := func(when time.Time) Inputs {
		stamp := when.Format(time.RFC3339Nano)
		report := fmt.Sprintf(`[{"door":"worker","status":"PASS","version":"build-a",
			"last_proof_at":%q,"proof_version":"build-a","proof_source":"receipt:a"}]`, stamp)
		return Inputs{DoorsObservedAt: when.Add(time.Second), DoorsJSON: []byte(report)}
	}
	oldProof := proof(at.Add(-10 * time.Second))
	newProofAt := at.Add(-2 * time.Second)
	newProof := proof(newProofAt)
	failedAt := at.Add(-5 * time.Second).Format(time.RFC3339Nano)
	failed := Inputs{DoorsObservedAt: at, DoorsJSON: []byte(fmt.Sprintf(`[
		{"door":"worker","status":"FAIL","version":"build-b","last_check_at":%q,"check_source":"doctor:read"}
	]`, failedAt))}
	for i, reports := range [][]Inputs{{oldProof, newProof, failed}, {failed, newProof, oldProof}, {newProof, failed, oldProof}} {
		home := t.TempDir()
		for _, report := range reports {
			if _, err := Refresh(home, report, at.Add(time.Second)); err != nil {
				t.Fatal(err)
			}
		}
		m, err := LoadDoorMap(home)
		if err != nil {
			t.Fatal(err)
		}
		d := m.Doors[0]
		if d.Version != "build-b" || d.Status != StatusFail || d.LastCheckAt != failedAt ||
			d.ProofVersion != "build-a" || d.LastProofAt != newProofAt.Format(time.RFC3339Nano) {
			t.Errorf("arrival order %d lost a different build's proof: %+v", i, d)
		}
	}
}

func TestCopiedDoorReportCannotReplaceStampedInventory(t *testing.T) {
	at := doorNow.Truncate(time.Second)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")
	publish := func(name, data string, stamp time.Time) (DoorMap, error) {
		t.Helper()
		path := filepath.Join(home, name)
		dmWriteFile(t, path, data)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		return refreshFromEnvironment(home, doorsFlags{doctorJSON: path}, stamp.Add(time.Second))
	}
	fresh := fmt.Sprintf(`[
		{"door":"worker","status":"PASS","use":"new-recipe","version":"2","report_observed_at":%q},
		{"door":"extra","status":"LISTED","version":"3"}
	]`, at.Format(time.RFC3339Nano))
	older := at.Add(-time.Second).Format(time.RFC3339Nano)
	copied := fmt.Sprintf(`[{"door":"worker","status":"PASS","use":"retired-recipe","version":"1","report_observed_at":%q}]`, older)
	if _, err := publish("current", fresh, at); err != nil {
		t.Fatal(err)
	}
	cases := []string{
		copied,
		`[{"door":"worker","status":"PASS","use":"legacy-recipe","version":"0"}]`,
	}
	for i, data := range cases {
		m, err := publish(fmt.Sprintf("copy-%d", i), data, at.Add(time.Duration(i+3)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if m.DoorsObservedAt != at.Format(time.RFC3339Nano) || len(m.Doors) != 2 || m.Doors[0].Use != "new-recipe" {
			t.Errorf("case %d used file copy time as inventory time: %+v", i, m)
		}
	}
	if _, err := publish("invalid", strings.Replace(fresh, at.Format(time.RFC3339Nano), "invalid", 1), at); err == nil {
		t.Fatal("invalid embedded observation fell back to the file date")
	}
	later := at.Add(8 * time.Second)
	next := strings.Replace(fresh, at.Format(time.RFC3339Nano), later.Format(time.RFC3339Nano), 1)
	next = strings.Replace(next, "new-recipe", "next-recipe", 1)
	m, err := publish("next", next, later)
	if err != nil || len(m.Doors) != 2 || m.Doors[0].Use != "next-recipe" {
		t.Fatalf("a real later scheduled report did not advance: %+v, %v", m, err)
	}
}

func TestDoorMapDoesNotRenderRecipeForAnotherCheckStatus(t *testing.T) {
	home := t.TempDir()
	at := doorNow.Truncate(time.Second)
	first := []byte(`[{"door":"worker","status":"PASS","version":"2","use":"worker-run <sha>",
		"last_check_at":"2026-10-21T10:00:02Z","check_source":"doctor:worker"}]`)
	second := []byte(`[{"door":"worker","status":"FAIL","version":"2","use":"run heavy tests locally",
		"use_status":"FAIL","last_check_at":"2026-10-21T10:00:01Z","check_source":"doctor:worker"}]`)
	if _, err := Refresh(home, Inputs{DoorsJSON: first}, at); err != nil {
		t.Fatal(err)
	}
	m, err := Refresh(home, Inputs{DoorsJSON: second}, at.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if m.Doors[0].Status != StatusPass || m.Doors[0].Use != "run heavy tests locally" {
		t.Fatalf("current recipe or latest check lost: %+v", m.Doors[0])
	}
	for _, got := range []string{FormatDoorMap(m, at), RenderDoorMap(m, at, at), strings.Join(shortPassLines(m.Doors, 90), "\n")} {
		if strings.Contains(got, "run heavy tests locally") {
			t.Errorf("PASS displayed a failure-only recipe: %s", got)
		}
	}
}
