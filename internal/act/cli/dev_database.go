package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"compound/internal/act"
	"compound/internal/envelope"
	"compound/internal/home"
	"compound/internal/mem"
	"compound/internal/policy"
)

func DevDatabaseUsage() string {
	return "compound act dev-database --project P [--extra NAME]... [--env-file PATH] --work W [--confirm] [--service S --remote-host RH [--remote-user U] [--remote-port N] --db-host H [--db-port N]] [--home P] [--json]"
}

var devDatabaseRunner act.RemoteRunner

type devDatabaseSettings struct {
	Service    string `json:"service"`
	RemoteHost string `json:"remote_host"`
	RemoteUser string `json:"remote_user"`
	RemotePort int    `json:"remote_port"`
	DBHost     string `json:"db_host"`
	DBPort     int    `json:"db_port"`
}

func loadDevDatabaseSettings(homePath string) (devDatabaseSettings, error) {
	var s devDatabaseSettings
	data, err := os.ReadFile(filepath.Join(homePath, "config", "dev-databases.json"))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, fmt.Errorf("config/dev-databases.json: %w", err)
	}
	return s, nil
}

type devArgs struct {
	values map[string][]string
	bools  map[string]bool
}

var (
	devValueFlags = map[string]bool{"--project": true, "--extra": true, "--env-file": true, "--work": true, "--service": true, "--remote-host": true,
		"--remote-user": true, "--remote-port": true, "--db-host": true, "--db-port": true, "--home": true, "--capability": true}
	devBoolFlags = map[string]bool{"--confirm": true, "--json": true}
)

func parseDevArgs(args []string) (devArgs, error) {
	a := devArgs{values: map[string][]string{}, bools: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(args[i], "=")
		switch {
		case devBoolFlags[name] && !inline:
			a.bools[name] = true
		case devValueFlags[name]:
			if !inline {
				if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
					return a, fmt.Errorf("%s needs a value", name)
				}
				i++
				value = args[i]
			}
			if name != "--extra" && len(a.values[name]) > 0 {
				return a, fmt.Errorf("%s given twice", name)
			}
			a.values[name] = append(a.values[name], value)
		default:
			return a, fmt.Errorf("unknown flag %q; this verb only creates", args[i])
		}
	}
	return a, nil
}

func (a devArgs) get(name string) string {
	if v := a.values[name]; len(v) > 0 {
		return strings.TrimSpace(v[0])
	}
	return ""
}

func envFileTrackable(path string) (bool, error) {
	dir := filepath.Dir(path)
	if err := exec.Command("git", "-C", dir, "rev-parse", "--is-inside-work-tree").Run(); err != nil {
		return false, nil
	}
	err := exec.Command("git", "-C", dir, "check-ignore", "-q", filepath.Base(path)).Run()
	if err == nil {
		return false, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return true, nil
	}
	return false, fmt.Errorf("git check-ignore %s: %w", path, err)
}

func governedDevDatabaseIntent(workID, capability string, target envelope.ActionTarget, req act.DevDatabaseRequest, now time.Time) envelope.ActionIntent {
	dbs := strings.Join(req.Databases(), ", ")
	return envelope.ActionIntent{
		Header: envelope.Header{
			SchemaVersion: envelope.SVActionIntent,
			ID:            devIDFor("act_", workID, capability, target.Path, target.ID, dbs),
			CreatedAt:     now.UTC().Format(time.RFC3339),
			Producer:      envelope.Producer{Kind: "cli", Name: "compound"},
			IDs:           envelope.IDs{WorkID: workID},
			Authority:     envelope.Authority{SourceClass: "runtime", Status: "current"},
			Privacy:       "private",
			Risk:          "tier1",
			EvidenceRefs:  []string{},
			Uncertainty:   envelope.Uncertainty{Level: "known"},
		},
		Actor:         "operator",
		Capability:    capability,
		Action:        "create_dev_database",
		Target:        target,
		MutationClass: "external_side_effect",
		Reversibility: "easy",
		BlastRadius:   "local",
		Preview:       fmt.Sprintf("create dev database(s) %s owned by login %s in group %s on %s", dbs, target.ID, act.DevDatabaseGroup, target.Path),
		RollbackPlan:  fmt.Sprintf("drop the databases owned by %s that the pre-image does not list, and the login itself if the pre-image shows it did not exist (restore the captured pre-image)", target.ID),
	}
}

