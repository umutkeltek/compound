package policy

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	homepkg "compound/internal/home"
	"compound/internal/runattempt"
)

const storeLendUsage = "usage: compound policy store-lend --real <absolute asc path> [--check] -- <asc arguments>"

const StoreLendRefusedExit = 3

const storeLendDoorHarness = "os-harness-entrypoints"

var storeLendLiteral = strings.NewReplacer("$", "_", "`", "_", "*", "_", "?", "_", "[", "_", "]", "_", "{", "_", "}", "_", shellSubstitutionPlaceholder, "_")

var storeLendCredentialVerbs = map[string]bool{"token": true, "login": true, "logout": true, "switch": true, "init": true, "export-to-config": true}

var storeLendRootValueFlags = map[string]bool{"--profile": true, "--report": true, "--report-file": true}

var storeLendAPIWrites = map[string]bool{"post": true, "put": true, "patch": true, "delete": true}

var storeLendCallerEnv = []string{"TOKEN", "KEY", "ISSUER", "PROFILE", "CONFIG", "BYPASS", "COMMAND"}

type StoreLendDecision struct {
	Lend        bool   `json:"lend"`
	Route       string `json:"route"`
	Capability  string `json:"capability,omitempty"`
	Destination string `json:"destination,omitempty"`
	GrantID     string `json:"grant_id,omitempty"`
	RunAttempt  string `json:"run_attempt,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

type StoreLendDoor func() (string, error)

type storeLendRun struct {
	args     []string
	cwd      string
	cfg      Config
	door     StoreLendDoor
	real     string
	custody  string
	binaries string
	logPath  string
	check    bool
	environ  []string
	now      time.Time
	stdout   io.Writer
	stderr   io.Writer
}

func storeLendClass(args []string) (words []string, credential, steps, gated bool) {
	words = make([]string, len(args))
	for i, arg := range args {
		words[i] = storeLendLiteral.Replace(arg)
	}
	credential = storeLendMovesCredential(storeLendPositional(words))
	command := storeLendCommand(words)
	switch {
	case len(command) > 0 && command[0] == "workflow":
		steps = slices.Contains(command[1:], "run")
		gated = steps
	case len(command) > 0 && command[0] == "api":
		gated = slices.ContainsFunc(command[1:], func(word string) bool { return storeLendAPIWrites[word] })
	default:
		gated = ascMayWrite(words)
	}
	return words, credential, steps, credential || gated
}

func DecideStoreLend(args []string, cwd string, cfg Config, door StoreLendDoor, now time.Time) StoreLendDecision {
	words, credential, steps, gated := storeLendClass(args)
	if credential {
		return StoreLendDecision{Route: "refused", Capability: "app_store.credential.export",
			Reason: "asc auth would print, store or remove the App Store key; the key is lent for one command only"}
	}
	if !gated {
		return StoreLendDecision{Lend: true, Route: "ungated"}
	}
	decision := StoreLendDecision{Capability: "app_store.workflow.run"}
	if !steps {
		quoted := []string{"asc"}
		for _, word := range words {
			quoted = append(quoted, "'"+strings.ReplaceAll(word, "'", `'\''`)+"'")
		}
		monitored := MonitorToolAction(ToolActionRequest{Actor: "store-lend", Harness: "store-lend", Tool: "Bash", Cwd: cwd,
			Arguments: map[string]any{"command": strings.Join(quoted, " ")}, ToolSchemaRevision: "builtin:bash"}, cfg, now)
		decision.Capability, decision.Destination = monitored.Intent.Capability, monitored.Intent.Destination
		if monitored.Intent.MutationClass == "read" {
			decision.Lend, decision.Route = true, "preview"
			return decision
		}
		if grant := storeLendExactGrant(cfg, monitored); grant != "" {
			decision.Lend, decision.Route, decision.GrantID = true, "grant", grant
			return decision
		}
	}
	attempt, err := door()
	if err == nil && attempt != "" {
		decision.Lend, decision.Route, decision.RunAttempt = true, "door", attempt
		return decision
	}
	target := decision.Destination
	if target == "" {
		target = "an unresolved app"
	}
	decision.Route = "refused"
	decision.Reason = fmt.Sprintf("%s for %s needs an exact per-app standing grant or a running governed door (compound work advance --execute)", decision.Capability, target)
	if err != nil {
		decision.Reason += "; " + err.Error()
	}
	return decision
}

func storeLendPositional(words []string) []string {
	var positional []string
	for _, word := range words {
		if !strings.HasPrefix(word, "-") {
			positional = append(positional, strings.ToLower(word))
		}
	}
	return positional
}

func storeLendCommand(words []string) []string {
	for i := 0; i < len(words); i++ {
		word := words[i]
		if !strings.HasPrefix(word, "-") {
			return storeLendPositional(words[i:])
		}
		if storeLendRootValueFlags[strings.ToLower(word)] {
			i++
		}
	}
	return nil
}

func storeLendMovesCredential(positional []string) bool {
	for i, word := range positional {
		if word != "auth" || i > 0 && positional[i-1] == "web" {
			continue
		}
		for _, later := range positional[i+1:] {
			if storeLendCredentialVerbs[later] {
				return true
			}
		}
	}
	return false
}

func storeLendExactGrant(cfg Config, monitored MonitoredAction) string {
	if !Allowed(monitored.Decision) || monitored.Decision.StandingGrantID == "" {
		return ""
	}
	destination := monitored.Intent.Destination
	if !strings.HasPrefix(destination, "asc-app:") || strings.Contains(destination, shellVerbCatalogUnresolved) || strings.HasPrefix(destination, "asc-app:@") {
		return ""
	}
	for _, grant := range cfg.StandingGrants {
		if grant.ID == monitored.Decision.StandingGrantID && grant.Destination == destination && grant.Capability == monitored.Intent.Capability {
			return grant.ID
		}
	}
	return ""
}

func StoreLendDoorFromRunAttempt(home string, environ []string, ancestor func(workID string) error) StoreLendDoor {
	return func() (string, error) {
		id := ""
		prefix := runattempt.LaunchEnvRunAttemptID + "="
		for _, item := range environ {
			if strings.HasPrefix(item, prefix) {
				id = strings.TrimSpace(strings.TrimPrefix(item, prefix))
			}
		}
		if id == "" {
			return "", errors.New("no governed run attempt in this process")
		}
		attempt, err := runattempt.Open(home).Get(id)
		if err != nil {
			return "", fmt.Errorf("run attempt %s: %w", id, err)
		}
		if attempt.Status != runattempt.StatusRunning || attempt.Harness != storeLendDoorHarness {
			return "", fmt.Errorf("run attempt %s is %s on %s, not a running %s door", id, attempt.Status, attempt.Harness, storeLendDoorHarness)
		}
		if err := ancestor(attempt.WorkID); err != nil {
			return "", fmt.Errorf("run attempt %s: %w", id, err)
		}
		return id, nil
	}
}

func StoreLendDoorAncestor(workID string) error {
	pid := os.Getppid()
	for depth := 0; depth < 32 && pid > 1; depth++ {
		out, err := exec.Command("/bin/ps", "-o", "ppid=,args=", "-p", strconv.Itoa(pid)).Output()
		if err != nil {
			break
		}
		fields := strings.Fields(string(out))
		if len(fields) < 2 {
			break
		}
		if storeLendDoorRunner(fields[1:], workID) {
			return nil
		}
		if pid, err = strconv.Atoi(fields[0]); err != nil {
			break
		}
	}
	return fmt.Errorf("this command does not run under the door process `compound work advance %s --execute`", workID)
}

func storeLendDoorRunner(args []string, workID string) bool {
	if len(args) < 4 || filepath.Base(args[0]) != "compound" {
		return false
	}
	advance := slices.Index(args, "advance")
	return advance > 0 && args[advance-1] == "work" && advance+1 < len(args) && args[advance+1] == workID && slices.Contains(args, "--execute")
}

func StoreLendCustodyPath(home string) string {
	return filepath.Join(home, "secrets", "asc", "config.json")
}

func StoreLendBinariesPath(home string) string {
	return filepath.Join(home, "secrets", "asc", "binaries")
}

func RunStoreLendCLI(args []string, stdout, stderr io.Writer) int {
	run := storeLendRun{environ: os.Environ(), now: time.Now(), stdout: stdout, stderr: stderr}
	for len(args) > 0 && args[0] != "--" {
		switch {
		case args[0] == "--check":
			run.check = true
			args = args[1:]
		case args[0] == "--real" && len(args) > 1:
			run.real = args[1]
			args = args[2:]
		default:
			fmt.Fprintln(stderr, storeLendUsage)
			return 2
		}
	}
	if len(args) == 0 || !run.check && !filepath.IsAbs(run.real) {
		fmt.Fprintln(stderr, storeLendUsage)
		return 2
	}
	run.args = args[1:]
	var err error
	if run.cwd, err = os.Getwd(); err != nil {
		fmt.Fprintln(stderr, "STORE KEY NOT LENT: resolve cwd:", err)
		return StoreLendRefusedExit
	}
	home, err := homepkg.Resolve("")
	if err != nil {
		fmt.Fprintln(stderr, "STORE KEY NOT LENT: resolve home:", err)
		return StoreLendRefusedExit
	}
	if _, _, _, gated := storeLendClass(run.args); gated {
		if run.cfg, _, err = LoadConfig(home); err != nil {
			fmt.Fprintln(stderr, "STORE KEY NOT LENT: load policy:", err)
			return StoreLendRefusedExit
		}
	}
	run.door = StoreLendDoorFromRunAttempt(home, run.environ, StoreLendDoorAncestor)
	run.custody = StoreLendCustodyPath(home)
	run.binaries = StoreLendBinariesPath(home)
	run.logPath = filepath.Join(home, "logs", "store-lend.ndjson")
	return run.execute()
}

func (run storeLendRun) execute() int {
	decision := DecideStoreLend(run.args, run.cwd, run.cfg, run.door, run.now)
	if decision.Route != "ungated" {
		run.record(decision)
	}
	if run.check {
		out, _ := json.MarshalIndent(decision, "", "  ")
		fmt.Fprintln(run.stdout, string(out))
		if decision.Lend {
			return 0
		}
		return StoreLendRefusedExit
	}
	if !decision.Lend {
		fmt.Fprintf(run.stderr, "STORE WRITE REFUSED: %s. Nothing was sent and the App Store key was not lent.\n", decision.Reason)
		return StoreLendRefusedExit
	}
	environ, err := storeLendEnviron(run.environ, run.custody, run.binaries, run.real)
	if err != nil {
		fmt.Fprintln(run.stderr, "STORE KEY NOT LENT:", err)
		return StoreLendRefusedExit
	}
	err = syscall.Exec(run.real, append([]string{run.real}, run.args...), environ)
	fmt.Fprintf(run.stderr, "STORE KEY NOT LENT: run %s: %v\n", run.real, err)
	return StoreLendRefusedExit
}

func (run storeLendRun) record(decision StoreLendDecision) {
	line, _ := json.Marshal(struct {
		At  string `json:"at"`
		Cwd string `json:"cwd"`
		StoreLendDecision
	}{run.now.UTC().Format(time.RFC3339), run.cwd, decision})
	err := os.MkdirAll(filepath.Dir(run.logPath), 0o700)
	if err == nil {
		var file *os.File
		if file, err = os.OpenFile(run.logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			_, err = file.Write(append(line, '\n'))
			err = errors.Join(err, file.Close())
		}
	}
	if err != nil {
		fmt.Fprintln(run.stderr, "store-lend: could not record the decision:", err)
	}
}

func storeLendEnviron(environ []string, custody, binaries, real string) ([]string, error) {
	info, err := os.Stat(custody)
	if errors.Is(err, fs.ErrNotExist) {
		return environ, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read custody %s: %w", custody, err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("custody %s is readable by others (%v); run chmod 600 on it", custody, info.Mode().Perm())
	}
	if err := storeLendAllowedBinary(binaries, real); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(environ)+2)
	for _, item := range environ {
		name, _, _ := strings.Cut(item, "=")
		if !strings.HasPrefix(name, "ASC_") || !slices.ContainsFunc(storeLendCallerEnv, func(part string) bool { return strings.Contains(name, part) }) {
			out = append(out, item)
		}
	}
	return append(out, "ASC_CONFIG_PATH="+custody, "ASC_BYPASS_KEYCHAIN=1"), nil
}

func storeLendAllowedBinary(binaries, real string) error {
	resolved, err := filepath.EvalSymlinks(real)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", real, err)
	}
	file, err := os.Open(binaries)
	if err != nil {
		return fmt.Errorf("the App Store key is lent only to an asc binary listed in %s: %w", binaries, err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if listed, err := filepath.EvalSymlinks(line); err == nil && listed == resolved {
			return nil
		}
	}
	return fmt.Errorf("%s is not an asc binary listed in %s, so the App Store key is not lent to it", resolved, binaries)
}
