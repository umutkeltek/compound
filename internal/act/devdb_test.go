package act

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"compound/internal/envelope"
	"compound/internal/policy"
)

type fakePGRole struct {
	login    bool
	inGroup  bool
	verifier string
}

type fakePG struct {
	roles         map[string]fakePGRole
	dbs           map[string]string
	publicConnect map[string]bool
	isolated      bool
	failOn        string
	ops           []RemoteOp
}

func newFakePG() *fakePG {
	return &fakePG{roles: map[string]fakePGRole{}, dbs: map[string]string{}, publicConnect: map[string]bool{}, isolated: true}
}

var (
	fakeRolnameRE   = regexp.MustCompile(`rolname = '([^']+)'`)
	fakeInRE        = regexp.MustCompile(`datname in \(([^)]*)\)`)
	fakeCreateRole  = regexp.MustCompile(`^create role "([^"]+)" login password '([^']+)'`)
	fakeGrantGroup  = regexp.MustCompile(`^grant "dev_agents" to "([^"]+)";`)
	fakeCreateDB    = regexp.MustCompile(`^create database "([^"]+)" owner "([^"]+)";`)
	fakeRevoke      = regexp.MustCompile(`^revoke connect, temporary on database "([^"]+)" from public;`)
	fakeDropDB      = regexp.MustCompile(`^drop database if exists "([^"]+)" with \(force\);`)
	fakeDropRole    = regexp.MustCompile(`^drop role if exists "([^"]+)";`)
	errFakeMidway   = errors.New("fake server: statement failed")
	devTestHost     = "pg.invalid"
	devTestEndpoint = RemoteEndpoint{User: "ops", Host: "pg.invalid"}
)

func (f *fakePG) Run(_ RemoteEndpoint, op RemoteOp) ([]byte, error) {
	f.ops = append(f.ops, op)
	if op.Kind != RemoteOpScript {
		return nil, errors.New("fake server: only scripts are expected")
	}
	sql := string(op.Payload)
	switch {
	case strings.HasPrefix(sql, "select json_build_object("):
		role := fakeRolnameRE.FindStringSubmatch(sql)[1]
		r, exists := f.roles[role]
		dbs := []DevDatabaseState{}
		for name, owner := range f.dbs {
			if owner == role {
				dbs = append(dbs, DevDatabaseState{Name: name, Owner: owner, PublicConnect: f.publicConnect[name]})
			}
		}
		out, _ := json.Marshal(map[string]any{"role_exists": exists, "role_login": r.login, "in_group": r.inGroup, "databases": dbs, "isolated": f.isolated})
		return append([]byte("\n"), out...), nil
	case strings.HasPrefix(sql, "select coalesce(json_object_agg"):
		owners := map[string]string{}
		for _, q := range strings.Split(fakeInRE.FindStringSubmatch(sql)[1], ",") {
			name := strings.Trim(strings.TrimSpace(q), "'")
			if owner, ok := f.dbs[name]; ok {
				owners[name] = owner
			}
		}
		out, _ := json.Marshal(owners)
		return out, nil
	}
	for _, line := range strings.Split(sql, "\n") {
		line = strings.TrimSpace(line)
		if f.failOn != "" && strings.Contains(line, f.failOn) {
			return nil, errFakeMidway
		}
		if m := fakeCreateRole.FindStringSubmatch(line); m != nil {
			f.roles[m[1]] = fakePGRole{login: true, inGroup: true, verifier: m[2]}
		} else if m := fakeGrantGroup.FindStringSubmatch(line); m != nil {
			r := f.roles[m[1]]
			r.inGroup = true
			f.roles[m[1]] = r
		} else if m := fakeCreateDB.FindStringSubmatch(line); m != nil {
			if _, exists := f.dbs[m[1]]; exists {
				return nil, errors.New("fake server: database exists")
			}
			f.dbs[m[1]], f.publicConnect[m[1]] = m[2], true
		} else if m := fakeRevoke.FindStringSubmatch(line); m != nil {
			f.publicConnect[m[1]] = false
		} else if m := fakeDropDB.FindStringSubmatch(line); m != nil {
			delete(f.dbs, m[1])
		} else if m := fakeDropRole.FindStringSubmatch(line); m != nil {
			delete(f.roles, m[1])
		}
	}
	return nil, nil
}

