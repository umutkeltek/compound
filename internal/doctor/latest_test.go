package doctor

import (
	"maps"
	"testing"
	"time"
)

func TestLatestByAliasKeepsNewestPerAliasAndDropsUnjoinedKeys(t *testing.T) {
	base := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	byKey := map[string]time.Time{
		"ctr_claude_old": base.Add(-time.Hour),
		"ctr_claude_new": base.Add(-3 * time.Hour),
		"ctr_claude_mid": base.Add(-2 * time.Hour),
		"ctr_codex":      base.Add(-5 * time.Hour),
		"ctr_unknown":    base,
		"ctr_blank":      base,
		"":               base,
	}
	alias := map[string]string{
		"ctr_claude_old": "claude",
		"ctr_claude_new": "claude",
		"ctr_claude_mid": "claude",
		"ctr_codex":      "codex",
		"ctr_blank":      "",
		"ctr_unused":     "opencode",
	}
	want := map[string]time.Time{
		"claude": base.Add(-time.Hour),
		"codex":  base.Add(-5 * time.Hour),
	}
	if got := LatestByAlias(byKey, alias); !maps.Equal(got, want) {
		t.Fatalf("LatestByAlias = %v, want %v", got, want)
	}
	if got := LatestByAlias(nil, alias); len(got) != 0 || got == nil {
		t.Fatalf("LatestByAlias(nil) = %#v, want an empty non-nil map", got)
	}
}
