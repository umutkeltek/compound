package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var importLaunchSentinelCommands = []string{"npx", "node", "uvx", "bun", "mcporter", "codex", "claude", "opencode", "hermes", "dream", "python3"}

type importHostSentinel struct {
	hostHome string
	marker   string
	watched  []string
	before   map[string]string
}

func armImportHostSentinel(t *testing.T, watched ...string) importHostSentinel {
	t.Helper()
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	hostHome := filepath.Join(root, "home")
	marker := filepath.Join(root, "launched.log")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range importLaunchSentinelCommands {
		script := "#!/bin/sh\nprintf '%s\\n' \"$0 $*\" >> '" + marker + "'\nexit 1\n"
		if err := os.WriteFile(filepath.Join(binDir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for rel, body := range map[string]string{
		".claude/settings.json":               `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"compound hook session-start"}]}]}}` + "\n",
		".claude/CLAUDE.md":                   "# fixture claude entrypoint\n",
		".claude.json":                        `{"mcpServers":{"context7":{"command":"npx","args":["-y","@upstash/context7-mcp"]}}}` + "\n",
		".codex/config.toml":                  "[mcp_servers.context7]\ncommand = \"npx\"\nargs = [\"-y\", \"@upstash/context7-mcp\"]\n",
		".codex/AGENTS.md":                    "# fixture codex entrypoint\n",
		".codex/hooks.json":                   `{"hooks":[]}` + "\n",
		".mcp.json":                           `{"mcpServers":{}}` + "\n",
		".cursor/mcp.json":                    `{"mcpServers":{}}` + "\n",
		".hermes/hermes-agent/AGENTS.md":      "# fixture hermes entrypoint\n",
		".mcporter/mcporter.json":             `{"mcpServers":{"cloudflare-api":{"url":"https://mcp.example.invalid/mcp"}}}` + "\n",
		"fixture-os/LIVE_START.md":            "# fixture live start\n",
		"fixture-os/spine/steering.config.ts": "export default {}\n",
	} {
		path := filepath.Join(hostHome, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", hostHome)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	s := importHostSentinel{hostHome: hostHome, marker: marker, watched: append([]string{hostHome}, watched...)}
	s.before = s.snapshot(t)
	return s
}

func (s importHostSentinel) snapshot(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range s.watched {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[path] = string(data)
			return nil
		})
		if err != nil {
			t.Fatalf("snapshot %s: %v", root, err)
		}
	}
	return out
}

func (s importHostSentinel) problems(t *testing.T) []string {
	t.Helper()
	var out []string
	if data, err := os.ReadFile(s.marker); err == nil {
		out = append(out, "launched external commands: "+strings.TrimSpace(string(data)))
	}
	after := s.snapshot(t)
	for path, data := range s.before {
		if got, ok := after[path]; !ok || got != data {
			out = append(out, "changed or removed host file "+path)
		}
	}
	for path := range after {
		if _, ok := s.before[path]; !ok {
			out = append(out, "created host file "+path)
		}
	}
	return out
}

func (s importHostSentinel) assertUntouched(t *testing.T) {
	t.Helper()
	if problems := s.problems(t); len(problems) != 0 {
		t.Fatalf("import touched the host: %v", problems)
	}
}

func TestImportHostSentinelDetectsLaunchAndConfigWrite(t *testing.T) {
	s := armImportHostSentinel(t)
	if problems := s.problems(t); len(problems) != 0 {
		t.Fatalf("fresh sentinel reports problems: %v", problems)
	}
	_ = exec.Command("npx", "-y", "@upstash/context7-mcp").Run()
	if err := os.WriteFile(filepath.Join(s.hostHome, ".codex", "config.toml"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.hostHome, ".claude", "new-hook.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	problems := strings.Join(s.problems(t), "\n")
	for _, want := range []string{"launched external commands", "changed or removed host file", "created host file"} {
		if !strings.Contains(problems, want) {
			t.Fatalf("sentinel missed %q:\n%s", want, problems)
		}
	}
}

func TestCapabilityImportMCPorterCatalogLaunchesNothingAndLeavesConfig(t *testing.T) {
	homePath := initializedTestHome(t)
	t.Setenv("COMPOUND_HOME", homePath)
	s := armImportHostSentinel(t, filepath.Join("..", "..", "fixtures", "tooltopology"))
	out := captureStdout(t, func() {
		cmdCapability([]string{"import-topology", "--mcporter-json", filepath.Join("..", "..", "fixtures", "tooltopology", "mcporter-list.json")})
	})
	if !strings.Contains(out, "- node: tool:context7.get-library-docs") || !strings.Contains(out, "- source_no_promote:") {
		t.Fatalf("mcporter import did not run:\n%s", out)
	}
	s.assertUntouched(t)
}

func TestCapabilityImportPluginBoardLaunchesNothingAndLeavesConfig(t *testing.T) {
	homePath := initializedTestHome(t)
	t.Setenv("COMPOUND_HOME", homePath)
	s := armImportHostSentinel(t)
	out := captureStdout(t, func() {
		cmdCapability([]string{"import-skills", "--os-plugin-board-json", filepath.Join("..", "..", "fixtures", "skills", "os-plugin-board.json")})
	})
	if !strings.Contains(out, "- node: adapter:plugin:browser-openai-bundled") {
		t.Fatalf("plugin board import did not run:\n%s", out)
	}
	s.assertUntouched(t)
	surfaceOut := captureStdout(t, func() {
		cmdCapability([]string{"surface", "browser"})
	})
	if strings.Contains(surfaceOut, "adapter:plugin:") {
		t.Fatalf("plugin adapter surfaced as an offer:\n%s", surfaceOut)
	}
}

func TestHarnessObserveOSEntrypointsLaunchesNothingAndLeavesHarnessConfig(t *testing.T) {
	homePath := initializedTestHome(t)
	t.Setenv("COMPOUND_HOME", homePath)
	s := armImportHostSentinel(t)
	out := captureStdout(t, func() {
		cmdHarness([]string{"observe", "--os-entrypoints", filepath.Join("..", "..", "fixtures", "harness", "os-harness-entrypoints.yaml")})
	})
	if !strings.Contains(out, "- verdict: capability_evidence_only_not_authority") {
		t.Fatalf("OS entrypoints observe did not run:\n%s", out)
	}
	s.assertUntouched(t)
}

func TestDistillerImportConversationMiningLeavesDreamIdle(t *testing.T) {
	homePath := initializedTestHome(t)
	t.Setenv("COMPOUND_HOME", homePath)
	dir := t.TempDir()
	dreamPack := filepath.Join(dir, "dream-pack")
	if err := os.MkdirAll(dreamPack, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dreamPack, "pack-001.md"), []byte("# dream pack row\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reportPath := filepath.Join(dir, "agent-conversation-mining-report-latest.json")
	tagsPath := filepath.Join(dir, "agent-conversation-mined-tags-latest.jsonl")
	if err := os.WriteFile(tagsPath, []byte(`{"accept_for_dream":true,"importance":10,"knowledge_type":"operational","quality_score":10,"tags":["architecture"],"decision_reasons":["accepted"],"summary":"system discussion","model_provider":"deterministic","model_name":"rules-v1","candidate":{"source":"codex","raw_path":"raw/session.jsonl","clean_path":"clean/session.md","clean_status":"mapped","stable":true,"importance":19,"quality_score":10,"knowledge_type":"operational","dream_candidate":true,"reasons":["architecture"],"retained_ratio":0.02,"excerpt":"<<ref>>"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report := map[string]any{"ok": true, "updated_at": "2026-06-20T17:19:19Z", "queue": "queue.jsonl", "processed": 1, "accepted": 1, "providers": map[string]int{"deterministic": 1}, "out": tagsPath, "report": reportPath, "dream_pack": dreamPack, "dream_pack_files": 1, "note": "Prepared Dream pack only."}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(reportPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	s := armImportHostSentinel(t, dir)
	out := captureStdout(t, func() {
		cmdDistiller([]string{"import-conversation-mining", reportPath})
	})
	if !strings.Contains(out, "- dream_execution: gated") || !strings.Contains(out, "- source_no_promote:") {
		t.Fatalf("conversation mining import did not run:\n%s", out)
	}
	s.assertUntouched(t)
	if _, err := os.Stat(filepath.Join(homePath, "ledger", "claims.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("conversation mining import must not promote claims, stat err=%v", err)
	}
}

func TestDistillerImportConversationCoverageStoresNoRowsAndLeavesDreamIdle(t *testing.T) {
	homePath := initializedTestHome(t)
	t.Setenv("COMPOUND_HOME", homePath)
	const rowMarker = "zz-distinct-coverage-row-7f3a"
	dir := t.TempDir()
	reportPath := filepath.Join(dir, "agent-conversation-coverage-latest.json")
	if err := os.WriteFile(reportPath, []byte(`{
		"ok": true,
		"updated_at": "2026-06-20T15:13:24Z",
		"sources": {"claude": {"raw_files": 10, "mapped_clean": 8, "unmapped_raw": 2, "stable": 10, "avg_retained_ratio": 0.08, "dream_candidates": 1, "missing_embeddings": 0}},
		"total_rows": 10,
		"top_tags": [{"source":"claude","raw_basename":"`+rowMarker+`.jsonl","clean_status":"mapped","importance":19,"quality_score":10,"knowledge_type":"operational","dream_candidate":true,"reasons":["architecture"]}]
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := armImportHostSentinel(t, dir)
	out := captureStdout(t, func() {
		cmdDistiller([]string{"import-conversation-coverage", reportPath})
	})
	if !strings.Contains(out, "- row_import: no") || !strings.Contains(out, "- source_no_promote:") {
		t.Fatalf("conversation coverage import did not run:\n%s", out)
	}
	s.assertUntouched(t)
	err := filepath.WalkDir(homePath, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), rowMarker) {
			t.Fatalf("coverage import stored a conversation row in %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDecisionsImportSourceAndPolicyDirRecordSourceAuthority(t *testing.T) {
	homePath := t.TempDir()
	t.Setenv("COMPOUND_HOME", homePath)
	sourcePath := filepath.Join(t.TempDir(), "2026-06-30-note.md")
	if err := os.WriteFile(sourcePath, []byte(`---
title: Single note decision
status: accepted
falsifier: The note no longer protects the behavior.
review_trigger: Re-check when behavior changes.
---
# Single note decision

## Decision
Record generic source decisions in Compound.
`), 0o644); err != nil {
		t.Fatal(err)
	}
	policyDir := t.TempDir()
	policyPath := filepath.Join(policyDir, "decisions", "DEC-0001.md")
	if err := os.MkdirAll(filepath.Dir(policyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(policyPath, []byte(`---
id: DEC-0001
title: Use spine memory for decisions
status: accepted
domains: [architecture]
falsifier: Decision imports cannot preserve review triggers.
review_trigger: Re-check when decisions become a first-class ledger.
owner: compound
scope: public-core
---

# Use spine memory for decisions
`), 0o644); err != nil {
		t.Fatal(err)
	}
	importOut := captureStdout(t, func() {
		cmdDecisions([]string{"import", "--source", sourcePath, "--source-kind", "note", "--policy-dir", policyDir})
	})
	if !strings.Contains(importOut, "processed 2 decision sources") ||
		!strings.Contains(importOut, "- source note-") ||
		!strings.Contains(importOut, "- policy DEC-0001:") ||
		strings.Count(importOut, "- source_authority:") != 2 {
		t.Fatalf("import output =\n%s", importOut)
	}
	authorityJSON := captureStdout(t, func() {
		cmdDecisions([]string{"authority", "--source", sourcePath, "--source-kind", "note", "--policy-dir", policyDir, "--json"})
	})
	var report struct {
		Status   string `json:"status"`
		Eligible int    `json:"eligible"`
		Covered  int    `json:"covered"`
		Missing  int    `json:"missing"`
	}
	if err := json.Unmarshal([]byte(authorityJSON), &report); err != nil {
		t.Fatalf("parse authority JSON: %v\n%s", err, authorityJSON)
	}
	if report.Status != "ok" || report.Eligible != 2 || report.Covered != 2 || report.Missing != 0 {
		t.Fatalf("authority coverage = %+v\n%s", report, authorityJSON)
	}
}
