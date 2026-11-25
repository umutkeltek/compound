package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"compound/internal/act"
	"compound/internal/eventstore"
	"compound/internal/mem"
	"compound/internal/policy"
)

type cliFakePG struct {
	roles map[string]bool
	dbs   map[string]string
	ops   []act.RemoteOp
}

var (
	cliRolnameRE  = regexp.MustCompile(`rolname = '([^']+)'`)
	cliCreateRole = regexp.MustCompile(`^create role "([^"]+)" login`)
	cliCreateDB   = regexp.MustCompile(`^create database "([^"]+)" owner "([^"]+)";`)
)

func (f *cliFakePG) Run(_ act.RemoteEndpoint, op act.RemoteOp) ([]byte, error) {
	f.ops = append(f.ops, op)
	sql := string(op.Payload)
	switch {
	case strings.HasPrefix(sql, "select json_build_object("):
		role := cliRolnameRE.FindStringSubmatch(sql)[1]
		dbs := []map[string]any{}
		for name, owner := range f.dbs {
			if owner == role {
				dbs = append(dbs, map[string]any{"name": name, "owner": owner, "public_connect": false})
			}
		}
		return json.Marshal(map[string]any{"role_exists": f.roles[role], "role_login": f.roles[role], "in_group": f.roles[role], "databases": dbs, "isolated": true})
	case strings.HasPrefix(sql, "select coalesce(json_object_agg"):
		return []byte("{}"), nil
	}
	for _, line := range strings.Split(sql, "\n") {
		if m := cliCreateRole.FindStringSubmatch(line); m != nil {
			f.roles[m[1]] = true
		} else if m := cliCreateDB.FindStringSubmatch(line); m != nil {
			f.dbs[m[1]] = m[2]
		}
	}
	return nil, nil
}

