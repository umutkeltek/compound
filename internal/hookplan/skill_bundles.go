package hookplan

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"compound/internal/harness"
	"compound/skills"
)

const (
	skillsManifestName   = ".compound-skills.json"
	skillsManifestSchema = "compound.skills_install.v1"
	skillsPlainFilesURL  = "https://github.com/umutkeltek/compound/tree/main/skills/"
	skillsSummaryLimit   = 100
)

type skillsSetting struct {
	bundles         fs.FS
	offered         []string
	userHome        string
	claudeConfigDir string
}

type skillsRequest struct {
	action  string
	bundle  string
	harness string
	dir     string
}

type bundledSkill struct {
	name    string
	summary string
	root    string
	files   []string
}

type skillBundle struct {
	name   string
	title  string
	skills []bundledSkill
}

type skillsManifest struct {
	Schema string                        `json:"schema"`
	Files  map[string]skillsManifestFile `json:"files"`
}

type skillsManifestFile struct {
	Bundle string `json:"bundle"`
	Skill  string `json:"skill"`
	SHA256 string `json:"sha256"`
}

type skillFileState int

const (
	skillFileAbsent skillFileState = iota
	skillFileRegular
	skillFileOther
)

func RunSkillsCommand(args []string, stdout, stderr io.Writer) int {
	userHome, _ := os.UserHomeDir()
	return runSkills(args, skillsSetting{
		bundles:         skills.BundleFiles(),
		offered:         skills.OfferedBundles(),
		userHome:        userHome,
		claudeConfigDir: strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")),
	}, stdout, stderr)
}

func skillsUsage(w io.Writer) {
	fmt.Fprint(w, `usage:
  compound skills list                                   the skill bundles you can add to your agent
  compound skills install <bundle> [--harness claude-code] [--dir PATH]
  compound skills remove <bundle> [--harness claude-code] [--dir PATH]
Without --dir the skills go to Claude Code's personal skills folder.
`)
}

func runSkills(args []string, set skillsSetting, stdout, stderr io.Writer) int {
	req, err := parseSkillsArgs(args)
	if errors.Is(err, errSkillsHelp) {
		skillsUsage(stdout)
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "compound skills: %v\n", err)
		skillsUsage(stderr)
		return 2
	}
	if req.action == "list" {
		return listSkillBundles(set, stdout, stderr)
	}
	if !slices.Contains(set.offered, req.bundle) {
		fmt.Fprintf(stderr, "compound skills: there is no bundle named %q. Bundles: %s\n", req.bundle, strings.Join(set.offered, ", "))
		return 2
	}
	bundle, err := loadSkillBundle(set.bundles, req.bundle)
	if err != nil {
		fmt.Fprintf(stderr, "compound skills: this program's copy of %s cannot be read: %v\n", req.bundle, err)
		return 1
	}
	dir, known, err := skillsTargetDir(set, req)
	if err != nil {
		fmt.Fprintf(stderr, "compound skills: %v\n", err)
		return 1
	}
	if !known {
		fmt.Fprintf(stdout, "Compound does not know where %s keeps its skills, so it changed nothing.\n", req.harness)
		fmt.Fprintf(stdout, "The plain files of %s are at %s%s (one folder per skill, each with a SKILL.md).\n", req.bundle, skillsPlainFilesURL, req.bundle)
		fmt.Fprintf(stdout, "Next: copy them where your agent's documentation says, or write them to a folder of your choice: compound skills %s %s --dir <folder>\n", req.action, req.bundle)
		return 2
	}
	if req.action == "install" {
		return installSkillBundle(bundle, set.bundles, dir, req, stdout, stderr)
	}
	return removeSkillBundle(bundle, dir, req, stdout, stderr)
}

var errSkillsHelp = errors.New("help")

