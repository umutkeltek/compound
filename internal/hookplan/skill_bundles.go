package hookplan

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"compound/internal/harness"
	"compound/skills"
)

const (
	skillsManifestName   = ".compound-skills.json"
	skillsLockName       = ".compound-skills.lock"
	skillsTempPrefix     = ".compound-skills-tmp-"
	skillsManifestSchema = "compound.skills_install.v1"
	skillsPlainFilesURL  = "https://github.com/umutkeltek/compound/tree/main/skills/"
	skillsSummaryLimit   = 100
	skillsLockWait       = 5 * time.Second
)

type skillsSetting struct {
	bundles         fs.FS
	offered         []string
	executable      func(name string) bool
	userHome        string
	claudeConfigDir string
	lockWait        time.Duration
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

// skillsManifest is the record of what install wrote. A file entry is saved with pending=true before the
// file is written, so a run that stops at any point leaves a record of every file and folder it may have made.
type skillsManifest struct {
	Schema string                        `json:"schema"`
	Files  map[string]skillsManifestFile `json:"files"`
	Dirs   map[string]skillsManifestDir  `json:"dirs,omitempty"`
}

type skillsManifestFile struct {
	Bundle  string `json:"bundle"`
	Skill   string `json:"skill"`
	SHA256  string `json:"sha256"`
	Pending bool   `json:"pending,omitempty"`
	Prior   string `json:"prior_sha256,omitempty"`
}

type skillsManifestDir struct {
	Bundle string `json:"bundle"`
	Skill  string `json:"skill"`
}

// skillsTarget is the resolved target folder. Every file operation goes through root, so nothing can
// reach outside it; the part-by-part checks below also refuse links that stay inside it.
type skillsTarget struct {
	root   *os.Root
	dir    string
	claude bool
}

// skillsStopHook lets a test stop a run between two steps, the way a kill would.
var skillsStopHook func(step string) bool

func skillsStop(step string) bool { return skillsStopHook != nil && skillsStopHook(step) }

func RunSkillsCommand(args []string, stdout, stderr io.Writer) int {
	signal.Ignore(syscall.SIGPIPE)
	userHome, _ := os.UserHomeDir()
	return runSkills(args, skillsSetting{
		bundles:         skills.BundleFiles(),
		offered:         skills.OfferedBundles(),
		executable:      skills.Executable,
		userHome:        userHome,
		claudeConfigDir: os.Getenv("CLAUDE_CONFIG_DIR"),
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
	dir, claudeDir, known, err := skillsTargetDir(set, req)
	if err != nil {
		fmt.Fprintf(stderr, "compound skills: %v\n", err)
		return 1
	}
	if !known {
		fmt.Fprintf(stdout, "Compound does not know where %s keeps its skills, so it changed nothing.\n", req.harness)
		if req.action == "remove" {
			fmt.Fprintf(stdout, "Compound installs skills only for Claude Code or into a folder you name, so there is nothing of %s to take out for %s.\n", req.bundle, req.harness)
			fmt.Fprintf(stdout, "Next: if you wrote the skills to a folder with --dir, take them out with: compound skills remove %s --dir <folder>\n", req.bundle)
			return 2
		}
		fmt.Fprintf(stdout, "The plain files of %s are at %s%s (one folder per skill, each with a SKILL.md).\n", req.bundle, skillsPlainFilesURL, req.bundle)
		fmt.Fprintf(stdout, "Next: copy them where your agent's documentation says, or write them to a folder of your choice: compound skills install %s --dir <folder>\n", req.bundle)
		return 2
	}
	target, exists, err := openSkillsTarget(dir, claudeDir, req.action == "install")
	if err != nil {
		fmt.Fprintf(stderr, "compound skills: %v; nothing was changed\n", err)
		return 1
	}
	if !exists {
		fmt.Fprintf(stdout, "Nothing removed: there is no folder %s.\n", dir)
		return 0
	}
	defer target.root.Close()
	wait := set.lockWait
	if wait == 0 {
		wait = skillsLockWait
	}
	unlock, err := lockSkillsTarget(target, wait)
	if err != nil {
		fmt.Fprintf(stderr, "compound skills: %v\n", err)
		return 1
	}
	defer unlock()
	if req.action == "install" {
		return installSkillBundle(bundle, set, target, req, stdout, stderr)
	}
	return removeSkillBundle(bundle, target, stdout, stderr)
}

var errSkillsHelp = errors.New("help")

func parseSkillsArgs(args []string) (skillsRequest, error) {
	var req skillsRequest
	var operands []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value, hasValue := strings.Cut(arg, "=")
		switch {
		case arg == "-h" || arg == "--help" || arg == "help":
			return req, errSkillsHelp
		case name == "--harness" || name == "--dir":
			if !hasValue {
				if i+1 >= len(args) {
					return req, fmt.Errorf("%s needs a value", name)
				}
				i++
				value = args[i]
			}
			if strings.TrimSpace(value) == "" {
				return req, fmt.Errorf("%s needs a value", name)
			}
			if name == "--harness" {
				req.harness = value
			} else {
				req.dir = value
			}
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
		skill, err := loadBundledSkill(fsys, path.Join(name, entry.Name()))
		if err != nil {
			return bundle, fmt.Errorf("the skill folder %s has no readable SKILL.md: %w", entry.Name(), err)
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

// skillsTargetDir returns the folder to work in and Claude Code's own skills folder ("" when unknown).
func skillsTargetDir(set skillsSetting, req skillsRequest) (string, string, bool, error) {
	claudeDir := ""
	if strings.TrimSpace(set.userHome) != "" || set.claudeConfigDir != "" {
		claudeDir = harness.ExpandWiringPath(harness.WiringClaudeHome+"/skills", set.userHome, set.claudeConfigDir)
	}
	if req.dir != "" {
		dir, err := filepath.Abs(req.dir)
		if err != nil {
			return "", "", true, fmt.Errorf("cannot use the folder %s: %w", req.dir, err)
		}
		return dir, claudeDir, true, nil
	}
	switch strings.ToLower(strings.TrimSpace(req.harness)) {
	case "", "claude-code", "claude_code", "claude":
	default:
		return "", "", false, nil
	}
	if claudeDir == "" {
		return "", "", true, fmt.Errorf("cannot find your home folder; name a folder with --dir PATH")
	}
	return claudeDir, claudeDir, true, nil
}

// openSkillsTarget resolves the target folder once (a linked skills folder is allowed: the work then
// happens in the real folder) and opens it so that no operation can leave it.
func openSkillsTarget(dir, claudeDir string, create bool) (skillsTarget, bool, error) {
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist) && !create:
		return skillsTarget{}, false, nil
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return skillsTarget{}, false, fmt.Errorf("could not make the folder %s: %w", dir, err)
		}
	case err != nil:
		return skillsTarget{}, false, fmt.Errorf("could not look at the folder %s: %w", dir, err)
	case !info.IsDir():
		return skillsTarget{}, false, fmt.Errorf("%s is a file, not a folder", dir)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return skillsTarget{}, false, fmt.Errorf("could not look at the folder %s: %w", dir, err)
	}
	root, err := os.OpenRoot(real)
	if err != nil {
		return skillsTarget{}, false, fmt.Errorf("could not open the folder %s: %w", dir, err)
	}
	target := skillsTarget{root: root, dir: dir}
	if claudeDir != "" {
		if claudeReal, err := filepath.EvalSymlinks(claudeDir); err == nil && claudeReal == real {
			target.claude = true
		}
	}
	return target, true, nil
}

// lockSkillsTarget holds an exclusive lock on the target folder for the whole run, so two runs at once
// cannot lose each other's records. The lock goes away by itself when the process ends.
func lockSkillsTarget(target skillsTarget, wait time.Duration) (func(), error) {
	deadline := time.Now().Add(wait)
	for {
		if info, err := target.root.Lstat(skillsLockName); err == nil && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not Compound's lock file (it is not a plain file); Compound changed nothing. Move it away, then run this again", filepath.Join(target.dir, skillsLockName))
		}
		file, err := target.root.OpenFile(skillsLockName, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o644)
		if err != nil {
			return nil, fmt.Errorf("could not make the lock file %s: %w", filepath.Join(target.dir, skillsLockName), err)
		}
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			held, statErr := file.Stat()
			now, lstatErr := target.root.Lstat(skillsLockName)
			if statErr == nil && lstatErr == nil && os.SameFile(held, now) {
				return func() {
					// A waiting run notices the file is gone and takes a new one, so the lock never stays behind.
					_ = target.root.Remove(skillsLockName)
					_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
					_ = file.Close()
				}, nil
			}
			_ = file.Close()
			continue
		}
		_ = file.Close()
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("could not lock the folder %s: %w", target.dir, err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("another compound skills run is changing %s right now, so this one changed nothing. Wait for it to end, then run this again", target.dir)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// skillPathCheck looks at every folder from the skill folder down to the parent of rel without following
// links. blocked names the first part that is there but is not a real folder; missing lists the folders
// that are not there yet, the shallowest first.
func skillPathCheck(root *os.Root, rel string) (missing []string, blocked string, err error) {
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		part := strings.Join(parts[:i], "/")
		if len(missing) > 0 {
			missing = append(missing, part)
			continue
		}
		info, err := root.Lstat(part)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			missing = append(missing, part)
		case err != nil:
			return nil, "", err
		case !info.IsDir():
			return nil, part, nil
		}
	}
	return missing, "", nil
}

// isRealFolder says whether dir and every folder above it inside the target are real folders, not links.
func isRealFolder(root *os.Root, dir string) bool {
	missing, blocked, err := skillPathCheck(root, dir+"/-")
	return err == nil && blocked == "" && len(missing) == 0
}

type skillFileState int

const (
	skillFileAbsent skillFileState = iota
	skillFileRegular
	skillFileOther
)

func readSkillFile(root *os.Root, rel string) (skillFileState, []byte, error) {
	info, err := root.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return skillFileAbsent, nil, nil
	}
	if err != nil {
		return skillFileOther, nil, err
	}
	if !info.Mode().IsRegular() {
		return skillFileOther, nil, nil
	}
	body, err := root.ReadFile(rel)
	if err != nil {
		return skillFileOther, nil, err
	}
	return skillFileRegular, body, nil
}

func skillTempName(rel string) string {
	return skillsTempPrefix + sha256Hex([]byte(rel))[:16]
}

// writeSkillFile writes through a temporary file at the top of the target whose name follows from rel,
// so the pending record saved before it proves the temporary file is Compound's too.
func writeSkillFile(root *os.Root, rel string, body []byte, mode os.FileMode) error {
	tmp := skillTempName(rel)
	if err := removeOwnTemp(root, tmp); err != nil {
		return err
	}
	file, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, mode)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(body)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	if err := root.Rename(tmp, rel); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	return nil
}

