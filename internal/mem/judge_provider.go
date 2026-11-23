package mem

// judge_provider.go — canonical provider identity for the agent promote door.
//
// The measured rule needs TWO judges from DIFFERENT providers. A raw provider
// string is not an identity: an agent who types "zai/glm-5.3" for one judge
// and "z.ai/glm-5.3" for the other has cited one provider twice. The door
// canonicalises each verdict's provider before counting:
//
//  1. Registry first: when the home's model-capabilities manifest
//     (`compound route model-capabilities` authority) declares the model, the
//     provider it declares serves that model wins.
//  2. Otherwise the built-in alias table collapses known spellings onto one
//     canonical company key (z.ai and zai are one provider; codex and
//     codex-relay are OpenAI; kimi-coding is Moonshot; qwen-coding is
//     Alibaba; mac/fedora/lmstudio are the local box).
//
// A provider the door does not recognise is still canonical to itself: the
// alias table exists to collapse spellings, not to act as an allowlist. What
// makes two judges independent is that their canonical keys differ.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// judgeProviderAliases collapses provider spellings that name the same
// company onto one canonical key. Keys are the canonical form; every value in
// the slice maps to it. This mirrors the nightly judge tool's provider map so
// a verdict file the tool writes counts the same way the door counts it.
var judgeProviderAliases = map[string]string{
	"zai":            "zai",
	"z.ai":           "zai",
	"zai-coding":     "zai",
	"openai":         "openai",
	"codex":          "openai",
	"codex-relay":    "openai",
	"gpt":            "openai",
	"anthropic":      "anthropic",
	"claude":         "anthropic",
	"deepseek":       "deepseek",
	"moonshot":       "moonshot",
	"kimi":           "moonshot",
	"kimi-coding":    "moonshot",
	"minimax":        "minimax",
	"minimax-coding": "minimax",
	"alibaba":        "alibaba",
	"qwen":           "alibaba",
	"qwen-coding":    "alibaba",
	"google":         "google",
	"gemini":         "google",
	"local":          "local",
	"mac":            "local",
	"fedora":         "local",
	"lmstudio":       "local",
}

// normalizeJudgeProvider lowercases and trims a provider spelling; it applies
// no aliasing, so callers can tell "declared as-is" from "collapsed".
func normalizeJudgeProvider(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// compactJudgeProvider keeps only letters and digits, so punctuation and
// spacing variants of one name ("z.ai", "z-ai", "Z AI", "zai") compare equal.
func compactJudgeProvider(normalized string) string {
	var b strings.Builder
	for _, r := range normalized {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// judgeProviderCompactAliases is judgeProviderAliases keyed by compact form.
var judgeProviderCompactAliases = func() map[string]string {
	out := make(map[string]string, len(judgeProviderAliases))
	for spelling, canonical := range judgeProviderAliases {
		out[compactJudgeProvider(spelling)] = canonical
	}
	return out
}()

// canonicalJudgeProviderKey collapses one normalised provider spelling through
// the alias table, comparing compact forms so punctuation never makes a second
// provider. Unknown spellings become their compact form.
func canonicalJudgeProviderKey(normalized string) string {
	compact := compactJudgeProvider(normalized)
	if canonical, ok := judgeProviderCompactAliases[compact]; ok {
		return canonical
	}
	return compact
}

// judgeModelManifest is the slice of the model-capabilities manifest the door
// reads: which declared model is served by which provider.
type judgeModelManifest struct {
	Models map[string]struct {
		Resolution struct {
			Targets []struct {
				Provider string `yaml:"provider"`
				Model    string `yaml:"model"`
			} `yaml:"targets"`
		} `yaml:"resolution"`
	} `yaml:"models"`
}

// loadJudgeModelManifest reads <home>/registries/model-capabilities.yaml when
// it exists. A missing or unreadable manifest returns nil, nil: the alias
// table alone then supplies canonicalisation.
func loadJudgeModelManifest(home string) (*judgeModelManifest, error) {
	if strings.TrimSpace(home) == "" {
		return nil, nil
	}
	path := filepath.Join(home, "registries", "model-capabilities.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("agent promote: read model registry: %w", err)
	}
	var manifest judgeModelManifest
	if err := yaml.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("agent promote: parse model registry: %w", err)
	}
	return &manifest, nil
}

// registryProviderFor returns the provider the manifest declares for a model,
// and whether it declares the model at all. The declaration key is the route
// key (e.g. "deepseek/deepseek-v4-pro"); a target's own model field is also
// accepted so a verdict naming exactly what a route serves resolves too.
func registryProviderFor(manifest *judgeModelManifest, model string) (string, bool) {
	if manifest == nil {
		return "", false
	}
	model = strings.ToLower(strings.TrimSpace(model))
	for key, entry := range manifest.Models {
		if strings.ToLower(strings.TrimSpace(key)) == model {
			for _, target := range entry.Resolution.Targets {
				if provider := normalizeJudgeProvider(target.Provider); provider != "" {
					return provider, true
				}
			}
		}
		for _, target := range entry.Resolution.Targets {
			if strings.ToLower(strings.TrimSpace(target.Model)) == model {
				if provider := normalizeJudgeProvider(target.Provider); provider != "" {
					return provider, true
				}
			}
		}
	}
	return "", false
}

// CanonicalJudgeProvider resolves one verdict's provider to its canonical
// key. Registry first (the manifest declares which provider serves the
// model), then the alias table over the raw provider spelling. The result is
// lowercased and trimmed.
func CanonicalJudgeProvider(home, rawProvider, model string) (string, error) {
	manifest, err := loadJudgeModelManifest(home)
	if err != nil {
		return "", err
	}
	if provider, ok := registryProviderFor(manifest, model); ok {
		return canonicalJudgeProviderKey(provider), nil
	}
	return canonicalJudgeProviderKey(normalizeJudgeProvider(rawProvider)), nil
}