func (f *fakePG) payloads() string {
	var b strings.Builder
	for _, op := range f.ops {
		b.WriteString(op.Command)
		b.WriteString("\n")
		b.Write(op.Payload)
		b.WriteString("\n")
	}
	return b.String()
}

func devFixture(t *testing.T) (string, DevDatabaseConfig, *fakePG) {
	t.Helper()
	home := t.TempDir()
	return home, DevDatabaseConfig{ClientHost: devTestHost, CustodyDir: filepath.Join(home, "secrets", "dev-databases")}, newFakePG()
}

func devExecute(t *testing.T, home string, cfg DevDatabaseConfig, pg *fakePG, req DevDatabaseRequest) (Result, error) {
	t.Helper()
	store, err := NewArtifactStore(home)
	if err != nil {
		t.Fatal(err)
	}
	ai := mkRemoteIntent(t, "work_devdb", DevDatabaseCapability, DevDatabaseKind, cfg.TargetPath(), req.Role())
	pd := policy.Evaluate(ai, remoteGrantConfig(ai), fixedNow())
	if !policy.Allowed(pd) {
		t.Fatalf("granted decision must allow, got %s", pd.Outcome)
	}
	return Execute(store, NewDevDatabaseAdapter(pg, devTestEndpoint, cfg), ai, pd, DevDatabaseForwardValue(req), fixedNow())
}

func custodyFixturePassword(t *testing.T, cfg DevDatabaseConfig, project string) (string, map[string]string) {
	t.Helper()
	values, _, err := readCustody(cfg.CustodyPath(project))
	if err != nil {
		t.Fatalf("custody: %v", err)
	}
	u, err := url.Parse(values["DATABASE_URL"])
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	return pw, values
}

func TestScramVerifierMatchesIndependentVector(t *testing.T) {
	salt := make([]byte, 16)
	for i := range salt {
		salt[i] = byte(i)
	}
	got, err := ScramSHA256Verifier("fixture-password", salt, 4096)
	if err != nil {
		t.Fatal(err)
	}
	want := "SCRAM-SHA-256$4096:AAECAwQFBgcICQoLDA0ODw==$AIHdU+ceCdfWQnRBWH9BDpGlmVBb9S/u6aYFDe+CPNM=:vB8lJp6hznj0hMh/2ZXZRqtz9g1+AI8WV6o22rM/43c="
	if got != want {
		t.Fatalf("verifier = %s, want %s", got, want)
	}
}

