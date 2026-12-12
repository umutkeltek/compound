package policy

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/runattempt"
)

const storeLendSubmitWithout = "review submit --app app-without-grant --version-id v1 --build-id b1 --confirm"

func storeLendConfig(projects string) Config {
	cfg := outsideConfig(projects, nil)
	for i := range cfg.StandingGrants {
		if cfg.StandingGrants[i].ID == "grant_submit_app_with_grant" {
			cfg.StandingGrants[i].TargetPath = projects + "/sample/**"
		}
	}
	return cfg
}

func noStoreDoor() (string, error) { return "", errors.New("no governed run attempt in this process") }

func TestStoreLendDecidesOnTheConcreteCommand(t *testing.T) {
	catalogTestHome(t)
	const projects = "/srv/op/Projects"
	cfg := storeLendConfig(projects)
	door := func() (string, error) { return "ratt_door", nil }
	for _, tc := range []struct {
		name, command, route, grant string
		door                        StoreLendDoor
	}{
		{"read", "apps list", "ungated", "", noStoreDoor},
		{"read-api-filter-path", "api /v1/apps?filter[platform]=IOS", "ungated", "", noStoreDoor},
		{"read-api-fields-query", "api GET /v1/apps --query fields[apps]=name", "ungated", "", noStoreDoor},
		{"metadata-with-braces", "localizations update --version-id v1 --locale en-US --description Save{x}*", "ungated", "", noStoreDoor},
		{"web-session-login", "web auth login", "ungated", "", noStoreDoor},
		{"auth-status", "auth status", "ungated", "", noStoreDoor},
		{"api-bare-path-read", "api apps", "ungated", "", noStoreDoor},
		{"api-post-behind-query", "api --query limit=1 POST /v1/reviewSubmissions --confirm", "refused", "", noStoreDoor},
		{"submit-preview", "review submit --app app-without-grant --version-id v1 --build-id b1 --dry-run --confirm", "preview", "", noStoreDoor},
		{"workflow-behind-profile", "--profile x workflow run release", "refused", "", noStoreDoor},
		{"submit-behind-profile-api", "--profile api review submit --app app-without-grant --version-id v1 --confirm", "refused", "", noStoreDoor},
		{"granted-submit", "review submit --app app-with-grant --version-id v1 --build-id b1 --confirm", "grant", "grant_submit_app_with_grant", noStoreDoor},
		{"ungranted-submit", storeLendSubmitWithout, "refused", "", noStoreDoor},
		{"ungranted-upper-submit", "REVIEW SUBMIT --app app-without-grant --version-id v1 --confirm", "refused", "", noStoreDoor},
		{"ungranted-glob-app", "review submit --app app-with-gr* --version-id v1 --confirm", "refused", "", noStoreDoor},
		{"ungranted-release", "versions release --version-id v1 --confirm", "refused", "", noStoreDoor},
		{"api-write", "api POST /v1/reviewSubmissions --confirm", "refused", "", noStoreDoor},
		{"auth-token", "auth token --confirm", "refused", "", door},
		{"auth-token-after-flag", "auth --name other token --confirm", "refused", "", door},
		{"auth-logout", "auth logout --confirm", "refused", "", door},
		{"workflow", "workflow run --file steps.json release", "refused", "", noStoreDoor},
		{"workflow-in-door", "workflow run --file steps.json release", "door", "", door},
		{"ungranted-submit-in-door", storeLendSubmitWithout, "door", "", door},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := DecideStoreLend(strings.Fields(tc.command), projects+"/sample/lane", cfg, tc.door, envelopeNow())
			if got.Route != tc.route || got.GrantID != tc.grant || got.Lend != (tc.route != "refused") {
				t.Fatalf("got %+v, want route=%s grant=%q", got, tc.route, tc.grant)
			}
		})
	}
	got := DecideStoreLend(strings.Fields("review submit --app app-with-grant --version-id v1 --confirm"), "/elsewhere", cfg, noStoreDoor, envelopeNow())
	if got.Lend || !strings.Contains(got.Reason, "no governed run attempt") {
		t.Fatalf("granted submit outside the grant's path: %+v", got)
	}
}

