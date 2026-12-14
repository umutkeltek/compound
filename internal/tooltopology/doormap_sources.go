package tooltopology

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"compound/internal/harness"
)

const (
	MCPKindJSONServers = harness.MCPShapeJSONServers
	MCPKindJSONMCP     = harness.MCPShapeJSONMCP
	MCPKindTOMLServers = harness.MCPShapeTOMLServers
	MCPKindYAMLServers = harness.MCPShapeYAMLServers
)

type MCPSource struct {
	Harness string
	Kind    string
	Path    string
	Display string
}

const seatLabelSeparator = "@"

func DefaultMCPSources(homeDir string, claudeHomes []harness.ClaudeHome) []MCPSource {
	reg := harness.DefaultRegistry()
	var out []MCPSource
	for _, name := range reg.WiringNames() {
		w := reg.Harnesses[name].Wiring
		if w.Status != harness.WiringActive {
			continue
		}
		for _, src := range w.MCP {
			if !strings.HasPrefix(src.Path, "~/") {
				continue
			}
			out = append(out, MCPSource{Harness: name, Kind: src.Shape, Path: harness.ExpandWiringPath(src.Path, homeDir, ""), Display: src.Path})
		}
	}
	for _, h := range claudeHomes {
		if h.Kind != harness.ClaudeHomeNative || h.Missing {
			continue
		}
		path := h.MCPFile(homeDir)
		display := path
		if rel, err := filepath.Rel(homeDir, path); err == nil && !strings.HasPrefix(rel, "..") {
			display = "~/" + filepath.ToSlash(rel)
		}
		out = append(out, MCPSource{Harness: "claude_code" + seatLabelSeparator + h.Name, Kind: MCPKindJSONServers, Path: path, Display: display})
	}
	out = append(out, MCPSource{Harness: "mcporter", Kind: MCPKindJSONServers,
		Path: filepath.Join(homeDir, ".mcporter", "mcporter.json"), Display: "~/.mcporter/mcporter.json"})
	return out
}

func ScanMCP(sources []MCPSource) ([]MCPSet, []string) {
	var sets []MCPSet
	var gaps []string
	for _, src := range sources {
		label := src.Display
		if label == "" {
			label = filepath.Base(src.Path)
		}
		names, extra, err := readMCPNames(src)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			gaps = append(gaps, fmt.Sprintf("mcp %s: unreadable (%s)", src.Harness, truncBytes(cleanField(err.Error(), 80), 80)))
			continue
		}
		if extra != "" {
			gaps = append(gaps, fmt.Sprintf("mcp %s: %s", src.Harness, extra))
		}
		sets = append(sets, MCPSet{Harness: src.Harness, Source: label, Servers: names})
	}
	sort.Slice(sets, func(i, j int) bool { return sets[i].Harness < sets[j].Harness })
	return sets, gaps
}

func readMCPNames(src MCPSource) (names []string, note string, err error) {
	got, err := harness.ReadMCPServers(src.Kind, src.Path)
	if err != nil {
		return nil, "", err
	}
	return got.Names, got.Note, nil
}

type BinarySpec struct {
	Harness string
	Binary  string
}

var DefaultBinaries = []BinarySpec{
	{"claude_code", "claude"},
	{"codex", "codex"},
	{"opencode", "opencode"},
	{"oh_my_pi", "omp"},
}

var vendorVersionDirs = map[string]string{
	"claude": ".local/share/claude/versions",
}

func ResolveVersions(specs []BinarySpec, pathDirs []string, homeDir string) []HarnessVersion {
	out := make([]HarnessVersion, 0, len(specs))
	for _, s := range specs {
		out = append(out, HarnessVersion{Harness: s.Harness, Binary: s.Binary, Version: resolveVersion(s.Binary, pathDirs, homeDir)})
	}
	return out
}

func resolveVersion(bin string, pathDirs []string, homeDir string) string {
	var found string
	for _, d := range pathDirs {
		p := filepath.Join(d, bin)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			found = p
			break
		}
	}
	if found == "" {
		return "not-found"
	}
	real, err := filepath.EvalSymlinks(found)
	if err != nil {
		real = found
	}
	if v := semverInPath(real); v != "" {
		return v
	}
	if v := packageJSONVersion(real); v != "" {
		return v
	}
	if rel, ok := vendorVersionDirs[bin]; ok && homeDir != "" {
		if v := highestSemverEntry(filepath.Join(homeDir, filepath.FromSlash(rel))); v != "" {
			return v
		}
	}
	if fi, err := os.Stat(real); err == nil {
		return fmt.Sprintf("unversioned@%s:%d", fi.ModTime().UTC().Format("2006-01-02"), fi.Size())
	}
	return "unknown"
}

func semverInPath(p string) string {
	parts := strings.Split(filepath.ToSlash(p), "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if m := semverRe.FindString(parts[i]); m != "" {
			return m
		}
	}
	return ""
}

func packageJSONVersion(real string) string {
	dir := filepath.Dir(real)
	for i := 0; i < 4 && dir != "/" && dir != "."; i++ {
		data, err := os.ReadFile(filepath.Join(dir, "package.json"))
		if err == nil && len(data) < 1<<20 {
			var pkg struct {
				Version string `json:"version"`
			}
			if json.Unmarshal(data, &pkg) == nil && semverRe.MatchString(pkg.Version) {
				return pkg.Version
			}
		}
		dir = filepath.Dir(dir)
	}
	return ""
}

func highestSemverEntry(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	best, bestKey := "", [3]int{-1, -1, -1}
	for _, e := range entries {
		v := semverRe.FindString(e.Name())
		if v == "" {
			continue
		}
		if k := semverKey(v); k[0] > bestKey[0] || (k[0] == bestKey[0] && (k[1] > bestKey[1] || (k[1] == bestKey[1] && k[2] > bestKey[2]))) {
			best, bestKey = v, k
		}
	}
	return best
}

func semverKey(v string) [3]int {
	var k [3]int
	core := strings.SplitN(strings.SplitN(v, "-", 2)[0], "+", 2)[0]
	for i, p := range strings.SplitN(core, ".", 3) {
		k[i], _ = strconv.Atoi(p)
	}
	return k
}