func TestDevDatabaseCreatesIsolatedLoginAndKeepsPasswordLocal(t *testing.T) {
	home, cfg, pg := devFixture(t)
	res, err := devExecute(t, home, cfg, pg, DevDatabaseRequest{Project: "shop", Extras: []string{"test"}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	role, ok := pg.roles["dev_shop"]
	if !ok || !role.inGroup || !strings.HasPrefix(role.verifier, "SCRAM-SHA-256$4096:") {
		t.Fatalf("login not created in the dev group with a verifier: %+v", pg.roles)
	}
	for _, db := range []string{"dev_shop", "dev_shop_test"} {
		if pg.dbs[db] != "dev_shop" || pg.publicConnect[db] {
			t.Fatalf("%s: owner %q public_connect %v", db, pg.dbs[db], pg.publicConnect[db])
		}
	}
	info, err := os.Stat(cfg.CustodyPath("shop"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("custody must exist with mode 0600: %v %v", info, err)
	}
	pw, values := custodyFixturePassword(t, cfg, "shop")
	if len(pw) < 32 {
		t.Fatalf("password too short: %d", len(pw))
	}
	if !strings.Contains(values["TEST_DATABASE_URL"], "@"+devTestHost+":5432/dev_shop_test") {
		t.Fatalf("test URL wrong: %v", values)
	}
	if strings.Contains(pg.payloads(), pw) {
		t.Fatal("the plaintext password reached the server")
	}
	for _, image := range [][]byte{res.PreImage, res.PostImage, []byte(res.Receipt.StateDelta.Summary)} {
		if strings.Contains(string(image), pw) {
			t.Fatal("the plaintext password reached a receipt or image")
		}
	}
	if res.Receipt.ID == "" || res.PreImageRef == "" || res.PostImageRef == "" {
		t.Fatalf("receipt and images required: %+v", res)
	}
}

func TestDevDatabaseRefusesWithoutIsolationRule(t *testing.T) {
	home, cfg, pg := devFixture(t)
	pg.isolated = false
	_, err := devExecute(t, home, cfg, pg, DevDatabaseRequest{Project: "shop"})
	if err == nil || !strings.Contains(err.Error(), "does not confine") {
		t.Fatalf("want isolation refusal, got %v", err)
	}
	if strings.Contains(pg.payloads(), `create role "dev_shop"`) || len(pg.roles) != 0 || len(pg.dbs) != 0 {
		t.Fatalf("nothing may be created without the isolation rule: %+v %+v", pg.roles, pg.dbs)
	}
	if _, err := os.Stat(cfg.CustodyPath("shop")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("no custody may be written: %v", err)
	}
}

func TestDevDatabaseNeverRotatesALoginWithoutCustody(t *testing.T) {
	home, cfg, pg := devFixture(t)
	pg.roles["dev_shop"] = fakePGRole{login: true, inGroup: true, verifier: "SCRAM-SHA-256$existing"}
	_, err := devExecute(t, home, cfg, pg, DevDatabaseRequest{Project: "shop"})
	if err == nil || !strings.Contains(err.Error(), "never rotates") {
		t.Fatalf("want rotation refusal, got %v", err)
	}
	if strings.Contains(pg.payloads(), "password") || pg.roles["dev_shop"].verifier != "SCRAM-SHA-256$existing" || len(pg.dbs) != 0 {
		t.Fatalf("existing login must stay untouched: %+v %+v", pg.roles, pg.dbs)
	}
}

func TestDevDatabaseSecondRunAddsOnlyTheMissingDatabase(t *testing.T) {
	home, cfg, pg := devFixture(t)
	if _, err := devExecute(t, home, cfg, pg, DevDatabaseRequest{Project: "shop"}); err != nil {
		t.Fatal(err)
	}
	first, _ := custodyFixturePassword(t, cfg, "shop")
	verifier := pg.roles["dev_shop"].verifier
	pg.ops = nil
	if _, err := devExecute(t, home, cfg, pg, DevDatabaseRequest{Project: "shop", Extras: []string{"scratch"}}); err != nil {
		t.Fatalf("second run: %v", err)
	}
	second, values := custodyFixturePassword(t, cfg, "shop")
	if second != first || pg.roles["dev_shop"].verifier != verifier {
		t.Fatal("a second run must keep the login's password")
	}
	if strings.Contains(pg.payloads(), `create role "dev_shop"`) || strings.Count(pg.payloads(), "create database") != 1 || pg.dbs["dev_shop_scratch"] != "dev_shop" {
		t.Fatalf("second run must create only the missing database: %s", pg.payloads())
	}
	if !strings.HasSuffix(values["SCRATCH_DATABASE_URL"], "/dev_shop_scratch") || !strings.HasSuffix(values["DATABASE_URL"], "/dev_shop") {
		t.Fatalf("custody keys: %v", values)
	}
}

func TestDevDatabaseRefusesANameOwnedByAnotherLogin(t *testing.T) {
	home, cfg, pg := devFixture(t)
	pg.dbs["dev_shop_test"] = "dev_other"
	_, err := devExecute(t, home, cfg, pg, DevDatabaseRequest{Project: "shop", Extras: []string{"test"}})
	if err == nil || !strings.Contains(err.Error(), "belongs to dev_other") {
		t.Fatalf("want ownership refusal, got %v", err)
	}
	if len(pg.roles) != 0 || pg.dbs["dev_shop_test"] != "dev_other" || len(pg.dbs) != 1 {
		t.Fatalf("nothing may change: %+v %+v", pg.roles, pg.dbs)
	}
}

func TestDevDatabaseRollsBackWhenTheServerFailsMidway(t *testing.T) {
	home, cfg, pg := devFixture(t)
	pg.roles["dev_shop_x"] = fakePGRole{login: true, inGroup: true}
	pg.dbs["dev_shop_x"] = "dev_shop_x"
	pg.failOn = `create database "dev_shop_test"`
	_, err := devExecute(t, home, cfg, pg, DevDatabaseRequest{Project: "shop", Extras: []string{"test"}})
	if err == nil {
		t.Fatal("a server failure must surface")
	}
	if _, ok := pg.roles["dev_shop"]; ok {
		t.Fatalf("the half-made login must be dropped: %+v", pg.roles)
	}
	if _, ok := pg.dbs["dev_shop"]; ok {
		t.Fatalf("the half-made database must be dropped: %+v", pg.dbs)
	}
	if pg.dbs["dev_shop_x"] != "dev_shop_x" {
		t.Fatalf("another project's database with a longer name must survive the rollback: %+v", pg.dbs)
	}
	if _, err := os.Stat(cfg.CustodyPath("shop")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("custody for a rolled-back login must be removed: %v", err)
	}
}

func TestDevDatabaseRequestValidation(t *testing.T) {
	for _, req := range []DevDatabaseRequest{
		{Project: "Shop"}, {Project: "1shop"}, {Project: "shop;drop"}, {Project: "s"}, {Project: "shop__x"},
		{Project: "shop", Extras: []string{"Test"}}, {Project: "shop", Extras: []string{"te-st"}}, {Project: "shop", Extras: []string{"a", "a"}},
	} {
		if req.Validate() == nil {
			t.Fatalf("%+v must be refused", req)
		}
	}
	ok := DevDatabaseRequest{Project: "sample_bundles", Extras: []string{"verify"}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ok.Databases(), ","); got != "dev_sample_bundles,dev_sample_bundles_verify" || ok.EnvKey("dev_sample_bundles_verify") != "VERIFY_DATABASE_URL" {
		t.Fatalf("names: %s", got)
	}
}

func TestDevDatabaseTargetMustMatchRequest(t *testing.T) {
	_, cfg, pg := devFixture(t)
	a := NewDevDatabaseAdapter(pg, devTestEndpoint, cfg).(devDatabaseAdapter)
	err := a.write(envelope.ActionTarget{Kind: DevDatabaseKind, ID: "dev_other"}, DevDatabaseForwardValue(DevDatabaseRequest{Project: "shop"}))
	if err == nil || len(pg.ops) != 0 {
		t.Fatalf("a mismatched target must be refused before any server call: %v, %d ops", err, len(pg.ops))
	}
}

func TestMergeEnvFileKeepsOtherKeysAndBacksUp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("APP_KEY=x\nDATABASE_URL=postgres://old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	backup, err := MergeEnvFile(path, filepath.Join(dir, "backup"), map[string]string{"DATABASE_URL": "postgres://new", "TEST_DATABASE_URL": "postgres://t"}, []string{"DATABASE_URL", "TEST_DATABASE_URL"})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "APP_KEY=x\nDATABASE_URL=postgres://new\nTEST_DATABASE_URL=postgres://t\n" {
		t.Fatalf("merged = %q", got)
	}
	old, _ := os.ReadFile(backup)
	if string(old) != "APP_KEY=x\nDATABASE_URL=postgres://old\n" {
		t.Fatalf("backup = %q", old)
	}
}
