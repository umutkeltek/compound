package main

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"compound/internal/contract"
)

func TestFindingKnowledgeNoteReachesTheBriefThroughTheRealCommands(t *testing.T) {
	_, cwd := initBodyPackTestHome(t)
	recordOut := captureStdout(t, func() {
		cmdFinding([]string{"record", "--topic", "alpha post", "--body", "Got no installs from the launch thread.", "--produced-by", "agent:growth",
			"--kind", "result", "--outcome", "failed", "--certainty", "measured", "--facet", "channel=community:reddit:r/alpha", "--facet", "product=example-lantern",
			"--when", "2026-11-08", "--source", "https://forum.example/r/alpha/1", "--json"})
	})
	var ack map[string]any
	if err := json.Unmarshal([]byte(recordOut), &ack); err != nil {
		t.Fatalf("ack: %v\n%s", err, recordOut)
	}
	id, _ := ack["id"].(string)
	if ack["status"] != "recorded" || ack["schema"] != "compound.finding.record-ack.v1" || ack["related"] == nil || strings.Contains(recordOut, "no installs") {
		t.Fatalf("knowledge ack = %v", ack)
	}
	oldOut := captureStdout(t, func() {
		cmdFinding([]string{"record", "--topic", "old note", "--body", "an old finding about the launch thread", "--json"})
	})
	if strings.Contains(oldOut, "related") {
		t.Fatalf("an old finding's ack must stay exactly as before:\n%s", oldOut)
	}
	list := captureStdout(t, func() { cmdFinding([]string{"list"}) })
	lines := strings.Split(strings.TrimSpace(list), "\n")
	plain := regexp.MustCompile(`^find_[0-9a-f]{12}  \S+  (alpha post|old note)$`)
	if len(lines) != 2 || !plain.MatchString(lines[0]) || !plain.MatchString(lines[1]) {
		t.Fatalf("finding list without --knowledge must keep its format:\n%s", list)
	}
	known := captureStdout(t, func() { cmdFinding([]string{"list", "--knowledge"}) })
	if !strings.HasPrefix(known, "current    Tried and failed, 2026-11-08: ") || strings.Count(known, "\n") != 1 {
		t.Fatalf("finding list --knowledge:\n%s", known)
	}
	brief := captureStdout(t, func() {
		cmdOrient([]string{"--harness", "codex", "--cwd", cwd, "--task", "draft a thread for r/alpha", "--brief", "--facet", "product=example-quill"})
	})
	if len(brief) > contract.OrientBriefMaxBytes || !strings.Contains(brief, "What Compound knows for this work") || !strings.Contains(brief, "["+id+"] why: channel, words; from another product (example-lantern)") {
		t.Fatalf("brief must show the note:\n%s", brief)
	}
	if !strings.Contains(brief, "--facet product=example-quill") {
		t.Fatalf("the full-pack footer must keep the facet:\n%s", brief)
	}
	recall := captureStdout(t, func() {
		cmdFinding([]string{"recall", "--task", "draft a thread for r/alpha", "--facet", "product=example-quill"})
	})
	if !strings.Contains(recall, "task facets: product=example-quill, channel=community:reddit:r/alpha") || !strings.Contains(recall, "score ") || !strings.Contains(recall, "x kind 1.30") {
		t.Fatalf("finding recall must print the score parts:\n%s", recall)
	}
}

func TestMCPFindingRecordKnowledgeRefusalCarriesTheMessage(t *testing.T) {
	initBodyPackTestHome(t)
	raw := json.RawMessage(`{"topic":"idea","body":"bundle the apps","knowledge":{"kind":"idea"}}`)
	res, ok := mcpCallFindingRecord(raw).(mcpToolCallResult)
	if !ok || !res.IsError || len(res.Content) != 1 || !strings.Contains(res.Content[0].Text, `"code":"knowledge_refused"`) || !strings.Contains(res.Content[0].Text, "only for his own words") {
		t.Fatalf("refusal = %+v", res)
	}
	ok2 := json.RawMessage(`{"topic":"bundle","body":"bundle the apps","knowledge":{"kind":"suggestion","facets":{"offer":["bundle"]}}}`)
	res, _ = mcpCallFindingRecord(ok2).(mcpToolCallResult)
	if res.IsError || !strings.Contains(res.Content[0].Text, `"status":"recorded"`) {
		t.Fatalf("knowledge record over MCP = %+v", res)
	}
	unknown := json.RawMessage(`{"topic":"x","body":"y","knowledge":{"kind":"suggestion","colour":"red"}}`)
	if res, _ := mcpCallFindingRecord(unknown).(mcpToolCallResult); !res.IsError || !strings.Contains(res.Content[0].Text, "invalid_arguments") {
		t.Fatalf("an unknown knowledge field must be refused: %+v", res)
	}
	facets := json.RawMessage(`{"task":"draft a thread","facets":["no equals sign"]}`)
	if res, _ := mcpCallOrientRecall(facets).(mcpToolCallResult); !res.IsError || !strings.Contains(res.Content[0].Text, "invalid_facets") {
		t.Fatalf("a malformed facet must be refused: %+v", res)
	}
}