func parseSkillsArgs(args []string) (skillsRequest, error) {
	var req skillsRequest
	var operands []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help" || arg == "help":
			return req, errSkillsHelp
		case arg == "--harness" || arg == "--dir":
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
				return req, fmt.Errorf("%s needs a value", arg)
			}
			i++
			if arg == "--harness" {
				req.harness = args[i]
			} else {
				req.dir = args[i]
			}
		case strings.HasPrefix(arg, "--harness="):
			req.harness = strings.TrimPrefix(arg, "--harness=")
		case strings.HasPrefix(arg, "--dir="):
			req.dir = strings.TrimPrefix(arg, "--dir=")
		case strings.HasPrefix(arg, "-"):
			return req, fmt.Errorf("unknown option %s", arg)
		default:
			operands = append(operands, arg)
		}
	}
	if len(operands) == 0 {
		return req, errSkillsHelp
	}
	req.action = operands[0]
	switch req.action {
	case "list":
		if len(operands) > 1 || req.harness != "" || req.dir != "" {
			return req, fmt.Errorf("list takes no other words or options")
		}
	case "install", "remove":
		if len(operands) != 2 {
			return req, fmt.Errorf("%s needs one bundle name, for example: compound skills %s working-methods", req.action, req.action)
		}
		req.bundle = operands[1]
	default:
		return req, fmt.Errorf("unknown action %q", req.action)
	}
	return req, nil
}

func listSkillBundles(set skillsSetting, stdout, stderr io.Writer) int {
	for _, name := range set.offered {
		bundle, err := loadSkillBundle(set.bundles, name)
		if err != nil {
			fmt.Fprintf(stderr, "compound skills: this program's copy of %s cannot be read: %v\n", name, err)
			return 1
		}
		fmt.Fprintf(stdout, "%s: %s\n", bundle.name, bundle.title)
		for _, skill := range bundle.skills {
			fmt.Fprintf(stdout, "  %-28s %s\n", skill.name, skill.summary)
		}
	}
	fmt.Fprintln(stdout, "Next: add a bundle to Claude Code with: compound skills install <bundle> (--dir PATH writes the plain files anywhere)")
	return 0
}

func loadSkillBundle(fsys fs.FS, name string) (skillBundle, error) {
	bundle := skillBundle{name: name, title: name}
	if readme, err := fs.ReadFile(fsys, path.Join(name, "README.md")); err == nil {
		if title := markdownTitle(string(readme)); title != "" {
			bundle.title = title
		}
	}
	if _, err := fs.Stat(fsys, path.Join(name, "SKILL.md")); err == nil {
		skill, err := loadBundledSkill(fsys, name)
		if err != nil {
			return bundle, err
		}
		bundle.skills = []bundledSkill{skill}
		return bundle, nil
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		return bundle, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		root := path.Join(name, entry.Name())
		if _, err := fs.Stat(fsys, path.Join(root, "SKILL.md")); err != nil {
			continue
		}
		skill, err := loadBundledSkill(fsys, root)
		if err != nil {
			return bundle, err
		}
		bundle.skills = append(bundle.skills, skill)
	}
	if len(bundle.skills) == 0 {
		return bundle, fmt.Errorf("no skill found in %s", name)
	}
	return bundle, nil
}

func loadBundledSkill(fsys fs.FS, root string) (bundledSkill, error) {
	skill := bundledSkill{name: path.Base(root), root: root}
	body, err := fs.ReadFile(fsys, path.Join(root, "SKILL.md"))
	if err != nil {
		return skill, err
	}
	skill.summary = shortSkillSummary(frontmatterValue(string(body), "description"))
	err = fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			skill.files = append(skill.files, strings.TrimPrefix(p, root+"/"))
		}
		return nil
	})
	sort.Strings(skill.files)
	return skill, err
}

func markdownTitle(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "# "))
		}
	}
	return ""
}

func frontmatterValue(text, key string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return ""
	}
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "---" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok || name != key {
			continue
		}
		value = strings.TrimSpace(value)
		if unquoted, err := strconv.Unquote(value); err == nil {
			return unquoted
		}
		return strings.Trim(value, `'"`)
	}
	return ""
}