func devDatabaseCLIHome(t *testing.T, withGrant bool) (string, *cliFakePG) {
	t.Helper()
	home := t.TempDir()
	store, err := mem.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RegisterEntity(mem.Entity{Slug: "service:example-db", Kind: "server", Aliases: []string{"example-db"}, Visibility: "operational"}, time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"service": "example-db", "remote_host": "pg.invalid", "db_host": "pg.invalid", "db_port": 5432}`
	if err := os.WriteFile(filepath.Join(home, "config", "dev-databases.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if withGrant {
		src := filepath.Join(home, "grants.yaml")
		raw := "generated_at: \"2026-11-01T00:00:00Z\"\nauthority:\n  decision_ref: \"grant:test-dev-database\"\n  reviewed_by: \"operator:test\"\ngrants:\n" +
			"  - grant_id: grant_dev_database\n    capabilities: [\"" + act.DevDatabaseCapability + "\"]\n    target_scope: \"postgres://pg.invalid:5432\"\n" +
			"    mutation_class: external_side_effect\n    reversibility_ceiling: reversible\n    blast_radius: local\n"
		if err := os.WriteFile(src, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := policy.ImportStandingGrants(home, src, time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
	}
	fake := &cliFakePG{roles: map[string]bool{}, dbs: map[string]string{}}
	prev := devDatabaseRunner
	devDatabaseRunner = fake
	t.Cleanup(func() { devDatabaseRunner = prev })
	return home, fake
}

func gitRepoWithEnv(t *testing.T, ignoreEnv bool) string {
	t.Helper()
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Skipf("git unavailable: %v %s", err, out)
	}
	if ignoreEnv {
		if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".env\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("APP_KEY=keep-me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestActDevDatabaseHoldsWithoutGrant(t *testing.T) {
	home, fake := devDatabaseCLIHome(t, false)
	var out, errOut bytes.Buffer
	code := RunDevDatabase([]string{"--project", "shop", "--work", "work_devdb", "--confirm", "--home", home}, &out, &errOut)
	if code == 0 || len(fake.ops) != 0 {
		t.Fatalf("without a grant the verb must refuse before any server call: code=%d ops=%d stderr=%q", code, len(fake.ops), errOut.String())
	}
}

func TestActDevDatabaseDryRunSendsNothing(t *testing.T) {
	home, fake := devDatabaseCLIHome(t, true)
	var out, errOut bytes.Buffer
	code := RunDevDatabase([]string{"--project", "shop", "--extra", "test", "--home", home, "--json"}, &out, &errOut)
	if code != 0 || len(fake.ops) != 0 {
		t.Fatalf("dry run: code=%d ops=%d stderr=%q", code, len(fake.ops), errOut.String())
	}
	var preview struct {
		Target    string   `json:"target"`
		Databases []string `json:"databases"`
		Allowed   bool     `json:"allowed"`
	}
	if err := json.Unmarshal(out.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Target != "postgres://pg.invalid:5432" || strings.Join(preview.Databases, ",") != "dev_shop,dev_shop_test" || !preview.Allowed {
		t.Fatalf("preview from the home config: %+v", preview)
	}
}

func TestActDevDatabaseRefusesAnEnvFileGitWouldCommit(t *testing.T) {
	home, fake := devDatabaseCLIHome(t, true)
	repo := gitRepoWithEnv(t, false)
	var out, errOut bytes.Buffer
	code := RunDevDatabase([]string{"--project", "shop", "--env-file", filepath.Join(repo, ".env"), "--work", "work_devdb", "--confirm", "--home", home}, &out, &errOut)
	if code != 2 || len(fake.ops) != 0 || !strings.Contains(errOut.String(), "not ignored by git") {
		t.Fatalf("a committable env file must be refused before any server call: code=%d ops=%d stderr=%q", code, len(fake.ops), errOut.String())
	}
}

func TestActDevDatabaseWritesTheProjectEnvFile(t *testing.T) {
	home, fake := devDatabaseCLIHome(t, true)
	repo := gitRepoWithEnv(t, true)
	env := filepath.Join(repo, ".env")
	var out, errOut bytes.Buffer
	code := RunDevDatabase([]string{"--project", "shop", "--extra", "test", "--env-file", env, "--work", "work_devdb", "--confirm", "--home", home, "--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("granted create: code=%d stderr=%q", code, errOut.String())
	}
	if !fake.roles["dev_shop"] || fake.dbs["dev_shop_test"] != "dev_shop" {
		t.Fatalf("server state: %+v %+v", fake.roles, fake.dbs)
	}
	data, _ := os.ReadFile(env)
	text := string(data)
	if !strings.Contains(text, "APP_KEY=keep-me\n") || !strings.Contains(text, "@pg.invalid:5432/dev_shop\n") || !strings.Contains(text, "TEST_DATABASE_URL=postgres://dev_shop:") {
		t.Fatalf("env file = %q", text)
	}
	var result struct {
		ReceiptID string `json:"receipt_id"`
		EnvBackup string `json:"env_backup"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	events, err := eventstore.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := events.Read(result.ReceiptID); result.ReceiptID == "" || err != nil {
		t.Fatalf("receipt %q must resolve", result.ReceiptID)
	}
	if !strings.HasPrefix(result.EnvBackup, filepath.Join(home, "secrets", "dev-databases")) {
		t.Fatalf("the env backup must stay in private custody, got %q", result.EnvBackup)
	}
	entries, _ := os.ReadDir(repo)
	for _, e := range entries {
		if e.Name() != ".git" && e.Name() != ".gitignore" && e.Name() != ".env" {
			t.Fatalf("no extra file may land in the project: %s", e.Name())
		}
	}
}

func TestActDevDatabaseRefusesUnknownFlags(t *testing.T) {
	home, fake := devDatabaseCLIHome(t, true)
	for _, bad := range [][]string{{"--project", "shop", "--drop"}, {"--project", "shop", "--extras", "test"}, {"--project", "shop", "--project", "other"}} {
		var out, errOut bytes.Buffer
		if code := RunDevDatabase(append(bad, "--work", "work_devdb", "--confirm", "--home", home), &out, &errOut); code != 2 {
			t.Fatalf("%v: want usage refusal, got %d (%q)", bad, code, errOut.String())
		}
	}
	if len(fake.ops) != 0 {
		t.Fatalf("no server call may happen on a usage error: %d", len(fake.ops))
	}
}