func removeOwnTemp(root *os.Root, tmp string) error {
	info, err := root.Lstat(tmp)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is in the way and is not a plain file", tmp)
	}
	return root.Remove(tmp)
}

func bundleFileMode(set skillsSetting, fsys fs.FS, name string) os.FileMode {
	if info, err := fs.Stat(fsys, name); err == nil && info.Mode().Perm()&0o111 != 0 {
		return 0o755
	}
	if set.executable != nil && set.executable(name) {
		return 0o755
	}
	return 0o644
}

type skillFilePlan struct {
	rel   string
	want  []byte
	mode  os.FileMode
	prior string
}

// skillManifestView holds the manifest lines that belong to one bundle and pass every check.
type skillManifestView struct {
	files   map[string][]string
	dirs    map[string][]string
	ignored []string
}

func viewSkillsManifest(manifest skillsManifest, bundle skillBundle) skillManifestView {
	view := skillManifestView{files: map[string][]string{}, dirs: map[string][]string{}}
	known := map[string]bool{}
	for _, skill := range bundle.skills {
		known[skill.name] = true
	}
	for rel, entry := range manifest.Files {
		if entry.Bundle != bundle.name {
			continue
		}
		if !known[entry.Skill] || !safeManifestPath(rel, entry.Skill) {
			view.ignored = append(view.ignored, rel)
			continue
		}
		view.files[entry.Skill] = append(view.files[entry.Skill], rel)
	}
	for rel, entry := range manifest.Dirs {
		if entry.Bundle != bundle.name {
			continue
		}
		if !known[entry.Skill] || (rel != entry.Skill && !safeManifestPath(rel, entry.Skill)) || strings.ContainsAny(entry.Skill, `/\`) {
			view.ignored = append(view.ignored, rel+"/")
			continue
		}
		view.dirs[entry.Skill] = append(view.dirs[entry.Skill], rel)
	}
	for _, list := range view.files {
		sort.Strings(list)
	}
	for _, list := range view.dirs {
		sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	}
	sort.Strings(view.ignored)
	return view
}

func reportIgnoredLines(view skillManifestView, target skillsTarget, bundle string, stdout io.Writer) {
	for _, rel := range view.ignored {
		fmt.Fprintf(stdout, "  %-10s %s: this line of %s does not name a file of %s; nothing was done with it\n", "ignored", rel, filepath.Join(target.dir, skillsManifestName), bundle)
	}
}

func installSkillBundle(bundle skillBundle, set skillsSetting, target skillsTarget, req skillsRequest, stdout, stderr io.Writer) int {
	root := target.root
	manifest, err := loadSkillsManifest(target)
	if err != nil {
		fmt.Fprintf(stderr, "compound skills: %v\n", err)
		return 1
	}
	view := viewSkillsManifest(manifest, bundle)
	reportIgnoredLines(view, target, bundle.name, stdout)
	code := 0
	var changed, unchanged int
	for _, skill := range bundle.skills {
		shown := filepath.Join(target.dir, skill.name)
		owns := len(view.files[skill.name]) > 0 || len(view.dirs[skill.name]) > 0
		info, err := root.Lstat(skill.name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			fmt.Fprintf(stderr, "compound skills: could not look at %s: %v\n", shown, err)
			return 1
		case info.Mode()&fs.ModeSymlink != 0:
			fmt.Fprintf(stdout, "  %-10s %s: %s is a link you made; Compound touched nothing behind it%s\n", "skipped", skill.name, shown, skillLinkNote(set.bundles, bundle, skill.name))
			code = 1
			continue
		case !info.IsDir() || !owns:
			fmt.Fprintf(stdout, "  %-10s %s: %s already exists and Compound did not make it; left as it is%s\n", "skipped", skill.name, shown, skillLinkNote(set.bundles, bundle, skill.name))
			code = 1
			continue
		}
		var plans []skillFilePlan
		var mkdirs, foreign, userChanged []string
		var clearPending []string
		blocked := ""
		continued := false
		for _, file := range skill.files {
			rel := skill.name + "/" + file
			want, err := fs.ReadFile(set.bundles, path.Join(skill.root, file))
			if err != nil {
				fmt.Fprintf(stderr, "compound skills: this program's copy of %s cannot be read: %v\n", rel, err)
				return 1
			}
			missing, linked, err := skillPathCheck(root, rel)
			if err != nil {
				fmt.Fprintf(stderr, "compound skills: could not look at %s: %v\n", filepath.Join(target.dir, filepath.FromSlash(rel)), err)
				return 1
			}
			if linked != "" {
				blocked = linked
				break
			}
			for _, dir := range missing {
				if !slices.Contains(mkdirs, dir) {
					mkdirs = append(mkdirs, dir)
				}
			}
			state, current, err := readSkillFile(root, rel)
			if err != nil {
				fmt.Fprintf(stderr, "compound skills: could not read %s: %v\n", filepath.Join(target.dir, filepath.FromSlash(rel)), err)
				return 1
			}
			entry, owned := manifest.Files[rel]
			owned = owned && entry.Bundle == bundle.name && entry.Skill == skill.name
			if owned && entry.Pending {
				continued = true
			}
			plan := skillFilePlan{rel: rel, want: want, mode: bundleFileMode(set, set.bundles, path.Join(skill.root, file))}
			switch {
			case state == skillFileAbsent:
				plans = append(plans, plan)
			case state == skillFileOther || !owned:
				foreign = append(foreign, filepath.Join(target.dir, filepath.FromSlash(rel)))
			case !ownedBytes(entry, current):
				userChanged = append(userChanged, file)
			case bytes.Equal(current, want):
				if entry.Pending {
					clearPending = append(clearPending, rel)
				}
			default:
				plan.prior = sha256Hex(current)
				plans = append(plans, plan)
			}
		}
		if blocked != "" {
			fmt.Fprintf(stdout, "  %-10s %s: %s is a link or a file you put there; Compound touched nothing in this skill%s\n", "skipped", skill.name, filepath.Join(target.dir, filepath.FromSlash(blocked)), skillLinkNote(set.bundles, bundle, skill.name))
			code = 1
			continue
		}
		if len(foreign) > 0 {
			fmt.Fprintf(stdout, "  %-10s %s: %s was not written by Compound; left as it is%s\n", "skipped", skill.name, foreign[0], skillLinkNote(set.bundles, bundle, skill.name))
			code = 1
			continue
		}
		if len(plans) > 0 || len(mkdirs) > 0 {
			if manifest.Dirs == nil {
				manifest.Dirs = map[string]skillsManifestDir{}
			}
			for _, dir := range mkdirs {
				manifest.Dirs[dir] = skillsManifestDir{Bundle: bundle.name, Skill: skill.name}
			}
			for _, plan := range plans {
				manifest.Files[plan.rel] = skillsManifestFile{Bundle: bundle.name, Skill: skill.name, SHA256: sha256Hex(plan.want), Pending: true, Prior: plan.prior}
			}
			if err := saveSkillsManifest(target, manifest); err != nil {
				fmt.Fprintf(stderr, "compound skills: could not save the list of installed files (%s): %v. %s was not written\n", filepath.Join(target.dir, skillsManifestName), err, skill.name)
				return 1
			}
			if skillsStop("intent " + skill.name) {
				return 1
			}
			for _, dir := range mkdirs {
				if err := root.Mkdir(dir, 0o755); err != nil {
					fmt.Fprintf(stderr, "compound skills: could not make the folder %s: %v\n", filepath.Join(target.dir, filepath.FromSlash(dir)), err)
					return 1
				}
				if skillsStop("mkdir " + dir) {
					return 1
				}
			}
			for _, plan := range plans {
				if err := writeSkillFile(root, plan.rel, plan.want, plan.mode); err != nil {
					fmt.Fprintf(stderr, "compound skills: could not write %s: %v. What was written so far is recorded; run the same command again to finish\n", filepath.Join(target.dir, filepath.FromSlash(plan.rel)), err)
					return 1
				}
				if skillsStop("write " + plan.rel) {
					return 1
				}
			}
		}
		for _, plan := range plans {
			clearPending = append(clearPending, plan.rel)
		}
		if len(clearPending) > 0 {
			for _, rel := range clearPending {
				entry := manifest.Files[rel]
				entry.Pending, entry.Prior = false, ""
				manifest.Files[rel] = entry
			}
			if err := saveSkillsManifest(target, manifest); err != nil {
				fmt.Fprintf(stderr, "compound skills: could not save the list of installed files (%s): %v. Run the same command again to finish\n", filepath.Join(target.dir, skillsManifestName), err)
				return 1
			}
			if skillsStop("done " + skill.name) {
				return 1
			}
		}
		status := "unchanged"
		switch {
		case continued && len(plans) > 0:
			status = "finished"
		case len(plans) > 0 && slices.Contains(mkdirs, skill.name):
			status = "added"
		case len(plans) > 0:
			status = "updated"
		case len(userChanged) > 0:
			status = "kept"
		}
		if len(plans) > 0 {
			changed++
		} else {
			unchanged++
		}
		line := fmt.Sprintf("  %-10s %s", status, skill.name)
		switch {
		case len(userChanged) > 0:
			line += fmt.Sprintf(": you changed %s after it was installed; left as it is", strings.Join(userChanged, ", "))
		case status == "finished":
			line += ": an earlier install stopped part way; Compound wrote the rest"
		}
		fmt.Fprintln(stdout, line)
	}
	switch {
	case code != 0:
		fmt.Fprintf(stdout, "Next: move or rename what was skipped, then run again: compound skills install %s%s\n", bundle.name, skillsDirFlag(req))
	case changed == 0:
		fmt.Fprintf(stdout, "Nothing changed: %s is already installed in %s. To take it out: compound skills remove %s%s\n", bundle.name, target.dir, bundle.name, skillsDirFlag(req))
	case target.claude:
		fmt.Fprintf(stdout, "Done: %s in %s. Next: start a new Claude Code session; each skill loads when a task matches it.\n", skillCount(changed+unchanged), target.dir)
	default:
		fmt.Fprintf(stdout, "Done: %s in %s. Next: point your agent at that folder, or copy the skill folders where its documentation says.\n", skillCount(changed+unchanged), target.dir)
	}
	return code
}

// ownedBytes says whether current is what Compound wrote: the recorded bytes, or, while a write was
// pending, the bytes Compound had written before it.
func ownedBytes(entry skillsManifestFile, current []byte) bool {
	sum := sha256Hex(current)
	return sum == entry.SHA256 || (entry.Pending && entry.Prior != "" && sum == entry.Prior)
}

var skillLinkPattern = regexp.MustCompile(`\]\(\.\./([^/)]+)/`)

// skillLinkNote names the other skills of the bundle that link to a skipped skill: they now open the
// person's own folder of that name.
func skillLinkNote(fsys fs.FS, bundle skillBundle, name string) string {
	var linkers []string
	for _, skill := range bundle.skills {
		if skill.name == name {
			continue
		}
		for _, file := range skill.files {
			body, err := fs.ReadFile(fsys, path.Join(skill.root, file))
			if err != nil {
				continue
			}
			found := false
			for _, match := range skillLinkPattern.FindAllStringSubmatch(string(body), -1) {
				if match[1] == name {
					found = true
				}
			}
			if found {
				linkers = append(linkers, skill.name)
				break
			}
		}
	}
	if len(linkers) == 0 {
		return ""
	}
	return fmt.Sprintf(". The other skills of this bundle that link to %s (%s) will open your own %s folder instead", name, strings.Join(linkers, ", "), name)
}

func removeSkillBundle(bundle skillBundle, target skillsTarget, stdout, stderr io.Writer) int {
	root := target.root
	manifest, err := loadSkillsManifest(target)
	if err != nil {
		fmt.Fprintf(stderr, "compound skills: %v\n", err)
		return 1
	}
	view := viewSkillsManifest(manifest, bundle)
	reportIgnoredLines(view, target, bundle.name, stdout)
	code := 0
	removedSkills := 0
	for _, skill := range bundle.skills {
		name := skill.name
		shown := filepath.Join(target.dir, name)
		rels, dirs := view.files[name], view.dirs[name]
		info, err := root.Lstat(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			for _, rel := range rels {
				delete(manifest.Files, rel)
			}
			for _, dir := range dirs {
				delete(manifest.Dirs, dir)
			}
			if err := saveSkillsManifest(target, manifest); err != nil {
				fmt.Fprintf(stderr, "compound skills: could not save the list of installed files (%s): %v\n", filepath.Join(target.dir, skillsManifestName), err)
				return 1
			}
			fmt.Fprintf(stdout, "  %-10s %s\n", "not there", name)
			continue
		case err != nil:
			fmt.Fprintf(stdout, "  %-10s %s: could not look at %s: %v; left as it is\n", "error", name, shown, err)
			code = 1
			continue
		case info.Mode()&fs.ModeSymlink != 0:
			fmt.Fprintf(stdout, "  %-10s %s: %s is a link you made; Compound touched nothing behind it\n", "skipped", name, shown)
			continue
		case !info.IsDir() || (len(rels) == 0 && len(dirs) == 0):
			fmt.Fprintf(stdout, "  %-10s %s: Compound did not install %s; left as it is\n", "skipped", name, shown)
			continue
		}
		blocked := ""
		for _, rel := range rels {
			if _, linked, err := skillPathCheck(root, rel); err != nil {
				fmt.Fprintf(stdout, "  %-10s %s: could not look at %s: %v; left as it is\n", "error", name, filepath.Join(target.dir, filepath.FromSlash(rel)), err)
				return 1
			} else if linked != "" {
				blocked = linked
				break
			}
		}
		if blocked != "" {
			fmt.Fprintf(stdout, "  %-10s %s: %s is a link or a file you put there; Compound touched nothing in this skill\n", "skipped", name, filepath.Join(target.dir, filepath.FromSlash(blocked)))
			continue
		}
		var kept []string
		removed := 0
		for _, rel := range rels {
			entry := manifest.Files[rel]
			if entry.Pending {
				if err := removeOwnTemp(root, skillTempName(rel)); err != nil {
					fmt.Fprintf(stderr, "compound skills: could not take out a half-written copy of %s: %v\n", rel, err)
					return 1
				}
			}
			state, current, err := readSkillFile(root, rel)
			if err != nil {
				fmt.Fprintf(stderr, "compound skills: could not read %s: %v\n", filepath.Join(target.dir, filepath.FromSlash(rel)), err)
				return 1
			}
			switch {
			case state == skillFileAbsent:
				delete(manifest.Files, rel)
			case state == skillFileOther || !ownedBytes(entry, current):
				kept = append(kept, strings.TrimPrefix(rel, name+"/"))
			default:
				if err := root.Remove(rel); err != nil {
					fmt.Fprintf(stderr, "compound skills: could not delete %s: %v\n", filepath.Join(target.dir, filepath.FromSlash(rel)), err)
					saveSkillsManifestOrReport(target, manifest, stderr)
					return 1
				}
				delete(manifest.Files, rel)
				removed++
			}
		}
		for _, dir := range dirs {
			if !isRealFolder(root, dir) {
				delete(manifest.Dirs, dir)
				continue
			}
			if root.Remove(dir) == nil {
				delete(manifest.Dirs, dir)
				removed++
			}
		}
		if err := saveSkillsManifest(target, manifest); err != nil {
			fmt.Fprintf(stderr, "compound skills: could not save the list of installed files (%s): %v\n", filepath.Join(target.dir, skillsManifestName), err)
			return 1
		}
		_, folderErr := root.Lstat(name)
		switch {
		case len(kept) > 0:
			fmt.Fprintf(stdout, "  %-10s %s: you changed %s after it was installed; left as it is\n", "kept", name, strings.Join(kept, ", "))
		case removed == 0 && folderErr != nil:
			fmt.Fprintf(stdout, "  %-10s %s\n", "not there", name)
		case removed == 0:
			fmt.Fprintf(stdout, "  %-10s %s: Compound's files are already gone; %s holds only files Compound did not write\n", "skipped", name, shown)
		case folderErr == nil:
			removedSkills++
			fmt.Fprintf(stdout, "  %-10s %s: the folder stays because it holds files Compound did not write\n", "removed", name)
		default:
			removedSkills++
			fmt.Fprintf(stdout, "  %-10s %s\n", "removed", name)
		}
	}
	switch {
	case removedSkills == 0:
		fmt.Fprintf(stdout, "Nothing removed: Compound has no unchanged files of %s in %s.\n", bundle.name, target.dir)
	case target.claude:
		fmt.Fprintf(stdout, "Done: removed %s of %s from %s. Next: start a new Claude Code session so it stops loading them.\n", skillCount(removedSkills), bundle.name, target.dir)
	default:
		fmt.Fprintf(stdout, "Done: removed %s of %s from %s.\n", skillCount(removedSkills), bundle.name, target.dir)
	}
	return code
}

func skillCount(n int) string {
	if n == 1 {
		return "1 skill"
	}
	return fmt.Sprintf("%d skills", n)
}

var shellSafeWord = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,~-]+$`)

func skillsShellWord(word string) string {
	if shellSafeWord.MatchString(word) {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

func skillsDirFlag(req skillsRequest) string {
	if req.dir == "" {
		return ""
	}
	return " --dir " + skillsShellWord(req.dir)
}

func safeManifestPath(rel, skill string) bool {
	if rel == "" || skill == "" || path.IsAbs(rel) || path.Clean(rel) != rel || strings.ContainsAny(rel, `\`) || strings.ContainsAny(skill, `/\`) {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." || part == "." || part == "" {
			return false
		}
	}
	return strings.HasPrefix(rel, skill+"/") && rel != skillsManifestName
}

func sha256Hex(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func loadSkillsManifest(target skillsTarget) (skillsManifest, error) {
	shown := filepath.Join(target.dir, skillsManifestName)
	manifest := skillsManifest{Schema: skillsManifestSchema, Files: map[string]skillsManifestFile{}}
	info, err := target.root.Lstat(skillsManifestName)
	if errors.Is(err, fs.ErrNotExist) {
		return manifest, nil
	}
	if err != nil {
		return manifest, fmt.Errorf("could not look at the list of installed files (%s): %v; nothing was changed", shown, err)
	}
	notOurs := fmt.Errorf("%s is not Compound's list of installed skill files, so Compound changed nothing. If it is yours, move it away and run this again", shown)
	if !info.Mode().IsRegular() {
		return manifest, notOurs
	}
	body, err := target.root.ReadFile(skillsManifestName)
	if err != nil {
		return manifest, fmt.Errorf("could not read the list of installed files (%s): %v; nothing was changed", shown, err)
	}
	var head map[string]json.RawMessage
	if err := json.Unmarshal(body, &head); err != nil || head == nil {
		return manifest, notOurs
	}
	var schema string
	if err := json.Unmarshal(head["schema"], &schema); err != nil || schema != skillsManifestSchema {
		return manifest, notOurs
	}
	var read skillsManifest
	if err := json.Unmarshal(body, &read); err != nil {
		return manifest, notOurs
	}
	if read.Files == nil {
		read.Files = map[string]skillsManifestFile{}
	}
	return read, nil
}

func saveSkillsManifest(target skillsTarget, manifest skillsManifest) error {
	if len(manifest.Files) == 0 && len(manifest.Dirs) == 0 {
		info, err := target.root.Lstat(skillsManifestName)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a plain file", skillsManifestName)
		}
		return target.root.Remove(skillsManifestName)
	}
	manifest.Schema = skillsManifestSchema
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	var suffix [8]byte
	_, _ = rand.Read(suffix[:])
	tmp := skillsManifestName + "." + hex.EncodeToString(suffix[:])
	file, err := target.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(body, '\n'))
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		_ = target.root.Remove(tmp)
		return err
	}
	if err := target.root.Rename(tmp, skillsManifestName); err != nil {
		_ = target.root.Remove(tmp)
		return err
	}
	return nil
}

func saveSkillsManifestOrReport(target skillsTarget, manifest skillsManifest, stderr io.Writer) {
	if err := saveSkillsManifest(target, manifest); err != nil {
		fmt.Fprintf(stderr, "compound skills: could not save the list of installed files (%s): %v\n", filepath.Join(target.dir, skillsManifestName), err)
	}
}
