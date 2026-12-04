package arch

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	numparse "strconv"
	"strings"
	"testing"
)

const (
	instructionGeneratedRow     = "#generated"
	instructionRatchetBaseline  = "instruction-ratchet-baseline.tsv"
	instructionRatchetUpdateEnv = "COMPOUND_INSTRUCTION_RATCHET_UPDATE"
	instructionRatchetUpdateCmd = "COMPOUND_INSTRUCTION_RATCHET_UPDATE=1 go test ./internal/arch -run 'TestInstructionRatchet$'"
)

var (
	instructionLocalInputs = map[string]bool{"console/node_modules": true}
	instructionRootFiles   = []string{"AGENTS.md", "CLAUDE.md", "skills/README.md"}
	instructionCodeSpan    = regexp.MustCompile("`([^`\n]+)`")
	instructionLinkTarget  = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	instructionRepoPath    = regexp.MustCompile(`^(?:\./)?((?:cmd|internal|docs|scripts|skills|adapters|fixtures|console|plugins|operator|evals)/[A-Za-z0-9_./-]+)$`)
	instructionLineSuffix  = regexp.MustCompile(`:\d+(-\d+)?$`)
	instructionURLScheme   = regexp.MustCompile(`^[a-z][a-z0-9+.-]*:`)
	instructionManaged     = regexp.MustCompile(`(?s)<!-- BEGIN COMPOUND GENERATED INSTRUCTIONS[^>]*-->.*?<!-- END COMPOUND GENERATED INSTRUCTIONS -->\n?`)
)

func instructionFiles(root string) ([]string, error) {
	files := append([]string{}, instructionRootFiles...)
	skills, err := filepath.Glob(filepath.Join(root, "skills", "*", "SKILL.md"))
	if err != nil {
		return nil, err
	}
	for _, path := range skills {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil, err
		}
		files = append(files, filepath.ToSlash(rel))
	}
	sort.Strings(files)
	return files, nil
}

func measureInstructionText(rel, text string) map[string]int {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	generated := 0
	for _, block := range instructionManaged.FindAllString(text, -1) {
		generated += len(block)
	}
	sizes := map[string]int{rel: len(text) - generated}
	if generated > 0 {
		sizes[rel+instructionGeneratedRow] = generated
	}
	return sizes
}

func measureInstructionFiles(root string, files []string) (map[string]int, error) {
	sizes := map[string]int{}
	for _, rel := range files {
		body, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return nil, err
		}
		for row, size := range measureInstructionText(rel, string(body)) {
			sizes[row] = size
		}
	}
	return sizes, nil
}

func readInstructionBaseline(path string) (map[string]int, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	baseline := map[string]int{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		rel, bytes, ok := strings.Cut(line, "\t")
		if !ok {
			return nil, fmt.Errorf("%s: %q is not `path<TAB>bytes`", path, line)
		}
		ceiling, err := numparse.Atoi(strings.TrimSpace(bytes))
		if err != nil || ceiling < 0 {
			return nil, fmt.Errorf("%s: %q has no byte ceiling", path, line)
		}
		if _, seen := baseline[rel]; seen {
			return nil, fmt.Errorf("%s: %q has two ceiling rows", path, rel)
		}
		baseline[rel] = ceiling
	}
	return baseline, scanner.Err()
}

func writeInstructionBaseline(path string, sizes map[string]int) error {
	files := make([]string, 0, len(sizes))
	for rel := range sizes {
		files = append(files, rel)
	}
	sort.Strings(files)
	var out strings.Builder
	for _, rel := range files {
		fmt.Fprintf(&out, "%s\t%d\n", rel, sizes[rel])
	}
	return os.WriteFile(path, []byte(out.String()), 0o644)
}

func compareInstructionRatchet(sizes, baseline map[string]int) (grew, fresh, gone, shrank []string) {
	for rel, size := range sizes {
		ceiling, ok := baseline[rel]
		switch {
		case !ok:
			fresh = append(fresh, fmt.Sprintf("%s (%d bytes)", rel, size))
		case size > ceiling:
			grew = append(grew, fmt.Sprintf("%s: %d bytes, ceiling %d", rel, size, ceiling))
		case size < ceiling:
			shrank = append(shrank, fmt.Sprintf("%s: %d bytes, ceiling %d", rel, size, ceiling))
		}
	}
	for rel := range baseline {
		if _, ok := sizes[rel]; !ok {
			gone = append(gone, rel)
		}
	}
	sort.Strings(grew)
	sort.Strings(fresh)
	sort.Strings(gone)
	sort.Strings(shrank)
	return grew, fresh, gone, shrank
}