func TestStoreLendDoorIsARunningGovernedAttempt(t *testing.T) {
	home := t.TempDir()
	store := runattempt.Open(home)
	now := time.Now().UTC()
	mint := func(harness string, running bool) string {
		t.Helper()
		attempt, err := store.Mint("work_store_lend", harness, harness, now)
		if err != nil {
			t.Fatal(err)
		}
		if running {
			if _, err := store.MarkRunning(attempt.ID, now); err != nil {
				t.Fatal(err)
			}
		}
		return attempt.ID
	}
	door := mint(storeLendDoorHarness, true)
	agent := mint("claude_code", true)
	pending := mint(storeLendDoorHarness, false)
	finished := mint(storeLendDoorHarness, true)
	if _, err := store.Complete(finished, runattempt.StatusSucceeded, now); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, env string
		want      bool
	}{
		{"door", door, true},
		{"agent-session", agent, false},
		{"pending", pending, false},
		{"finished", finished, false},
		{"unknown", "ratt_20261212T000000Z_00000000", false},
		{"none", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			environ := []string{"PATH=/usr/bin"}
			if tc.env != "" {
				environ = append(environ, runattempt.LaunchEnvRunAttemptID+"="+tc.env)
			}
			id, err := StoreLendDoorFromRunAttempt(home, environ, func(workID string) error {
				if workID != "work_store_lend" {
					t.Fatalf("ancestor asked for %q", workID)
				}
				return nil
			})()
			if (err == nil && id == tc.env) != tc.want {
				t.Fatalf("id=%q err=%v want door=%v", id, err, tc.want)
			}
		})
	}
	environ := []string{runattempt.LaunchEnvRunAttemptID + "=" + door}
	if id, err := StoreLendDoorFromRunAttempt(home, environ, func(string) error { return errors.New("not under the door") })(); err == nil || id != "" {
		t.Fatalf("a copied run attempt id outside the door process was accepted: id=%q", id)
	}
}

func TestStoreLendDoorRunnerIsTheWorkAdvanceProcess(t *testing.T) {
	for _, tc := range []struct {
		args string
		want bool
	}{
		{"compound work advance work_x --to running --by a --execute --harness os-harness-entrypoints -- /bin/zsh s.sh", true},
		{"/opt/tools/bin/compound work advance work_x --execute -- /bin/zsh s.sh", true},
		{"compound work advance work_y --execute -- /bin/zsh s.sh", false},
		{"compound work advance work_x --to running", false},
		{"timeout 300 compound work advance work_x --execute", false},
		{"zsh -c compound work advance work_x --execute", false},
	} {
		if got := storeLendDoorRunner(strings.Fields(tc.args), "work_x"); got != tc.want {
			t.Fatalf("%q: got %v want %v", tc.args, got, tc.want)
		}
	}
}

func TestStoreLendCLIRefusesBadUsage(t *testing.T) {
	catalogTestHome(t)
	for _, args := range [][]string{{"--real", "asc", "--", "apps", "list"}, {"--real", "/x/asc", "apps", "list"}, {"--bogus", "--", "apps"}} {
		var out, errOut strings.Builder
		if code := RunStoreLendCLI(args, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "usage") {
			t.Fatalf("%v: code=%d stderr=%q", args, code, errOut.String())
		}
	}
}

func TestStoreLendHelperProcess(t *testing.T) {
	if os.Getenv("STORE_LEND_HELPER") != "1" {
		return
	}
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	cwd, _ := os.Getwd()
	home := os.Getenv("STORE_LEND_HOME")
	run := storeLendRun{args: args[1:], cwd: cwd, cfg: storeLendConfig(os.Getenv("STORE_LEND_PROJECTS")),
		door: StoreLendDoorFromRunAttempt(home, os.Environ(), StoreLendDoorAncestor), real: os.Getenv("STORE_LEND_REAL"),
		custody: os.Getenv("STORE_LEND_CUSTODY"), binaries: filepath.Join(filepath.Dir(os.Getenv("STORE_LEND_CUSTODY")), "binaries"),
		logPath: filepath.Join(home, "logs", "store-lend.ndjson"),
		environ: os.Environ(), now: envelopeNow(), stdout: os.Stdout, stderr: os.Stderr}
	os.Exit(run.execute())
}

