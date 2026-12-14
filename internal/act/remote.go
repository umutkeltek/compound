package act

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"compound/internal/envelope"
)

type RemoteOp struct {
	Kind    string
	Path    string
	Command string
	Payload []byte
}

const (
	RemoteOpRead    = "read"
	RemoteOpApply   = "apply"
	RemoteOpRestore = "restore"
)

type RemoteEndpoint struct {
	User string
	Host string
	Port int
}

type RemoteRunner interface {
	Run(endpoint RemoteEndpoint, op RemoteOp) ([]byte, error)
}

var defaultRemoteRunner RemoteRunner = sshRemoteRunner{}

type sshRemoteRunner struct{}

func (sshRemoteRunner) Run(ep RemoteEndpoint, op RemoteOp) ([]byte, error) {
	if strings.TrimSpace(ep.Host) == "" {
		return nil, fmt.Errorf("remote runner: endpoint host required")
	}
	if strings.TrimSpace(op.Command) == "" {
		return nil, fmt.Errorf("remote runner: op command required")
	}
	target := ep.Host
	if u := strings.TrimSpace(ep.User); u != "" {
		target = u + "@" + ep.Host
	}
	var args []string
	if ep.Port != 0 {
		args = append(args, "-p", strconv.Itoa(ep.Port))
	}
	if op.Kind == RemoteOpScript {
		return runRemoteScript(append([]string{"-o", "BatchMode=yes"}, append(args, target, op.Command)...), op.Payload)
	}
	args = append(args, target, op.Command)
	return exec.Command("ssh", args...).CombinedOutput()
}

func runRemoteScript(args []string, stdin []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", args...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

type remoteGrammar struct {
	kind          string
	defaultReload string
	render        func(name, value string) (marker string, block string)
}

type remoteManagedFileAdapter struct {
	runner   RemoteRunner
	endpoint RemoteEndpoint
	path     string
	reload   string
	grammar  remoteGrammar
}

var _ Adapter = remoteManagedFileAdapter{}

func NewDNSRecordAdapter(runner RemoteRunner, endpoint RemoteEndpoint, path, reload string) Adapter {
	return newRemoteAdapter(runner, endpoint, path, reload, dnsGrammar())
}

func NewVhostAdapter(runner RemoteRunner, endpoint RemoteEndpoint, path, reload string) Adapter {
	return newRemoteAdapter(runner, endpoint, path, reload, vhostGrammar())
}

func newRemoteAdapter(runner RemoteRunner, endpoint RemoteEndpoint, path, reload string, grammar remoteGrammar) Adapter {
	if runner == nil {
		runner = defaultRemoteRunner
	}
	if strings.TrimSpace(reload) == "" {
		reload = grammar.defaultReload
	}
	return remoteManagedFileAdapter{runner: runner, endpoint: endpoint, path: path, reload: reload, grammar: grammar}
}

func dnsGrammar() remoteGrammar {
	return remoteGrammar{
		kind:          "dns_record",
		defaultReload: "/etc/init.d/dnsmasq reload",
		render: func(host, addr string) (string, string) {
			marker := "address=/" + host + "/"
			return marker, marker + addr
		},
	}
}

func vhostGrammar() remoteGrammar {
	return remoteGrammar{
		kind:          "vhost",
		defaultReload: "nginx -s reload",
		render: func(serverName, upstream string) (string, string) {
			marker := "# compound-managed vhost " + serverName
			block := marker + "\n" +
				"server {\n" +
				"    server_name " + serverName + ";\n" +
				"    location / {\n" +
				"        proxy_pass " + upstream + ";\n" +
				"    }\n" +
				"}"
			return marker, block
		},
	}
}

const (
	remoteForwardSchema  = "compound.remote_block.forward.v0.1"
	remotePreImageSchema = "compound.remote_file.preimage.v0.1"
)

type remoteForward struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
	Value  string `json:"value"`
}

type remotePreImage struct {
	Schema  string `json:"schema"`
	Content []byte `json:"content,omitempty"`
}

func DNSRecordForwardValue(host, address string) []byte { return forwardValue(host, address) }

func VhostForwardValue(serverName, upstream string) []byte { return forwardValue(serverName, upstream) }

func forwardValue(name, value string) []byte {
	b, _ := json.Marshal(remoteForward{Schema: remoteForwardSchema, Name: name, Value: value})
	return b
}

func encodeRemotePreImage(content []byte) []byte {
	b, _ := json.Marshal(remotePreImage{Schema: remotePreImageSchema, Content: content})
	return b
}