func RunDevDatabase(args []string, stdout, stderr io.Writer) int {
	opts, err := parseDevArgs(args)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		fmt.Fprintln(stderr, "usage: "+DevDatabaseUsage())
		return 2
	}
	homePath, err := home.Resolve(opts.get("--home"))
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	settings, err := loadDevDatabaseSettings(homePath)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	pick := func(flag, fallback string) string {
		if v := opts.get(flag); v != "" {
			return v
		}
		return fallback
	}
	pickInt := func(flag string, fallback int) (int, error) {
		if opts.get(flag) == "" {
			return fallback, nil
		}
		return strconv.Atoi(opts.get(flag))
	}
	req := act.DevDatabaseRequest{Project: opts.get("--project"), Extras: opts.values["--extra"]}
	service := pick("--service", settings.Service)
	remoteHost := pick("--remote-host", settings.RemoteHost)
	dbHost := pick("--db-host", firstNonEmpty(settings.DBHost, remoteHost))
	remotePort, errA := pickInt("--remote-port", settings.RemotePort)
	dbPort, errB := pickInt("--db-port", settings.DBPort)
	if errA != nil || errB != nil {
		fmt.Fprintln(stderr, "error: --remote-port and --db-port must be integers")
		return 2
	}
	if req.Project == "" || service == "" || remoteHost == "" || dbHost == "" {
		fmt.Fprintln(stderr, "usage: "+DevDatabaseUsage())
		fmt.Fprintln(stderr, "--service, --remote-host and --db-host may come from <home>/config/dev-databases.json")
		return 2
	}
	if err := req.Validate(); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	envFile := opts.get("--env-file")
	if envFile != "" {
		if envFile, err = filepath.Abs(envFile); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 2
		}
		trackable, err := envFileTrackable(envFile)
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		if trackable {
			fmt.Fprintf(stderr, "error: %s is not ignored by git; a password written there could be committed. Add it to .gitignore or omit --env-file\n", envFile)
			return 2
		}
	}
	slug, err := resolveService(homePath, service)
	if err != nil {
		fmt.Fprintf(stderr, "refused: --service %q does not name a service this home knows, so nothing was minted and no remote call was made: %v\n", service, err)
		return 1
	}
	capability := pick("--capability", act.DevDatabaseCapability)
	cfg := act.DevDatabaseConfig{ClientHost: dbHost, ClientPort: dbPort, CustodyDir: filepath.Join(homePath, "secrets", "dev-databases")}
	target := envelope.ActionTarget{Kind: act.DevDatabaseKind, ID: req.Role(), Path: cfg.TargetPath()}
	endpoint := act.RemoteEndpoint{User: pick("--remote-user", settings.RemoteUser), Host: remoteHost, Port: remotePort}
	adapter := act.NewDevDatabaseAdapter(devDatabaseRunner, endpoint, cfg)
	policyCfg, _, err := policy.LoadConfig(homePath)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	now := time.Now()
	asJSON := opts.bools["--json"]
	work := opts.get("--work")
	if !opts.bools["--confirm"] {
		ai := governedDevDatabaseIntent(firstNonEmpty(work, "work_dryrun"), capability, target, req, now)
		pd := policy.Evaluate(ai, policyCfg, now)
		preview := map[string]any{"mode": "dry-run", "service": slug, "target": target.Path, "login": req.Role(),
			"databases": req.Databases(), "policy": pd.Outcome, "allowed": policy.Allowed(pd), "custody": cfg.CustodyPath(req.Project)}
		if asJSON {
			return encodeOrFail(stdout, preview)
		}
		fmt.Fprintf(stdout, "# act dev-database (dry run: nothing sent to %s)\n- login %s, databases %s on %s\n- policy: %s (allowed=%t)\n- password custody: %s\n- add --confirm --work W to create\n",
			remoteHost, req.Role(), strings.Join(req.Databases(), ", "), target.Path, pd.Outcome, policy.Allowed(pd), cfg.CustodyPath(req.Project))
		return 0
	}
	if work == "" {
		fmt.Fprintln(stderr, "error: --work W is required for --confirm (a governed act belongs to a work)")
		return 2
	}
	store, err := act.NewArtifactStore(homePath)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	ai := governedDevDatabaseIntent(work, capability, target, req, now)
	pd := policy.Evaluate(ai, policyCfg, now)
	if !policy.Allowed(pd) {
		fmt.Fprintf(stderr, "refused: no standing grant allows %s on %s (policy %s: %s); nothing was sent to the server\n", capability, target.Path, pd.Outcome, strings.Join(pd.Reasons, "; "))
		fmt.Fprintf(stderr, "  compound policy standing-grants-authority --json   # grants in this home\n  compound policy import-standing-grants <grants.yaml>   # add one for %s, class external_side_effect, target %s\n", capability, target.Path)
		return 1
	}
	res, err := act.Execute(store, adapter, ai, pd, act.DevDatabaseForwardValue(req), now)
	if err != nil {
		fmt.Fprintf(stderr, "refused: %v\n", err)
		return 1
	}
	custody := cfg.CustodyPath(req.Project)
	values, _, err := act.ReadDevDatabaseCustody(custody)
	if err != nil {
		fmt.Fprintf(stderr, "error: created, but custody %s is unreadable: %v\n", custody, err)
		return 1
	}
	var keys []string
	for _, db := range req.Databases() {
		keys = append(keys, req.EnvKey(db))
	}
	backup := ""
	if envFile != "" {
		backupPath := filepath.Join(cfg.CustodyDir, req.Project+"."+strings.TrimPrefix(filepath.Base(envFile), ".")+".before-"+now.UTC().Format("20060102T150405Z"))
		if backup, err = act.MergeEnvFile(envFile, backupPath, values, keys); err != nil {
			fmt.Fprintf(stderr, "error: created, but writing %s failed: %v (the URLs are in %s)\n", envFile, err, custody)
			return 1
		}
	}
	out := map[string]any{"mode": "confirmed", "login": req.Role(), "databases": req.Databases(), "target": target.Path,
		"receipt_id": res.Receipt.ID, "transition_id": res.Transition.ID, "pre_image_ref": res.PreImageRef, "post_image_ref": res.PostImageRef,
		"custody": custody, "env_keys": keys, "env_file": envFile, "env_backup": backup}
	if asJSON {
		return encodeOrFail(stdout, out)
	}
	fmt.Fprintf(stdout, "# act dev-database (created through the governed seam)\n- login %s owns %s on %s; it can open only %s* databases\n- receipt=%s transition=%s\n- URLs (%s) in %s\n",
		req.Role(), strings.Join(req.Databases(), ", "), target.Path, act.DevDatabasePrefix, res.Receipt.ID, res.Transition.ID, strings.Join(keys, ", "), custody)
	if envFile != "" {
		fmt.Fprintf(stdout, "- written into %s (previous copy: %s)\n", envFile, firstNonEmpty(backup, "none, file was new"))
	} else {
		fmt.Fprintf(stdout, "- load them with: set -a; . %s; set +a\n", custody)
	}
	return 0
}

func encodeOrFail(stdout io.Writer, v any) int {
	if err := json.NewEncoder(stdout).Encode(v); err != nil {
		fmt.Fprintln(stdout, "error:", err)
		return 1
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func devIDFor(prefix string, parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return prefix + hex.EncodeToString(sum[:])[:12]
}

func resolveService(homePath, token string) (string, error) {
	store, err := mem.OpenReadOnly(homePath)
	if err != nil {
		return "", fmt.Errorf("service registry unavailable (%v)", err)
	}
	res, err := store.ResolveEntity(token)
	if err != nil {
		return "", err
	}
	if res.Status != "resolved" || !strings.HasPrefix(res.Slug, "service:") {
		return "", fmt.Errorf("%q did not resolve to a service (status=%s)", token, res.Status)
	}
	return res.Slug, nil
}
