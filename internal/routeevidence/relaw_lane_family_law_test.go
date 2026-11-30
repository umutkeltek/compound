package routeevidence

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

var relawFamilyUsed = map[string]float64{"codex": 10, "claude": 20, "zai": 30, "qwen": 40, "minimax": 50}

var relawBuiltinFamilyNames = map[string]string{
	"codex": "codex", "claude": "claude", "claude-code": "claude", "anthropic": "claude",
	"zai": "zai", "z.ai": "zai", "glm": "zai", "qwen": "qwen", "minimax": "minimax",
}

type relawLaneName struct {
	text     string
	canon    string
	base     string
	modelFam string
	harness  string
}

func relawLaneNameGen(c *relawCase) relawLaneName {
	harness := c.pick("", "", "claude-", "codex-", "anthropic-", "team-")
	core := c.pick("qwen", "minimax", "glm", "zai", "sonnet", "gpt5", "codex", "claude", "z.ai", "anthropic", "claude-code", "plain")
	if harness != "" && c.coin() {
		core = c.pick("qwen", "minimax", "glm", "zai", "sonnet", "gpt5", "plain")
	}
	tail := c.pick("", "", "-max", "3")
	base := harness + core + tail
	canon := base
	if c.chance(3) {
		canon = base + ":" + c.pick("fast", "codex", "qwen", "x")
	}
	text := canon
	switch c.rng.IntN(4) {
	case 0:
		text = strings.ToUpper(text)
	case 1:
		text = " " + text + "\t"
	case 2:
		text = strings.ToUpper(text[:1]) + text[1:] + "  "
	}
	name := relawLaneName{text: text, canon: canon, base: base, harness: strings.TrimSuffix(harness, "-")}
	for _, word := range []string{"zai", "glm", "minimax", "qwen"} {
		if strings.Contains(base, word) {
			name.modelFam = word
			if word == "glm" {
				name.modelFam = "zai"
			}
			break
		}
	}
	return name
}

func relawExpectedFamily(name relawLaneName, aliases map[string]string, aliasReadable bool) string {
	if fam, ok := relawBuiltinFamilyNames[name.canon]; ok {
		return fam
	}
	if fam, ok := relawBuiltinFamilyNames[name.base]; ok {
		return fam
	}
	if aliasReadable {
		if fam, ok := aliases[name.canon]; ok {
			return fam
		}
		if fam, ok := aliases[name.base]; ok {
			return fam
		}
	}
	if name.modelFam != "" {
		return name.modelFam
	}
	switch {
	case strings.HasPrefix(name.base, "codex"):
		return "codex"
	case strings.HasPrefix(name.base, "claude"), strings.HasPrefix(name.base, "anthropic"):
		return "claude"
	}
	return ""
}

func TestLaw_LaneCapacityKey_ResolvesByNameAliasThenStructure(t *testing.T) {
	c := relawStart(t)
	for _, prefix := range []string{"custom", "codex", "claude", "anthropic", "qwen"} {
		base := prefix + "-fixture"
		full := base + ":fast"
		aliases := map[string]string{base: "claude", full: "zai"}
		if got, _ := resolveLaneCapacityKeyFrom(" "+strings.ToUpper(full)+"\t", aliases, nil); got != "zai" {
			c.fatalf("full alias %q resolved to %q, want zai ahead of the base alias", full, got)
		}
	}
	now := relawNow()
	home := relawHome(t)
	paths := relawCapacityPaths(home)
	paths.AliasesPath = home + "/lane-aliases.json"
	var history strings.Builder
	for fam, used := range relawFamilyUsed {
		body, _ := json.Marshal(map[string]any{
			"provider": fam, "windowKind": "session", "windowMinutes": 300, "usedPercent": used,
			"resetsAt": now.Add(5 * time.Hour).Format(time.RFC3339), "sampledAt": now.Add(-time.Minute).Format(time.RFC3339),
		})
		history.Write(append(body, '\n'))
	}
	if err := os.WriteFile(paths.UsageHistoryPath, []byte(history.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < c.iterations(200); i++ {
		name := relawLaneNameGen(c)
		aliases := map[string]string{}
		aliasMode := c.pick("absent", "absent", "readable", "readable", "malformed")
		_ = os.Remove(paths.AliasesPath)
		switch aliasMode {
		case "readable":
			target := c.pick("codex", "claude", "zai", "qwen", "minimax", "unlisted")
			for _, key := range []string{name.canon, name.base, "codex", "claude", "zai", "glm"} {
				if c.chance(3) {
					aliases[key] = target
				}
			}
			written := map[string]string{}
			for key, fam := range aliases {
				written[c.pick(key, strings.ToUpper(key), " "+key+" ")] = c.pick(fam, strings.ToUpper(fam))
			}
			body, _ := json.Marshal(map[string]any{"schema_version": laneAliasesSchema, "aliases": written})
			if err := os.WriteFile(paths.AliasesPath, body, 0o644); err != nil {
				t.Fatal(err)
			}
		case "malformed":
			if err := os.WriteFile(paths.AliasesPath, []byte(`{"aliases": [`), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want := relawExpectedFamily(name, aliases, aliasMode == "readable")
		if aliasMode != "readable" {
			if got := normalizeLaneCapacityKey(name.text); got != want {
				c.fatalf("iteration %d: structural key of %q = %q, want %q", i, name.text, got, want)
			}
		}
		got, err := ReadLaneCapacityWithConfig(name.text, now, LaneCapacityConfig{Paths: paths})
		if err != nil {
			c.fatalf("iteration %d: read capacity for %q: %v", i, name.text, err)
		}
		used, known := relawFamilyUsed[want]
		switch {
		case known && (got.State != CapacityAlive || got.Remaining != 100-used):
			c.fatalf("iteration %d: lane %q (aliases %s %v) read state=%s remaining=%v, want family %s (remaining %v)", i, name.text, aliasMode, aliases, got.State, got.Remaining, want, 100-used)
		case !known && got.State != CapacityUnknown:
			c.fatalf("iteration %d: lane %q (aliases %s %v) with no family %q read state=%s remaining=%v ref=%q", i, name.text, aliasMode, aliases, want, got.State, got.Remaining, got.DataRef)
		}
		noted := strings.Contains(got.DataRef, "lane-aliases.json unreadable")
		if wantNote := aliasMode == "malformed" && got.State == CapacityUnknown; noted != wantNote {
			c.fatalf("iteration %d: lane %q alias=%s state=%s: unreadable-alias note present=%t, want %t (ref %q)", i, name.text, aliasMode, got.State, noted, wantNote, got.DataRef)
		}
	}
}