func instructionPathMentions(rel, text string) []string {
	seen := map[string]bool{}
	for _, span := range instructionCodeSpan.FindAllStringSubmatch(text, -1) {
		for _, token := range strings.Fields(span[1]) {
			token = instructionLineSuffix.ReplaceAllString(strings.Trim(token, ",;:()[]\"'"), "")
			if strings.ContainsAny(token, "<>*{}$") || strings.Contains(token, "...") {
				continue
			}
			if match := instructionRepoPath.FindStringSubmatch(token); match != nil {
				seen[strings.TrimRight(match[1], "/.")] = true
			}
		}
	}
	for _, link := range instructionLinkTarget.FindAllStringSubmatch(text, -1) {
		target, _, _ := strings.Cut(strings.Trim(link[1], "<>"), "#")
		if target == "" || instructionURLScheme.MatchString(target) {
			continue
		}
		seen[filepath.ToSlash(filepath.Join(filepath.Dir(rel), target))] = true
	}
	mentions := make([]string, 0, len(seen))
	for path := range seen {
		mentions = append(mentions, path)
	}
	sort.Strings(mentions)
	return mentions
}

func TestInstructionRatchet(t *testing.T) {
	root := clockGuardRepoRoot(t)
	files, err := instructionFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	sizes, err := measureInstructionFiles(root, files)
	if err != nil {
		t.Fatalf("measure instruction files: %v", err)
	}
	path := filepath.Join(root, "internal", "arch", instructionRatchetBaseline)
	baseline, err := readInstructionBaseline(path)
	if err != nil {
		t.Fatalf("read instruction ceiling: %v", err)
	}
	grew, fresh, gone, shrank := compareInstructionRatchet(sizes, baseline)
	var problems []string
	if len(grew) > 0 {
		problems = append(problems, fmt.Sprintf("instruction text GREW in %d row(s). Every session that loads the file pays for each byte. Put the rule in a test, a check or a command's refusal; if no machine can carry it, cut other text from the same file. A %q row is the block the instruction compiler writes: shorten what the compiler emits.\n  %s", len(grew), instructionGeneratedRow, clipList(grew)))
	}
	if len(fresh) > 0 {
		problems = append(problems, fmt.Sprintf("%d instruction file(s) have no ceiling. Add a row to internal/arch/%s in the same commit.\n  %s", len(fresh), instructionRatchetBaseline, clipList(fresh)))
	}
	if os.Getenv(instructionRatchetUpdateEnv) == "1" {
		if len(problems) > 0 {
			t.Fatalf("refusing to update the instruction ceiling: it may only go down.\n%s", strings.Join(problems, "\n"))
		}
		if err := writeInstructionBaseline(path, sizes); err != nil {
			t.Fatal(err)
		}
		return
	}
	if len(gone) > 0 {
		problems = append(problems, fmt.Sprintf("%d ceiling row(s) name a file that is gone. Remove them: %s\n  %s", len(gone), instructionRatchetUpdateCmd, clipList(gone)))
	}
	if len(shrank) > 0 {
		t.Logf("instruction text shrank in %d file(s). Lower the ceiling so the gain cannot come back: %s\n  %s", len(shrank), instructionRatchetUpdateCmd, clipList(shrank))
	}
	if len(problems) > 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
}

func TestInstructionRatchetCompare(t *testing.T) {
	baseline := map[string]int{"AGENTS.md": 100, "CLAUDE.md": 80, "skills/gone/SKILL.md": 40, "skills/same/SKILL.md": 10}
	sizes := map[string]int{"AGENTS.md": 101, "CLAUDE.md": 60, "skills/new/SKILL.md": 5, "skills/same/SKILL.md": 10}
	grew, fresh, gone, shrank := compareInstructionRatchet(sizes, baseline)
	for name, got := range map[string][2]string{
		"grew":   {strings.Join(grew, "|"), "AGENTS.md: 101 bytes, ceiling 100"},
		"fresh":  {strings.Join(fresh, "|"), "skills/new/SKILL.md (5 bytes)"},
		"gone":   {strings.Join(gone, "|"), "skills/gone/SKILL.md"},
		"shrank": {strings.Join(shrank, "|"), "CLAUDE.md: 60 bytes, ceiling 80"},
	} {
		if got[0] != got[1] {
			t.Errorf("%s = %q, want %q", name, got[0], got[1])
		}
	}
}