func shortSkillSummary(description string) string {
	text := strings.Join(strings.Fields(description), " ")
	if end := strings.Index(text, ". "); end >= 0 {
		text = text[:end+1]
	}
	runes := []rune(text)
	if len(runes) <= skillsSummaryLimit {
		return text
	}
	cut := string(runes[:skillsSummaryLimit])
	if space := strings.LastIndex(cut, " "); space > 0 {
		cut = cut[:space]
	}
	return strings.TrimRight(cut, " ,;:(") + "..."
}

func skillsTargetDir(set skillsSetting, req skillsRequest) (string, bool, error) {
	if req.dir != "" {
		dir, err := filepath.Abs(req.dir)
		return dir, true, err
	}
	switch strings.ToLower(strings.TrimSpace(req.harness)) {
	case "", "claude-code", "claude_code", "claude":
	default:
		return "", false, nil
	}
	if strings.TrimSpace(set.userHome) == "" && set.claudeConfigDir == "" {
		return "", true, fmt.Errorf("cannot find your home folder; name a folder with --dir PATH")
	}
	return harness.ExpandWiringPath(harness.WiringClaudeHome+"/skills", set.userHome, set.claudeConfigDir), true, nil
}

type skillFilePlan struct {
	rel    string
	target string
	want   []byte
	write  bool
}

func installSkillBundle(bundle skillBundle, fsys fs.FS, dir string, req skillsRequest, stdout, stderr io.Writer) int {
	manifest, err := loadSkillsManifest(dir)
	if err != nil {
		fmt.Fprintf(stderr, "compound skills: %v; nothing was changed\n", err)
		return 1
	}
	code := 0
	var changed, unchanged int
	for _, skill := range bundle.skills {
		folder := filepath.Join(dir, skill.name)
		ownsAny := manifestOwnsSkill(manifest, bundle.name, skill.name)
		if info, err := os.Lstat(folder); err == nil && (!info.IsDir() || !ownsAny) {
			fmt.Fprintf(stdout, "  %-10s %s: %s already exists and Compound did not make it; left as it is\n", "skipped", skill.name, folder)
			code = 1
			continue
		}
		var plans []skillFilePlan
		var foreign, userChanged []string
		fresh := true
		for _, file := range skill.files {
			rel := skill.name + "/" + file
			target := filepath.Join(folder, filepath.FromSlash(file))
			want, err := fs.ReadFile(fsys, path.Join(skill.root, file))
			if err != nil {
				fmt.Fprintf(stderr, "compound skills: this program's copy of %s cannot be read: %v\n", rel, err)
				return 1
			}
			state, current, err := readSkillFile(target)
			if err != nil {
				fmt.Fprintf(stderr, "compound skills: %v\n", err)
				return 1
			}
			entry, owned := manifest.Files[rel]
			owned = owned && entry.Bundle == bundle.name
			plan := skillFilePlan{rel: rel, target: target, want: want}
			switch {
			case state == skillFileAbsent:
				plan.write = true
			case state == skillFileOther || !owned:
				foreign = append(foreign, target)
				fresh = false
			case sha256Hex(current) != entry.SHA256:
				userChanged = append(userChanged, file)
				fresh = false
			case bytes.Equal(current, want):
				fresh = false
			default:
				plan.write = true
				fresh = false
			}
			plans = append(plans, plan)
		}
		if len(foreign) > 0 {
			fmt.Fprintf(stdout, "  %-10s %s: %s was not written by Compound; left as it is\n", "skipped", skill.name, foreign[0])
			code = 1
			continue
		}
		writes := 0
		for _, plan := range plans {
			if !plan.write {
				continue
			}
			if err := writeSkillFile(plan.target, plan.want); err != nil {
				fmt.Fprintf(stderr, "compound skills: %v\n", err)
				saveSkillsManifestOrReport(dir, manifest, stderr)
				return 1
			}
			manifest.Files[plan.rel] = skillsManifestFile{Bundle: bundle.name, Skill: skill.name, SHA256: sha256Hex(plan.want)}
			writes++
		}
		status := "unchanged"
		switch {
		case writes > 0 && fresh:
			status = "added"
		case writes > 0:
			status = "updated"
		case len(userChanged) > 0:
			status = "kept"
		}
		if writes > 0 {
			changed++
		} else {
			unchanged++
		}
		line := fmt.Sprintf("  %-10s %s", status, skill.name)
		if len(userChanged) > 0 {
			line += fmt.Sprintf(": you changed %s after it was installed; left as it is", strings.Join(userChanged, ", "))
		}
		fmt.Fprintln(stdout, line)
	}
	if changed > 0 {
		if err := saveSkillsManifest(dir, manifest); err != nil {
			fmt.Fprintf(stderr, "compound skills: %v\n", err)
			return 1
		}
	}
	switch {
	case code != 0:
		fmt.Fprintf(stdout, "Next: move or rename what was skipped, then run again: compound skills install %s%s\n", bundle.name, skillsDirFlag(req))
	case changed == 0:
		fmt.Fprintf(stdout, "Nothing changed: %s is already installed in %s. To take it out: compound skills remove %s%s\n", bundle.name, dir, bundle.name, skillsDirFlag(req))
	case req.dir != "":
		fmt.Fprintf(stdout, "Done: %d skills in %s. Next: point your agent at that folder, or copy the skill folders where its documentation says.\n", changed+unchanged, dir)
	default:
		fmt.Fprintf(stdout, "Done: %d skills in %s. Next: start a new Claude Code session; each skill loads when a task matches it.\n", changed+unchanged, dir)
	}
	return code
}

