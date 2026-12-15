package reviewartifact

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"compound/internal/home"
)

type Paths struct {
	PlanPath   string
	ReviewPath string
}

func validArea(area string) error {
	if strings.TrimSpace(area) == "" {
		return fmt.Errorf("review area required")
	}
	if filepath.IsAbs(area) {
		return fmt.Errorf("review area must be relative, got %q", area)
	}
	for _, seg := range strings.Split(filepath.ToSlash(area), "/") {
		if seg == ".." {
			return fmt.Errorf("review area must not escape reviews/, got %q", area)
		}
	}
	return nil
}

func validName(name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("review artifact name required")
	}
	if name == "." || name == ".." || name != filepath.Base(name) || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("review artifact name must be a bare filename, got %q", name)
	}
	return nil
}

func Dir(homePath, area string) (string, error) {
	if strings.TrimSpace(homePath) == "" {
		return "", fmt.Errorf("COMPOUND_HOME required")
	}
	if err := validArea(area); err != nil {
		return "", err
	}
	dir := filepath.Join(homePath, "reviews", area)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func Write(homePath, area, id string, payload any, indent, markdown string) (Paths, error) {
	if err := validName(id); err != nil {
		return Paths{}, err
	}
	data, err := json.MarshalIndent(payload, "", indent)
	if err != nil {
		return Paths{}, err
	}
	var payloadMap map[string]any
	if err := json.Unmarshal(data, &payloadMap); err != nil {
		return Paths{}, err
	}
	card, hasCard := OperatorCardFromMap(payloadMap)
	if !hasCard {
		provider, providesCard := payload.(operatorCardProvider)
		source := SummarySourceWriter
		if providesCard {
			card, err = provider.ReviewOperatorCard()
			if err != nil {
				return Paths{}, fmt.Errorf("review artifact %s/%s operator card: %w", area, id, err)
			}
		} else {
			card = DerivedOperatorCard(payloadMap, area)
			source = SummarySourceFallback
		}
		data, err = injectOperatorCardJSON(data, card, indent, source)
		if err != nil {
			return Paths{}, err
		}
	}
	if err := ValidateOperatorCard(card); err != nil {
		return Paths{}, fmt.Errorf("review artifact %s/%s invalid operator card: %w", area, id, err)
	}
	dir, err := Dir(homePath, area)
	if err != nil {
		return Paths{}, err
	}
	paths := Paths{
		PlanPath:   filepath.Join(dir, id+".json"),
		ReviewPath: filepath.Join(dir, id+".md"),
	}
	if err := writeReviewArtifactBytes(paths.PlanPath, append(data, '\n')); err != nil {
		return paths, err
	}
	if err := os.WriteFile(paths.ReviewPath, []byte(markdown), 0o644); err != nil {
		return paths, err
	}
	return paths, nil
}

func WriteJSON(homePath, area, name string, payload any, indent string) (string, error) {
	if err := validName(name); err != nil {
		return "", err
	}
	dir, err := Dir(homePath, area)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	data, err := json.MarshalIndent(payload, "", indent)
	if err != nil {
		return "", err
	}
	if err := writeReviewArtifactBytes(path, append(data, '\n')); err != nil {
		return "", err
	}
	return path, nil
}

func WriteRaw(homePath, area, name string, data []byte) (string, error) {
	if err := validName(name); err != nil {
		return "", err
	}
	dir, err := Dir(homePath, area)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if err := writeReviewArtifactBytes(path, data); err != nil {
		return "", err
	}
	return path, nil
}

func writeReviewArtifactBytes(path string, data []byte) error {
	var sidecar string
	switch {
	case strings.HasSuffix(path, ".reviewed.json"):
		sidecar = path
	case filepath.Ext(path) == ".json" && coreReviewJSON(path):
		sidecar = strings.TrimSuffix(path, ".json") + ".reviewed.json"
	default:
		return os.WriteFile(path, data, 0o644)
	}
	return withReviewSidecarLock(sidecar, func() error {
		if err := requireNoResolutionMutation(sidecar); err != nil {
			return err
		}
		return home.WriteFileAtomic(path, data, 0o644)
	})
}

func HashFileTarget(path string) (bool, string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return false, "", nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, "", nil
		}
		return false, "", err
	}
	sum := sha256.Sum256(data)
	return true, hex.EncodeToString(sum[:]), nil
}

func HashTreeTarget(path string) (bool, string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return false, "", nil
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, "", nil
		}
		return false, "", err
	}
	if !info.IsDir() {
		data, err := os.ReadFile(path)
		if err != nil {
			return false, "", err
		}
		sum := sha256.Sum256(data)
		return true, hex.EncodeToString(sum[:]), nil
	}
	var entries []string
	if err := filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(path, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		entries = append(entries, filepath.ToSlash(rel)+":"+hex.EncodeToString(sum[:]))
		return nil
	}); err != nil {
		return false, "", err
	}
	sort.Strings(entries)
	sum := sha256.Sum256([]byte(strings.Join(entries, "\n")))
	return true, hex.EncodeToString(sum[:]), nil
}

func Digest12(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:12]
}

func ID(prefix string, parts ...string) string {
	return prefix + Digest12(strings.Join(parts, "|"))
}

func Slugify(value string, maxLen int) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	lastDash := false
	for _, r := range value {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if ok {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if maxLen > 0 && len(out) > maxLen {
		out = strings.Trim(out[:maxLen], "-")
	}
	return out
}

func Timestamp(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func UniqueSorted(values []string) []string {
	out := dedupe(values)
	sort.Strings(out)
	return out
}

func Unique(values []string) []string {
	return dedupe(values)
}

func dedupe(values []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func FirstNonEmpty(values ...string) string {
	for _, value := range values {
		if v := strings.TrimSpace(value); v != "" {
			return v
		}
	}
	return ""
}
