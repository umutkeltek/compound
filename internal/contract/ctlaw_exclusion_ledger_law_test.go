package contract

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"compound/internal/envelope"
	"compound/internal/mem"
)

func TestLaw_ExclusionLedger_MemoryExclusionsAccountedWithoutLeakingOwners(t *testing.T) {
	c := ctlawStart(t)
	home, cwd := c.dir(), c.dir()
	t.Setenv("COMPOUND_HOME", home)
	store, err := mem.Open(home)
	if err != nil {
		c.fail("open memory: %v", err)
	}
	const limit = 5
	const count = 7
	type ctlawTopic struct {
		Slug string `json:"slug"`
	}
	topics := make([]ctlawTopic, 0, count)
	claims := make([]mem.Candidate, 0, count)
	for i := range count {
		topic := fmt.Sprintf("topic:fixture-%d", i)
		topics = append(topics, ctlawTopic{Slug: topic})
		claim := productFenceCandidate("inventory", fmt.Sprintf("fact_%d", i), "inventory observation", "architecture", "architecture", "")
		claim.TopicRefs = []string{topic}
		claim.Visibility = "contextual"
		claims = append(claims, claim)
	}
	raw, err := json.Marshal(map[string]any{"schema_version": "compound.memory_topics.v0.1", "topics": topics})
	if err != nil {
		c.fail("encode fixture topics: %v", err)
	}
	if _, err := store.ImportTopics(raw, fixedNow); err != nil {
		c.fail("import fixture topics: %v", err)
	}
	promoteProductFenceCandidates(t, store, claims)
	view, err := store.CurrentView()
	if err != nil || len(view.Claims()) != count {
		c.fail("get memory fixture: %v", err)
	}
	rows := view.Claims()

	in := Input{Harness: "codex", Cwd: cwd, Task: "inspect inventory", RepoKind: "control-plane", Topic: "topic:scope"}
	policy := DefaultPolicy()
	baseContract, basePack := Compile(in, policy, fixedNow), Pack(in, policy, fixedNow)
	for step := 0; step < c.cases(24); step++ {
		omitted := step % (count + 1)
		order := c.rng.Perm(count)
		ranks := map[string]float64{}
		deps := &runtimeMemoryDependencies{TopicSet: map[string]bool{}}
		wantRefs := map[string]bool{}
		for rank, index := range order {
			row := rows[index]
			ranks[row.ID] = float64(count-rank) + 2
			if rank >= omitted {
				deps.TopicSet[row.TopicRefs[0]] = true
			} else if rank < limit {
				wantRefs["claim://"+row.ID] = true
			}
		}
		included, excluded, err := loadMemoryRefsFromView(in, policy.Memory[in.RepoKind], ranks, view, deps)
		if err != nil || len(included) != min(count-omitted, limit) {
			c.fail("step %d: included %d, want %d: %v", step, len(included), min(count-omitted, limit), err)
		}
		itemized, overflow, overflowRows := 0, 0, 0
		for _, row := range excluded {
			if row.Ref == "exclusion-overflow://memory" {
				overflowRows++
				fields := strings.Fields(row.Reason)
				if len(fields) == 0 {
					c.fail("step %d: overflow marker has no reason", step)
				}
				overflow, err = strconv.Atoi(fields[0])
				if err != nil {
					c.fail("step %d: missing overflow count in %q", step, row.Reason)
				}
				continue
			}
			if !wantRefs[row.Ref] || !strings.Contains(row.Reason, "topic:scope") {
				c.fail("step %d: unexpected exclusion %+v, want one of %v", step, row, wantRefs)
			}
			delete(wantRefs, row.Ref)
			itemized++
		}
		wantOverflowRows := 0
		if omitted > limit {
			wantOverflowRows = 1
		}
		if len(wantRefs) != 0 || itemized != min(omitted, limit) || overflowRows != wantOverflowRows || itemized+overflow != omitted {
			c.fail("step %d: omitted=%d, itemized=%d, overflow=%d in %d rows; missing refs=%v", step, omitted, itemized, overflow, overflowRows, wantRefs)
		}

		productMarker := envelope.ExcludedRef{Ref: "memory://product-associated-context-omitted", Reason: "foreign-owner detail"}
		scopeMarker := envelope.ExcludedRef{Ref: ambientScopeExclusionRef, Reason: "unrelated-repo detail"}
		decisionRow := envelope.ExcludedRef{Ref: fmt.Sprintf("decision://fixture-%d", step), Reason: "superseded fixture decision"}
		positionRow := envelope.ExcludedRef{Ref: fmt.Sprintf("position://fixture::slot-%d", step), Reason: topicScopeExclusionReason(in.Topic)}
		snapshot := runtimeSnapshot{
			excludedDecisions:    []envelope.ExcludedRef{productMarker, decisionRow, scopeMarker},
			excludedMemoryRefs:   append(slices.Clone(excluded), productMarker),
			excludedPositionRefs: []envelope.ExcludedRef{scopeMarker, positionRow},
		}
		ledger := append(slices.Clone(excluded), decisionRow, positionRow)
		compiled := projectRuntimeContract(baseContract, snapshot)
		pack := projectRuntimePack(basePack, in, snapshot)
		for _, served := range [][]envelope.ExcludedRef{compiled.Excluded, pack.Excluded} {
			productCount, scopeCount := 0, 0
			for _, row := range served {
				if strings.Contains(row.Reason, "-owner detail") || strings.Contains(row.Reason, "-repo detail") {
					c.fail("step %d: served exclusion exposed hidden ownership: %+v", step, row)
				}
				switch row.Ref {
				case productMarker.Ref:
					productCount++
				case scopeMarker.Ref:
					scopeCount++
				}
			}
			if productCount != 1 || scopeCount != 1 {
				c.fail("step %d: served %d product markers and %d scope markers, want one each", step, productCount, scopeCount)
			}
			for _, want := range ledger {
				if !slices.Contains(served, want) {
					c.fail("step %d: publishing dropped ledger entry %+v", step, want)
				}
			}
		}
	}
}