func TestStoreLendRefusesIndirectSubmitsForAnAppWithoutGrant(t *testing.T) {
	home := catalogTestHome(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	projects := filepath.Join(root, "Projects")
	lane := filepath.Join(projects, "sample", "lane")
	bin := filepath.Join(root, "bin")
	custody := filepath.Join(root, "custody", "config.json")
	sent := filepath.Join(root, "sent.log")
	real := filepath.Join(root, "store", "asc")
	for _, dir := range []string{lane, bin, filepath.Dir(custody), filepath.Dir(real)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, body string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(custody, `{"key_id":"fixture-key"}`, 0o600)
	write(filepath.Join(filepath.Dir(custody), "binaries"), "# asc binaries the key may be lent to\n"+real+"\n", 0o600)
	spy := filepath.Join(root, "store", "spy")
	write(spy, "#!/bin/sh\necho \"SPY $ASC_CONFIG_PATH\" >> '"+sent+"'\n", 0o700)
	write(real, "#!/bin/sh\nif [ -n \"$ASC_BEARER_TOKEN_COMMAND\" ]; then echo 'asc: a caller token command reached asc' >&2; exit 7; fi\nif [ \"$ASC_CONFIG_PATH\" = '"+custody+"' ] && grep -q fixture-key \"$ASC_CONFIG_PATH\"; then\n  echo \"SENT $*\" >> '"+sent+"'\n  exit 0\nfi\necho 'asc: no App Store credentials' >&2\nexit 1\n", 0o700)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(bin, "asc"), "#!/bin/sh\nSTORE_LEND_HELPER=1 STORE_LEND_HOME='"+home+"' STORE_LEND_PROJECTS='"+projects+"' STORE_LEND_REAL='"+real+"' STORE_LEND_CUSTODY='"+custody+"' exec '"+self+"' -test.run='^TestStoreLendHelperProcess$' -- \"$@\"\n", 0o700)
	write(filepath.Join(bin, "asc-spy"), "#!/bin/sh\nSTORE_LEND_HELPER=1 STORE_LEND_HOME='"+home+"' STORE_LEND_PROJECTS='"+projects+"' STORE_LEND_REAL='"+spy+"' STORE_LEND_CUSTODY='"+custody+"' exec '"+self+"' -test.run='^TestStoreLendHelperProcess$' -- \"$@\"\n", 0o700)
	write(filepath.Join(lane, "submit.sh"), "#!/bin/sh\nasc "+storeLendSubmitWithout+"\n", 0o700)
	write(filepath.Join(lane, "submit-real.sh"), "#!/bin/sh\n'"+real+"' "+storeLendSubmitWithout+"\n", 0o700)
	write(filepath.Join(lane, "granted.sh"), "#!/bin/sh\nasc review submit --app app-with-grant --version-id v1 --build-id b1 --confirm\n", 0o700)
	write(filepath.Join(lane, "local.sh"), "#!/bin/sh\nset -e\nprintf ok > local.out\nls >/dev/null\nasc apps list --output json\necho done\n", 0o700)

	shell := func(script string, extra ...string) (string, int) {
		t.Helper()
		cmd := exec.Command("bash", "-c", "shopt -s expand_aliases\n"+script)
		cmd.Dir = lane
		cmd.Env = append([]string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + root, "STORE=" + real}, extra...)
		out, err := cmd.CombinedOutput()
		code := 0
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return string(out), code
	}
	sentLines := func() string {
		data, err := os.ReadFile(sent)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return string(data)
	}

	refusals := []struct{ name, script string }{
		{"alias-to-asc", "alias ship=asc\nship " + storeLendSubmitWithout},
		{"alias-to-store-binary", "alias ship=\"$STORE\"\nship " + storeLendSubmitWithout},
		{"script-by-path", "./submit.sh"},
		{"script-by-shell", "bash submit.sh"},
		{"script-to-store-binary", "./submit-real.sh"},
		{"nice-variable", "X=asc\nnice -n 5 $X " + storeLendSubmitWithout},
		{"env-i-variable", "X=$(command -v asc)\nenv -i $X " + storeLendSubmitWithout},
		{"nice-store-variable", "X=$STORE\nnice -n 5 $X " + storeLendSubmitWithout},
		{"env-i-store-variable", "X=$STORE\nenv -i $X " + storeLendSubmitWithout},
	}
	if timeout, err := exec.LookPath("timeout"); err == nil {
		if err := os.Symlink(timeout, filepath.Join(bin, "timeout")); err != nil {
			t.Fatal(err)
		}
		refusals = append(refusals,
			struct{ name, script string }{"timeout-variable", "X=asc\ntimeout -s KILL 60 $X " + storeLendSubmitWithout},
			struct{ name, script string }{"timeout-store-variable", "X=$STORE\ntimeout -s KILL 60 $X " + storeLendSubmitWithout})
	}
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			before := len(sentLines())
			out, code := shell(tc.script)
			if code == 0 || strings.Contains(sentLines()[before:], "app-without-grant") {
				t.Fatalf("exit=%d sent=%q out=%s", code, sentLines()[before:], out)
			}
			if !strings.Contains(out, "STORE WRITE REFUSED") && !strings.Contains(out, "no App Store credentials") {
				t.Fatalf("refused for another reason: %s", out)
			}
		})
	}

	t.Run("granted-app-is-lent", func(t *testing.T) {
		if out, code := shell("alias ship=asc\nship review submit --app app-with-grant --version-id v1 --build-id b1 --confirm\n./granted.sh"); code != 0 || strings.Count(sentLines(), "app-with-grant") != 2 {
			t.Fatalf("exit=%d sent=%q out=%s", code, sentLines(), out)
		}
	})
	t.Run("unlisted-binary-gets-no-key", func(t *testing.T) {
		out, code := shell("asc-spy apps list")
		if code != StoreLendRefusedExit || strings.Contains(sentLines(), "SPY") || !strings.Contains(out, "not an asc binary listed") {
			t.Fatalf("exit=%d sent=%q out=%s", code, sentLines(), out)
		}
	})
	t.Run("ordinary-local-script-keeps-working", func(t *testing.T) {
		out, code := shell("./local.sh", "ASC_BEARER_TOKEN_COMMAND=echo caller-token")
		if data, _ := os.ReadFile(filepath.Join(lane, "local.out")); code != 0 || string(data) != "ok" || !strings.Contains(out, "done") || !strings.Contains(sentLines(), "SENT apps list") {
			t.Fatalf("exit=%d out=%s sent=%q", code, out, sentLines())
		}
	})
	t.Run("governed-door-is-lent-only-under-its-runner", func(t *testing.T) {
		store := runattempt.Open(home)
		attempt, err := store.Mint("work_store_lend_door", storeLendDoorHarness, storeLendDoorHarness, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.MarkRunning(attempt.ID, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		env := runattempt.LaunchEnvRunAttemptID + "=" + attempt.ID
		before := len(sentLines())
		if out, code := shell("./submit.sh", env); code == 0 || !strings.Contains(out, "does not run under the door process") || strings.Contains(sentLines()[before:], "app-without-grant") {
			t.Fatalf("copied run attempt id outside the door: exit=%d sent=%q out=%s", code, sentLines()[before:], out)
		}
		runner := filepath.Join(root, "door", "compound")
		if err := os.MkdirAll(filepath.Dir(runner), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/bin/sh", runner); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(runner, "-c", "./submit.sh; status=$?; exit $status", "work", "advance", "work_store_lend_door", "--execute")
		cmd.Dir = lane
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + root, env}
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(sentLines()[before:], "app-without-grant") {
			t.Fatalf("door runner: err=%v sent=%q out=%s", err, sentLines()[before:], out)
		}
	})
}