func (a remoteManagedFileAdapter) ReadCurrent(target envelope.ActionTarget) ([]byte, error) {
	content, err := a.readRemote()
	if err != nil {
		return nil, err
	}
	return encodeRemotePreImage(content), nil
}

func (a remoteManagedFileAdapter) write(target envelope.ActionTarget, newValue []byte) error {
	if fwd, ok := decodeForward(newValue); ok {
		return a.appendBlock(fwd.Name, fwd.Value)
	}
	return fmt.Errorf("%s adapter: unrecognized forward write value", a.grammar.kind)
}

func (a remoteManagedFileAdapter) restorePreImage(_ envelope.ActionTarget, preImage []byte) error {
	pre, ok := decodePreImage(preImage)
	if !ok {
		return fmt.Errorf("%s adapter: unrecognized captured pre-image", a.grammar.kind)
	}
	return a.restore(pre.Content)
}

func decodeForward(b []byte) (remoteForward, bool) {
	var f remoteForward
	if err := json.Unmarshal(b, &f); err == nil && f.Schema == remoteForwardSchema {
		return f, true
	}
	return remoteForward{}, false
}

func decodePreImage(b []byte) (remotePreImage, bool) {
	var p remotePreImage
	if err := json.Unmarshal(b, &p); err == nil && p.Schema == remotePreImageSchema {
		return p, true
	}
	return remotePreImage{}, false
}

func (a remoteManagedFileAdapter) appendBlock(name, value string) error {
	if err := validateRemoteToken(a.grammar.kind+" name", name); err != nil {
		return err
	}
	if err := validateRemoteToken(a.grammar.kind+" value", value); err != nil {
		return err
	}
	if err := validateRemotePath(a.path); err != nil {
		return err
	}
	marker, block := a.grammar.render(name, value)

	cur, err := a.readRemote()
	if err != nil {
		return err
	}
	if bytes.Contains(cur, []byte(marker)) {
		return fmt.Errorf("%s %q is already present in %s — additive-only act refuses (reconcile the existing entry first)", a.grammar.kind, name, a.path)
	}

	payload := []byte(block + "\n")
	cmd := "printf '%s\\n' " + singleQuote(block) + " >> " + singleQuote(a.path) + " && " + a.reload
	_, err = a.runner.Run(a.endpoint, RemoteOp{Kind: RemoteOpApply, Path: a.path, Command: cmd, Payload: payload})
	return err
}

func (a remoteManagedFileAdapter) restore(content []byte) error {
	if err := validateRemotePath(a.path); err != nil {
		return err
	}
	eof, err := restoreHeredocDelimiter(content)
	if err != nil {
		return err
	}
	cmd := "cat > " + singleQuote(a.path) + " <<'" + eof + "'\n" + string(content) + "\n" + eof + "\n" + a.reload
	_, err = a.runner.Run(a.endpoint, RemoteOp{Kind: RemoteOpRestore, Path: a.path, Command: cmd, Payload: content})
	return err
}

const restoreHeredocDelimiterAttempts = 8

func restoreHeredocDelimiter(content []byte) (string, error) {
	for attempt := 0; attempt < restoreHeredocDelimiterAttempts; attempt++ {
		var raw [16]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return "", fmt.Errorf("restore: generate heredoc delimiter: %w", err)
		}
		candidate := "COMPOUND_RESTORE_" + hex.EncodeToString(raw[:])
		if !bytes.Contains(content, []byte(candidate)) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("restore: could not generate a heredoc delimiter absent from content after %d attempts", restoreHeredocDelimiterAttempts)
}

func (a remoteManagedFileAdapter) readRemote() ([]byte, error) {
	cmd := "cat -- " + singleQuote(a.path) + " 2>/dev/null || true"
	out, err := a.runner.Run(a.endpoint, RemoteOp{Kind: RemoteOpRead, Path: a.path, Command: cmd})
	if err != nil {
		return nil, err
	}
	return out, nil
}

var safeToken = regexp.MustCompile(`^[A-Za-z0-9._:/@-]+$`)

func validateRemoteToken(label, tok string) error {
	if strings.TrimSpace(tok) == "" {
		return fmt.Errorf("%s is required", label)
	}
	if !safeToken.MatchString(tok) {
		return fmt.Errorf("%s %q contains characters outside the safe set [A-Za-z0-9._:/@-]", label, tok)
	}
	return nil
}

func validateRemotePath(path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("remote path is required")
	}
	if !safeToken.MatchString(path) || !strings.HasPrefix(path, "/") {
		return fmt.Errorf("remote path %q must be an absolute path over the safe set [A-Za-z0-9._:/@-]", path)
	}
	return nil
}

func singleQuote(s string) string { return "'" + s + "'" }
