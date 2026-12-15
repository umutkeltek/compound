package act

import (
	"bufio"
	"compound/internal/home"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"compound/internal/envelope"
)

const (
	DevDatabaseKind        = "dev_database"
	DevDatabaseCapability  = "outbound.dev_database.create"
	DevDatabasePrefix      = "dev_"
	DevDatabaseGroup       = "dev_agents"
	DevDatabaseImageSchema = "compound.dev_database_image.v1"
	DefaultDevDatabasePSQL = "sudo -n -u postgres psql -X -q -At -v ON_ERROR_STOP=1 -d postgres"
	RemoteOpScript         = "script"
	devScramIterations     = 4096
	devConnectionLimit     = 10
)

var (
	devProjectRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,38}[a-z0-9]$`)
	devExtraRE   = regexp.MustCompile(`^[a-z][a-z0-9]{0,15}$`)
	devRoleRE    = regexp.MustCompile(`^dev_[a-z][a-z0-9_]{0,38}[a-z0-9]$`)
)

type DevDatabaseRequest struct {
	Project string   `json:"project"`
	Extras  []string `json:"extras,omitempty"`
}

func (r DevDatabaseRequest) Validate() error {
	if !devProjectRE.MatchString(r.Project) {
		return fmt.Errorf("dev database: project %q must be 2-40 lowercase letters, digits or underscores, starting with a letter", r.Project)
	}
	if strings.Contains(r.Project, "__") {
		return fmt.Errorf("dev database: project %q must not contain a double underscore", r.Project)
	}
	seen := map[string]bool{}
	for _, e := range r.Extras {
		if !devExtraRE.MatchString(e) {
			return fmt.Errorf("dev database: extra %q must be 1-16 lowercase letters or digits, starting with a letter", e)
		}
		if seen[e] {
			return fmt.Errorf("dev database: extra %q given twice", e)
		}
		seen[e] = true
	}
	return nil
}

func (r DevDatabaseRequest) Role() string { return DevDatabasePrefix + r.Project }

func (r DevDatabaseRequest) Databases() []string {
	out := []string{r.Role()}
	for _, e := range r.Extras {
		out = append(out, r.Role()+"_"+e)
	}
	return out
}

func (r DevDatabaseRequest) EnvKey(database string) string {
	if database == r.Role() {
		return "DATABASE_URL"
	}
	return strings.ToUpper(strings.TrimPrefix(database, r.Role()+"_")) + "_DATABASE_URL"
}

func DevDatabaseForwardValue(r DevDatabaseRequest) []byte {
	data, _ := json.Marshal(r)
	return data
}

type DevDatabaseState struct {
	Name          string `json:"name"`
	Owner         string `json:"owner"`
	PublicConnect bool   `json:"public_connect"`
}

type DevDatabaseImage struct {
	Schema     string             `json:"schema"`
	Role       string             `json:"role"`
	RoleExists bool               `json:"role_exists"`
	RoleLogin  bool               `json:"role_login"`
	InGroup    bool               `json:"in_group"`
	Databases  []DevDatabaseState `json:"databases"`
	Isolated   bool               `json:"isolated"`
	Custody    bool               `json:"custody"`
}

type DevDatabaseConfig struct {
	ClientHost string
	ClientPort int
	CustodyDir string
	PSQL       string
}

func (c DevDatabaseConfig) psql() string {
	if strings.TrimSpace(c.PSQL) != "" {
		return c.PSQL
	}
	return DefaultDevDatabasePSQL
}

func (c DevDatabaseConfig) port() int {
	if c.ClientPort > 0 {
		return c.ClientPort
	}
	return 5432
}

func (c DevDatabaseConfig) TargetPath() string {
	return fmt.Sprintf("postgres://%s:%d", c.ClientHost, c.port())
}

func (c DevDatabaseConfig) CustodyPath(project string) string {
	return filepath.Join(c.CustodyDir, project+".env")
}

type devDatabaseAdapter struct {
	runner   RemoteRunner
	endpoint RemoteEndpoint
	cfg      DevDatabaseConfig
}

var _ Adapter = devDatabaseAdapter{}

func NewDevDatabaseAdapter(runner RemoteRunner, endpoint RemoteEndpoint, cfg DevDatabaseConfig) Adapter {
	if runner == nil {
		runner = defaultRemoteRunner
	}
	return devDatabaseAdapter{runner: runner, endpoint: endpoint, cfg: cfg}
}

type devDatabaseUncertainError struct{ err error }

func (e devDatabaseUncertainError) Error() string               { return e.err.Error() }
func (e devDatabaseUncertainError) Unwrap() error               { return e.err }
func (devDatabaseUncertainError) MutationMayHaveOccurred() bool { return true }

func (a devDatabaseAdapter) ReadCurrent(target envelope.ActionTarget) ([]byte, error) {
	img, err := a.read(target.ID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(img)
}

func sqlLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func sqlIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func devIsolationSQL() string {
	group := sqlLiteral("+" + DevDatabaseGroup)
	reject := "(select min(line_number) from pg_hba_file_rules where error is null and type like 'host%' and " +
		group + " = any(user_name) and 'all' = any(database) and auth_method = 'reject')"
	return "coalesce(" + reject + " is not null and not exists(select 1 from pg_hba_file_rules where error is null and type like 'host%' and auth_method <> 'reject' and " +
		"('all' = any(user_name) or " + group + " = any(user_name)) and database <> array[" + sqlLiteral("/^"+DevDatabasePrefix) + "] and " +
		"coalesce(address, '') not in ('127.0.0.1', '::1') and line_number < " + reject + "), false)"
}

func devReadSQL(role string) string {
	r := sqlLiteral(role)
	g := sqlLiteral(DevDatabaseGroup)
	return "select json_build_object(" +
		"'role_exists', exists(select 1 from pg_roles where rolname = " + r + "), " +
		"'role_login', coalesce((select rolcanlogin from pg_roles where rolname = " + r + "), false), " +
		"'in_group', coalesce((select pg_has_role(" + r + ", " + g + ", 'MEMBER') where exists(select 1 from pg_roles where rolname = " + r + ") and exists(select 1 from pg_roles where rolname = " + g + ")), false), " +
		"'databases', coalesce((select json_agg(json_build_object('name', d.datname, 'owner', pg_get_userbyid(d.datdba), 'public_connect', has_database_privilege('public', d.datname, 'CONNECT')) order by d.datname) " +
		"from pg_database d join pg_roles o on o.oid = d.datdba where o.rolname = " + r + "), '[]'::json), " +
		"'isolated', " + devIsolationSQL() + ")::text;\n"
}

func (a devDatabaseAdapter) script(sql string) ([]byte, error) {
	return a.runner.Run(a.endpoint, RemoteOp{Kind: RemoteOpScript, Path: a.cfg.TargetPath(), Command: a.cfg.psql(), Payload: []byte(sql)})
}

func lastJSONLine(out []byte) ([]byte, error) {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "{") {
			return []byte(line), nil
		}
	}
	return nil, fmt.Errorf("dev database: no JSON row in server answer %q", strings.TrimSpace(string(out)))
}

func (a devDatabaseAdapter) read(role string) (DevDatabaseImage, error) {
	if !devRoleRE.MatchString(role) {
		return DevDatabaseImage{}, fmt.Errorf("dev database: target %q is not a dev login name", role)
	}
	out, err := a.script(devReadSQL(role))
	if err != nil {
		return DevDatabaseImage{}, fmt.Errorf("dev database: read %s: %w", role, err)
	}
	row, err := lastJSONLine(out)
	if err != nil {
		return DevDatabaseImage{}, err
	}
	img := DevDatabaseImage{}
	if err := json.Unmarshal(row, &img); err != nil {
		return DevDatabaseImage{}, fmt.Errorf("dev database: parse server answer: %w", err)
	}
	if img.Databases == nil {
		img.Databases = []DevDatabaseState{}
	}
	img.Schema = DevDatabaseImageSchema
	img.Role = role
	if _, err := os.Stat(a.cfg.CustodyPath(strings.TrimPrefix(role, DevDatabasePrefix))); err == nil {
		img.Custody = true
	}
	return img, nil
}

func (a devDatabaseAdapter) owners(names []string) (map[string]string, error) {
	quoted := make([]string, 0, len(names))
	for _, n := range names {
		quoted = append(quoted, sqlLiteral(n))
	}
	sql := "select coalesce(json_object_agg(datname, pg_get_userbyid(datdba)), '{}'::json)::text from pg_database where datname in (" + strings.Join(quoted, ", ") + ");\n"
	out, err := a.script(sql)
	if err != nil {
		return nil, fmt.Errorf("dev database: look up names: %w", err)
	}
	row, err := lastJSONLine(out)
	if err != nil {
		return nil, err
	}
	owners := map[string]string{}
	if err := json.Unmarshal(row, &owners); err != nil {
		return nil, fmt.Errorf("dev database: parse owners: %w", err)
	}
	return owners, nil
}

func ScramSHA256Verifier(password string, salt []byte, iterations int) (string, error) {
	salted, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		return "", err
	}
	mac := func(key []byte, msg string) []byte {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(msg))
		return h.Sum(nil)
	}
	stored := sha256.Sum256(mac(salted, "Client Key"))
	server := mac(salted, "Server Key")
	enc := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", iterations, enc(salt), enc(stored[:]), enc(server)), nil
}

func readCustody(path string) (map[string]string, []string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	values := map[string]string{}
	var order []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		key, value, ok := strings.Cut(strings.TrimSpace(scanner.Text()), "=")
		if !ok || strings.HasPrefix(key, "#") {
			continue
		}
		if _, dup := values[key]; !dup {
			order = append(order, key)
		}
		values[key] = value
	}
	return values, order, scanner.Err()
}

func custodyPassword(values map[string]string, role string) (string, bool) {
	u, err := url.Parse(values["DATABASE_URL"])
	if err != nil || u.User == nil || u.User.Username() != role {
		return "", false
	}
	pw, ok := u.User.Password()
	return pw, ok && pw != ""
}

func (a devDatabaseAdapter) databaseURL(role, password, database string) string {
	u := url.URL{Scheme: "postgres", User: url.UserPassword(role, password),
		Host: a.cfg.ClientHost + ":" + strconv.Itoa(a.cfg.port()), Path: "/" + database}
	return u.String()
}

func writeCustody(path string, values map[string]string, order []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Written by compound act dev-database. Private: holds a database password.\n")
	for _, k := range order {
		fmt.Fprintf(&b, "%s=%s\n", k, values[k])
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (a devDatabaseAdapter) write(target envelope.ActionTarget, newValue []byte) error {
	var req DevDatabaseRequest
	if err := json.Unmarshal(newValue, &req); err != nil {
		return fmt.Errorf("dev database: request: %w", err)
	}
	if err := req.Validate(); err != nil {
		return err
	}
	role := req.Role()
	if target.ID != role {
		return fmt.Errorf("dev database: target %q does not match project login %q", target.ID, role)
	}
	if strings.TrimSpace(a.cfg.ClientHost) == "" || strings.TrimSpace(a.cfg.CustodyDir) == "" {
		return errors.New("dev database: client host and custody folder are required")
	}
	cur, err := a.read(role)
	if err != nil {
		return err
	}
	if !cur.Isolated {
		return fmt.Errorf("dev database: the server's access file does not confine %s to %s* databases; add, before the LAN rule: `host /^%s +%s <lan> scram-sha-256` and `host all +%s all reject`, reload, then retry", DevDatabaseGroup, DevDatabasePrefix, DevDatabasePrefix, DevDatabaseGroup, DevDatabaseGroup)
	}
	owners, err := a.owners(req.Databases())
	if err != nil {
		return err
	}
	var missing []string
	for _, db := range req.Databases() {
		owner, exists := owners[db]
		if exists && owner != role {
			return fmt.Errorf("dev database: %s already exists and belongs to %s, not %s", db, owner, role)
		}
		if !exists {
			missing = append(missing, db)
		}
	}
	custodyPath := a.cfg.CustodyPath(req.Project)
	values, order, custodyErr := readCustody(custodyPath)
	if custodyErr != nil && !errors.Is(custodyErr, os.ErrNotExist) {
		return fmt.Errorf("dev database: read custody: %w", custodyErr)
	}
	if values == nil {
		values = map[string]string{}
	}
	password, havePassword := custodyPassword(values, role)
	var sql strings.Builder
	sql.WriteString("\\set ON_ERROR_STOP on\n")
	fmt.Fprintf(&sql, "do $compound$ begin if not exists (select 1 from pg_roles where rolname = %s) then create role %s nologin; end if; end $compound$;\n", sqlLiteral(DevDatabaseGroup), sqlIdent(DevDatabaseGroup))
	switch {
	case cur.RoleExists && !havePassword:
		return fmt.Errorf("dev database: login %s exists but %s holds no password for it; Compound never rotates a shared login, so ask whoever made it or remove it by hand", role, custodyPath)
	case !cur.RoleExists:
		raw := make([]byte, 24)
		salt := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return err
		}
		if _, err := rand.Read(salt); err != nil {
			return err
		}
		password = hex.EncodeToString(raw)
		verifier, err := ScramSHA256Verifier(password, salt, devScramIterations)
		if err != nil {
			return err
		}
		fmt.Fprintf(&sql, "create role %s login password %s connection limit %d in role %s;\n", sqlIdent(role), sqlLiteral(verifier), devConnectionLimit, sqlIdent(DevDatabaseGroup))
	case !cur.InGroup:
		fmt.Fprintf(&sql, "grant %s to %s;\n", sqlIdent(DevDatabaseGroup), sqlIdent(role))
	}
	fmt.Fprintf(&sql, "alter role %s set statement_timeout = '5min';\n", sqlIdent(role))
	fmt.Fprintf(&sql, "alter role %s set idle_in_transaction_session_timeout = '10min';\n", sqlIdent(role))
	for _, db := range missing {
		fmt.Fprintf(&sql, "create database %s owner %s;\n", sqlIdent(db), sqlIdent(role))
	}
	for _, db := range req.Databases() {
		fmt.Fprintf(&sql, "revoke connect, temporary on database %s from public;\n", sqlIdent(db))
		fmt.Fprintf(&sql, "grant connect, temporary on database %s to %s;\n", sqlIdent(db), sqlIdent(role))
	}
	for _, db := range req.Databases() {
		key := req.EnvKey(db)
		if _, ok := values[key]; !ok {
			order = append(order, key)
		}
		values[key] = a.databaseURL(role, password, db)
	}
	if !cur.RoleExists {
		if err := writeCustody(custodyPath, values, order); err != nil {
			return fmt.Errorf("dev database: write custody before creating the login: %w", err)
		}
	}
	if _, err := a.script(sql.String()); err != nil {
		return devDatabaseUncertainError{fmt.Errorf("dev database: create on server: %w", err)}
	}
	if cur.RoleExists {
		if err := writeCustody(custodyPath, values, order); err != nil {
			return devDatabaseUncertainError{fmt.Errorf("dev database: update custody: %w", err)}
		}
	}
	return nil
}

func (a devDatabaseAdapter) restorePreImage(target envelope.ActionTarget, preImage []byte) error {
	var pre DevDatabaseImage
	if err := json.Unmarshal(preImage, &pre); err != nil {
		return fmt.Errorf("dev database: restore: pre-image: %w", err)
	}
	if pre.Schema != DevDatabaseImageSchema || pre.Role != target.ID {
		return fmt.Errorf("dev database: restore: pre-image is not a dev database image for %s", target.ID)
	}
	cur, err := a.read(target.ID)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, d := range pre.Databases {
		keep[d.Name] = true
	}
	var drop []string
	for _, d := range cur.Databases {
		if !keep[d.Name] && d.Owner == target.ID {
			drop = append(drop, d.Name)
		}
	}
	sort.Strings(drop)
	var sql strings.Builder
	sql.WriteString("\\set ON_ERROR_STOP on\n")
	for _, db := range drop {
		fmt.Fprintf(&sql, "drop database if exists %s with (force);\n", sqlIdent(db))
	}
	if !pre.RoleExists && cur.RoleExists {
		fmt.Fprintf(&sql, "drop role if exists %s;\n", sqlIdent(target.ID))
	}
	if len(drop) > 0 || (!pre.RoleExists && cur.RoleExists) {
		if _, err := a.script(sql.String()); err != nil {
			return fmt.Errorf("dev database: restore on server: %w", err)
		}
	}
	if !pre.Custody {
		path := a.cfg.CustodyPath(strings.TrimPrefix(target.ID, DevDatabasePrefix))
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("dev database: restore: remove custody: %w", err)
		}
	}
	return nil
}

func MergeEnvFile(path, backup string, values map[string]string, keys []string) (string, error) {
	for _, target := range []string{path, backup} {
		if err := home.GuardOutputPath(target); err != nil {
			return "", err
		}
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var lines []string
	if len(data) > 0 {
		lines = strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	}
	done := map[string]bool{}
	for i, line := range lines {
		key, _, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(key), "export "))
		if !ok || strings.HasPrefix(key, "#") {
			continue
		}
		if v, want := values[key]; want && !done[key] {
			lines[i] = key + "=" + v
			done[key] = true
		}
	}
	for _, k := range keys {
		if !done[k] {
			lines = append(lines, k+"="+values[k])
		}
	}
	if len(data) == 0 {
		backup = ""
	} else if err := home.WriteOutputFile(backup, data, 0o600); err != nil {
		return "", err
	}
	return backup, home.WriteOutputFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

func ReadDevDatabaseCustody(path string) (map[string]string, []string, error) {
	return readCustody(path)
}