func removeSkillBundle(bundle skillBundle, dir string, req skillsRequest, stdout, stderr io.Writer) int {
	manifest, err := loadSkillsManifest(dir)
	if err != nil {
		fmt.Fprintf(stderr, "compound skills: %v; nothing was changed\n", err)
		return 1
	}
	names := map[string]bool{}
	for _, skill := range bundle.skills {
		names[skill.name] = true
	}
	for _, entry := range manifest.Files {
		if entry.Bundle == bundle.name {
			names[entry.Skill] = true
		}
	}
	ordered := make([]string, 0, len(names))
	for name := range names {
		ordered = append(ordered, name)
	}
	sort.Strings(ordered)
	removedSkills := 0
	for _, name := range ordered {
		folder := filepath.Join(dir, name)
		var rels []string
		for rel, entry := range manifest.Files {
			if entry.Bundle == bundle.name && entry.Skill == name {
				rels = append(rels, rel)
			}
		}
		sort.Strings(rels)
		if len(rels) == 0 {
			if _, err := os.Lstat(folder); err == nil {
				fmt.Fprintf(stdout, "  %-10s %s: Compound did not install %s; left as it is\n", "skipped", name, folder)
			} else {
				fmt.Fprintf(stdout, "  %-10s %s\n", "not there", name)
			}
			continue
		}
		if info, err := os.Lstat(folder); err == nil && !info.IsDir() {
			for _, rel := range rels {
				delete(manifest.Files, rel)
			}
			fmt.Fprintf(stdout, "  %-10s %s: %s is no longer the folder Compound made; left as it is\n", "skipped", name, folder)
			continue
		}
		var kept []string
		var dirs []string
		removed := 0
		for _, rel := range rels {
			entry := manifest.Files[rel]
			delete(manifest.Files, rel)
			if !safeManifestPath(rel, name) {
				continue
			}
			target := filepath.Join(dir, filepath.FromSlash(rel))
			state, current, err := readSkillFile(target)
			if err != nil {
				fmt.Fprintf(stderr, "compound skills: %v\n", err)
				manifest.Files[rel] = entry
				saveSkillsManifestOrReport(dir, manifest, stderr)
				return 1
			}
			switch {
			case state == skillFileAbsent:
			case state == skillFileOther || sha256Hex(current) != entry.SHA256:
				kept = append(kept, strings.TrimPrefix(rel, name+"/"))
			default:
				if err := os.Remove(target); err != nil {
					fmt.Fprintf(stderr, "compound skills: %v\n", err)
					manifest.Files[rel] = entry
					saveSkillsManifestOrReport(dir, manifest, stderr)
					return 1
				}
				removed++
			}
			for parent := filepath.Dir(target); parent != dir && strings.HasPrefix(parent, folder); parent = filepath.Dir(parent) {
				dirs = append(dirs, parent)
			}
		}
		sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
		for _, d := range dirs {
			_ = os.Remove(d)
		}
		_, folderErr := os.Lstat(folder)
		line := fmt.Sprintf("  %-10s %s", "removed", name)
		switch {
		case removed > 0:
			removedSkills++
		case len(kept) > 0:
			line = fmt.Sprintf("  %-10s %s", "kept", name)
		default:
			line = fmt.Sprintf("  %-10s %s", "not there", name)
		}
		switch {
		case len(kept) > 0:
			line += fmt.Sprintf(": you changed %s after it was installed; left as it is", strings.Join(kept, ", "))
		case folderErr == nil:
			line += ": the folder stays because it holds files Compound did not write"
		}
		fmt.Fprintln(stdout, line)
	}
	if err := saveSkillsManifest(dir, manifest); err != nil {
		fmt.Fprintf(stderr, "compound skills: %v\n", err)
		return 1
	}
	if removedSkills == 0 {
		fmt.Fprintf(stdout, "Nothing removed: Compound has no unchanged files of %s in %s.\n", bundle.name, dir)
		return 0
	}
	fmt.Fprintf(stdout, "Done: removed %d skills of %s from %s. Next: start a new Claude Code session so it stops loading them.\n", removedSkills, bundle.name, dir)
	return 0
}