func TestInstructionBaselineRoundTripAndRefusals(t *testing.T) {
	path := filepath.Join(t.TempDir(), instructionRatchetBaseline)
	want := map[string]int{"AGENTS.md": 4200, "skills/x/SKILL.md": 0}
	if err := writeInstructionBaseline(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := readInstructionBaseline(path)
	if err != nil || len(got) != len(want) || got["AGENTS.md"] != 4200 || got["skills/x/SKILL.md"] != 0 {
		t.Fatalf("round trip = %v, %v", got, err)
	}
	for name, body := range map[string]string{"no tab": "AGENTS.md 12\n", "no number": "AGENTS.md\tmany\n", "negative": "AGENTS.md\t-1\n", "twice": "AGENTS.md\t9\nAGENTS.md\t12\n"} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := readInstructionBaseline(path); err == nil {
			t.Errorf("%s: a malformed ceiling row was accepted", name)
		}
	}
}

func instructionPathIsKnown(tracked []string, mention string) bool {
	if instructionLocalInputs[mention] {
		return true
	}
	for _, rel := range tracked {
		rel = filepath.ToSlash(rel)
		if rel == mention || strings.HasPrefix(rel, mention+"/") {
			return true
		}
	}
	return false
}

func TestInstructionPathsExist(t *testing.T) {
	root := clockGuardRepoRoot(t)
	tracked, err := gitTrackedFiles(root)
	if err != nil {
		t.Skipf("the instruction path check needs a git checkout to enumerate tracked files: %v", err)
	}
	files, err := instructionFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	var missing []string
	checked := 0
	for _, rel := range files {
		body, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		for _, mention := range instructionPathMentions(rel, string(body)) {
			checked++
			if !instructionPathIsKnown(tracked, mention) {
				missing = append(missing, rel+" names "+mention)
			}
		}
	}
	t.Logf("instruction files=%d path mentions=%d", len(files), checked)
	if len(missing) > 0 {
		t.Fatalf("%d path(s) named in instruction text are neither tracked nor listed local inputs. An instruction that points at a missing file sends every reader looking for it: fix the path or delete the sentence.\n  %s", len(missing), clipList(missing))
	}
}

func TestInstructionPathIsKnownMatchesFilesAndWholeFolders(t *testing.T) {
	tracked := []string{"internal/arch/arch.go", "docs/ARCHITECTURE.md"}
	for mention, want := range map[string]bool{
		"internal/arch/arch.go": true,
		"internal/arch":         true,
		"docs/ARCHITECTURE.md":  true,
		"internal/arc":          false,
		"internal/arch/gone.go": false,
		"docs/ARCHITECTURE":     false,
		"console/node_modules":  true,
		"console/node_module":   false,
	} {
		if got := instructionPathIsKnown(tracked, mention); got != want {
			t.Errorf("instructionPathIsKnown(%q) = %v, want %v", mention, got, want)
		}
	}
}

func TestInstructionPathMentionsFindsCodeSpansAndLinks(t *testing.T) {
	text := "Read `internal/arch/arch.go:12-40`, [the index](./README.md#top) and [the guide](<../guide.md>), not `go test ./internal/<pkg>`, " +
		"`docs/architecture/*.md`, `https://example.invalid/docs/x.md` or [site](https://example.invalid/a). " +
		"Run `go vet ./cmd/compound` after `scripts/leak-gate/leak-gate.py`."
	got := strings.Join(instructionPathMentions("skills/demo/SKILL.md", text), "|")
	want := "cmd/compound|internal/arch/arch.go|scripts/leak-gate/leak-gate.py|skills/demo/README.md|skills/guide.md"
	if got != want {
		t.Fatalf("mentions = %q, want %q", got, want)
	}
}

