package capgraph

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"compound/internal/envelope"
)

func usageRowsHeader(id, created, sessionID, packID, lane string) envelope.Header {
	return envelope.Header{
		SchemaVersion: envelope.SVHookEvent,
		ID:            id,
		CreatedAt:     created,
		Producer:      envelope.Producer{Kind: "hook", Name: "compound", LaneID: lane},
		IDs:           envelope.IDs{WorkID: "work_0123456789ab", SessionID: sessionID, ContextPackID: packID},
		Authority:     envelope.Authority{SourceClass: "runtime", Status: "current"},
		Privacy:       "private",
		Risk:          "tier0",
		EvidenceRefs:  []string{},
		Uncertainty:   envelope.Uncertainty{Level: "known"},
	}
}

func TestBuildCapabilityUsageCountsEventsThatContributeNoRows(t *testing.T) {
	home := t.TempDir()
	const (
		skillRef = "capability://skill:diagnosing-bugs"
		toolRef  = "capability://tool:headroom.headroom-retrieve"
		packID   = "ctx_rows_pack"
	)
	writeContextPack(t, home, packID, nil)
	addUsagePackOffers(t, home, packID, []envelope.CapabilityOffer{
		{Ref: skillRef, Kind: "skill", Name: "diagnosing-bugs", Score: 1, Why: "matched   flaky\tregression"},
		{Ref: toolRef, Kind: "tool", Name: "headroom.headroom_retrieve", Score: 1, Why: "matched large context"},
	})
	addUsageGraphNode(t, home, Node{ID: "tool:headroom.headroom-retrieve", Kind: "tool", Name: "headroom.headroom_retrieve"})
	created := t0.Format(time.RFC3339)
	for i := 0; i < 5; i++ {
		writeUsageHookEvent(t, home, envelope.HookEvent{
			Header:  usageRowsHeader(fmt.Sprintf("hook_rows_plain_%d", i), created, "sess_rows", "", ""),
			Harness: "codex", HookName: "PreToolUse", SideEffects: []string{"Read", "compound://events/x"}, Status: "ok",
		})
	}
	writeUsageHookEvent(t, home, envelope.HookEvent{
		Header:  usageRowsHeader("hook_rows_unknown_mcp", created, "sess_rows", "", ""),
		Harness: "codex", HookName: "PostToolUse", SideEffects: []string{"mcp__nobody__nothing"}, Status: "ok",
	})
	writeFile(t, filepath.Join(home, "events", "hook_rows_torn.json"), `{"schema_version":"`+envelope.SVHookEvent+`","id":"hook_rows_torn"`)
	writeFile(t, filepath.Join(home, "events", "hook_rows_badtype.json"), `{"schema_version":"`+envelope.SVHookEvent+`","id":"hook_rows_badtype","duration_ms":"slow"}`)
	writeUsageHookEvent(t, home, envelope.HookEvent{
		Header:  usageRowsHeader("hook_rows_z_offer", created, "sess_rows", packID, "lane_from_producer"),
		Harness: "claude_code", HookName: "SessionStart", SideEffects: []string{}, Status: "ok",
	})
	writeUsageHookEvent(t, home, envelope.HookEvent{
		Header:  usageRowsHeader("hook_rows_a_offer_again", created, "sess_rows", packID, ""),
		Harness: "claude_code", HookName: "UserPromptSubmit", SideEffects: []string{}, Status: "ok",
	})
	writeUsageHookEvent(t, home, envelope.HookEvent{
		Header:  usageRowsHeader("hook_rows_b_use", created, "sess_rows", "", "lane_from_producer"),
		Harness: "claude_code", HookName: "PostToolUse", SideEffects: []string{"Skill"}, Status: "ok",
		CapabilityUse: &envelope.CapabilityUse{Ref: skillRef, Skill: "diagnosing-bugs", Outcome: "used"},
	})
	writeUsageHookEvent(t, home, envelope.HookEvent{
		Header:  usageRowsHeader("hook_rows_c_tool", created, "sess_rows", "", ""),
		Harness: "codex", HookName: "PostToolUse",
		SideEffects: []string{"mcp__headroom__headroom_retrieve", "mcp__headroom__headroom_retrieve"}, Status: "ok",
	})

	proj, err := BuildCapabilityUsage(home, UsageBuildOptions{GeneratedAt: t0.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if proj.HookEventsScanned != 10 || proj.HookEventsInWindow != 10 {
		t.Fatalf("hook scan counts = %d/%d, want 10/10", proj.HookEventsScanned, proj.HookEventsInWindow)
	}
	type row struct{ id, ref, lane, trigger, outcome, pack string }
	var got []row
	for _, ev := range proj.Events {
		got = append(got, row{ev.EventID, ev.Ref, ev.Lane, ev.Trigger, ev.Outcome, ev.ContextPackID})
	}
	want := []row{
		{"hook_rows_a_offer_again", skillRef, "claude_code", "matched flaky regression", "offered", packID},
		{"hook_rows_a_offer_again", toolRef, "claude_code", "matched large context", "offered", packID},
		{"hook_rows_b_use", skillRef, "lane_from_producer", "matched flaky regression", "used", ""},
		{"hook_rows_c_tool", toolRef, "codex", "", "used", ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("usage events =\n%+v\nwant\n%+v", got, want)
	}
	skill := findCap(proj, skillRef)
	if skill == nil || skill.OfferedCount != 1 || skill.FiredCount != 1 || !reflect.DeepEqual(skill.SourceEvents, []string{"hook_rows_b_use"}) {
		t.Fatalf("skill usage = %+v", skill)
	}
	tool := findCap(proj, toolRef)
	if tool == nil || tool.FiredCount != 1 || tool.LastFired != created {
		t.Fatalf("tool usage = %+v", tool)
	}
	if proj.ContextPacksScanned != 1 {
		t.Fatalf("context packs scanned = %d, want 1", proj.ContextPacksScanned)
	}
}

func TestBuildCapabilityUsageKeepsStatedUseLaneAndCreatedOrder(t *testing.T) {
	home := t.TempDir()
	const (
		skillRef = "capability://skill:diagnosing-bugs"
		packID   = "ctx_rows_order_pack"
	)
	writeContextPack(t, home, packID, nil)
	addUsagePackOffers(t, home, packID, []envelope.CapabilityOffer{
		{Ref: skillRef, Kind: "skill", Name: "diagnosing-bugs", Score: 1, Why: "matched order"},
	})
	writeUsageHookEvent(t, home, envelope.HookEvent{
		Header:  usageRowsHeader("hook_order_a_late", t0.Add(2*time.Minute).Format(time.RFC3339), "sess_order", packID, ""),
		Harness: "claude_code", HookName: "UserPromptSubmit", SideEffects: []string{}, Status: "ok",
	})
	writeUsageHookEvent(t, home, envelope.HookEvent{
		Header:  usageRowsHeader("hook_order_z_early", t0.Add(time.Minute).Format(time.RFC3339), "sess_order", packID, ""),
		Harness: "claude_code", HookName: "SessionStart", SideEffects: []string{}, Status: "ok",
	})
	writeUsageHookEvent(t, home, envelope.HookEvent{
		Header:  usageRowsHeader("hook_order_m_use", t0.Add(3*time.Minute).Format(time.RFC3339), "sess_order", "", "producer_lane"),
		Harness: "claude_code", HookName: "PostToolUse", SideEffects: []string{"Skill"}, Status: "ok",
		CapabilityUse: &envelope.CapabilityUse{Ref: skillRef, Skill: "diagnosing-bugs", Outcome: "used", Lane: "stated_lane"},
	})

	proj, err := BuildCapabilityUsage(home, UsageBuildOptions{GeneratedAt: t0.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	type row struct{ id, lane, outcome string }
	var got []row
	for _, ev := range proj.Events {
		got = append(got, row{ev.EventID, ev.Lane, ev.Outcome})
	}
	want := []row{
		{"hook_order_z_early", "claude_code", "offered"},
		{"hook_order_m_use", "stated_lane", "used"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("usage events =\n%+v\nwant\n%+v", got, want)
	}
}

func BenchmarkBuildCapabilityUsageMostlyPlainHookEvents(b *testing.B) {
	home := b.TempDir()
	const packID = "ctx_bench_pack"
	writeContextPack(b, home, packID, nil)
	addUsagePackOffers(b, home, packID, []envelope.CapabilityOffer{
		{Ref: "capability://skill:diagnosing-bugs", Kind: "skill", Name: "diagnosing-bugs", Score: 1, Why: "bench"},
	})
	for i := 0; i < 3000; i++ {
		pack := ""
		if i%50 == 0 {
			pack = packID
		}
		ev := envelope.HookEvent{
			Header:  usageRowsHeader(fmt.Sprintf("hook_bench_%05d", i), t0.Add(time.Duration(i)*time.Second).Format(time.RFC3339), "sess_bench", pack, ""),
			Harness: "claude_code", HookName: "PreToolUse", SideEffects: []string{"Read"}, Status: "ok",
		}
		body, err := json.Marshal(ev)
		if err != nil {
			b.Fatal(err)
		}
		writeFile(b, filepath.Join(home, "events", ev.ID+".json"), string(body))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		proj, err := BuildCapabilityUsage(home, UsageBuildOptions{GeneratedAt: t0})
		if err != nil || proj.HookEventsScanned != 3000 {
			b.Fatalf("build = %d, %v", proj.HookEventsScanned, err)
		}
	}
}