func skillsDirFlag(req skillsRequest) string {
	if req.dir == "" {
		return ""
	}
	return " --dir " + req.dir
}

func manifestOwnsSkill(manifest skillsManifest, bundle, skill string) bool {
	for _, entry := range manifest.Files {
		if entry.Bundle == bundle && entry.Skill == skill {
			return true
		}
	}
	return false
}

func safeManifestPath(rel, skill string) bool {
	if rel == "" || path.IsAbs(rel) || path.Clean(rel) != rel || strings.Contains(rel, "\\") {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." || part == "." || part == "" {
			return false
		}
	}
	return strings.HasPrefix(rel, skill+"/")
}

func readSkillFile(target string) (skillFileState, []byte, error) {
	info, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return skillFileAbsent, nil, nil
	}
	if err != nil {
		return skillFileOther, nil, err
	}
	if !info.Mode().IsRegular() {
		return skillFileOther, nil, nil
	}
	body, err := os.ReadFile(target)
	if err != nil {
		return skillFileOther, nil, err
	}
	return skillFileRegular, body, nil
}

func writeSkillFile(target string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return writeFileByRename(target, body, 0o644)
}

func writeFileByRename(target string, body []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(target), ".compound-skills-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, writeErr := tmp.Write(body)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr, os.Chmod(name, mode)); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, target); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func sha256Hex(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func loadSkillsManifest(dir string) (skillsManifest, error) {
	manifest := skillsManifest{Schema: skillsManifestSchema, Files: map[string]skillsManifestFile{}}
	file := filepath.Join(dir, skillsManifestName)
	body, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return manifest, nil
	}
	if err != nil {
		return manifest, fmt.Errorf("the list of skill files Compound installed (%s) cannot be read: %w", file, err)
	}
	if err := json.Unmarshal(body, &manifest); err != nil || manifest.Schema != skillsManifestSchema {
		return manifest, fmt.Errorf("the list of skill files Compound installed (%s) is not in a form this program knows", file)
	}
	if manifest.Files == nil {
		manifest.Files = map[string]skillsManifestFile{}
	}
	return manifest, nil
}

func saveSkillsManifest(dir string, manifest skillsManifest) error {
	file := filepath.Join(dir, skillsManifestName)
	if len(manifest.Files) == 0 {
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	manifest.Schema = skillsManifestSchema
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return writeFileByRename(file, append(body, '\n'), 0o644)
}

func saveSkillsManifestOrReport(dir string, manifest skillsManifest, stderr io.Writer) {
	if err := saveSkillsManifest(dir, manifest); err != nil {
		fmt.Fprintf(stderr, "compound skills: %v\n", err)
	}
}