func instructionSharedBody(text string) (string, int) {
	blocks := len(instructionManaged.FindAllStringIndex(text, -1))
	_, body, _ := strings.Cut(instructionManaged.ReplaceAllString(text, ""), "\n")
	return body, blocks
}

func TestRootInstructionFilesShareOneBody(t *testing.T) {
	root := clockGuardRepoRoot(t)
	bodies := map[string]string{}
	for _, rel := range []string{"AGENTS.md", "CLAUDE.md"} {
		text, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		body, blocks := instructionSharedBody(string(text))
		if blocks != 1 {
			t.Fatalf("%s holds %d generated instruction blocks, want exactly 1", rel, blocks)
		}
		bodies[rel] = body
	}
	if bodies["AGENTS.md"] != bodies["CLAUDE.md"] {
		t.Fatal("AGENTS.md and CLAUDE.md differ outside the title line and the generated block. Each harness loads only one of the two files, so a rule written in one reaches half the agents. Make the same edit in both.")
	}
}

func TestInstructionSharedBodyDropsTheTitleAndTheGeneratedBlock(t *testing.T) {
	block := "<!-- BEGIN COMPOUND GENERATED INSTRUCTIONS harness=%s -->\ngenerated for %s\n<!-- END COMPOUND GENERATED INSTRUCTIONS -->\n"
	agents := "# AGENTS.md\n\nintro\n\n" + fmt.Sprintf(block, "codex", "codex") + "## Rules\n- one\n"
	claude := "# CLAUDE.md\n\nintro\n\n" + fmt.Sprintf(block, "claude_code", "claude_code") + "## Rules\n- one\n"
	agentsBody, agentsBlocks := instructionSharedBody(agents)
	claudeBody, claudeBlocks := instructionSharedBody(claude)
	if agentsBody != claudeBody || agentsBlocks != 1 || claudeBlocks != 1 || agentsBody != "\nintro\n\n## Rules\n- one\n" {
		t.Fatalf("bodies = %q (%d) and %q (%d)", agentsBody, agentsBlocks, claudeBody, claudeBlocks)
	}
	if drifted, _ := instructionSharedBody(strings.Replace(claude, "- one", "- one\n- two", 1)); drifted == agentsBody {
		t.Fatal("a rule added to one file only was not seen")
	}
	if _, blocks := instructionSharedBody("# AGENTS.md\n\nno block\n"); blocks != 0 {
		t.Fatalf("blocks = %d, want 0", blocks)
	}
}

func TestMeasureInstructionTextIgnoresLineEndingsAndCountsTheGeneratedBlockApart(t *testing.T) {
	block := "<!-- BEGIN COMPOUND GENERATED INSTRUCTIONS harness=codex -->\ngenerated\n<!-- END COMPOUND GENERATED INSTRUCTIONS -->\n"
	unix := "# AGENTS.md\n\n" + block + "## Rules\n- one\n"
	sizes := measureInstructionText("AGENTS.md", unix)
	if sizes["AGENTS.md"] != len(unix)-len(block) || sizes["AGENTS.md"+instructionGeneratedRow] != len(block) {
		t.Fatalf("sizes = %v, want body %d and generated %d", sizes, len(unix)-len(block), len(block))
	}
	windows := measureInstructionText("AGENTS.md", strings.ReplaceAll(unix, "\n", "\r\n"))
	if windows["AGENTS.md"] != sizes["AGENTS.md"] || windows["AGENTS.md"+instructionGeneratedRow] != sizes["AGENTS.md"+instructionGeneratedRow] {
		t.Fatalf("a checkout with other line endings measured %v, want %v", windows, sizes)
	}
	grown := measureInstructionText("AGENTS.md", strings.Replace(unix, "generated\n", "generated\nmore from the compiler\n", 1))
	if grown["AGENTS.md"] != sizes["AGENTS.md"] || grown["AGENTS.md"+instructionGeneratedRow] <= sizes["AGENTS.md"+instructionGeneratedRow] {
		t.Fatalf("a longer generated block must grow only its own row: %v", grown)
	}
	plain := measureInstructionText("skills/x/SKILL.md", "body\n")
	if len(plain) != 1 || plain["skills/x/SKILL.md"] != 5 {
		t.Fatalf("a file with no generated block has one row: %v", plain)
	}
}
