package work

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"compound/internal/authority/gitrepository"
	"compound/internal/envelope"
)

const (
	presubmitRemoteGoSchema     = "compound.presubmit_remote_go.v0.1"
	presubmitRemoteGoRouteLimit = 64 << 10
	presubmitRemoteGoWarning    = "presubmit remote go route not used: "
)

var (
	presubmitRemoteGoPath    = regexp.MustCompile(`^/[A-Za-z0-9_./-]*$`)
	presubmitRemoteGoVersion = regexp.MustCompile(`^go[0-9]+\.[0-9]+(\.[0-9]+)?$`)
)

type presubmitRemoteGoRoute struct {
	SchemaVersion string   `json:"schema_version"`
	Host          string   `json:"host"`
	Root          string   `json:"root"`
	Go            string   `json:"go"`
	GoVersion     string   `json:"go_version"`
	GateTimeout   int      `json:"gate_timeout_seconds"`
	MinFreeGB     int      `json:"min_free_gb"`
	IgnoredInputs []string `json:"ignored_inputs,omitempty"`
}

type presubmitRemoteGoCommand func(context.Context, string, ...string) *exec.Cmd

type presubmitRemoteGoKey struct{}

type presubmitRemoteGoState struct {
	route        presubmitRemoteGoRoute
	digest       string
	authority    PresubmitExecutionAuthority
	decided      bool
	localReason  string
	decisionErr  error
	mainCheckout string
}

func ContextWithPresubmitRemoteGo(ctx context.Context, home string) (context.Context, error) {
	authority, native := PresubmitExecutionFromContext(ctx)
	if !native {
		return ctx, nil
	}
	label := "presubmit-remote-go.json"
	file, err := os.Open(filepath.Join(home, "config", label))
	if errors.Is(err, os.ErrNotExist) {
		return ctx, nil
	}
	if err != nil {
		return ctx, fmt.Errorf("read %s: %w", label, err)
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, presubmitRemoteGoRouteLimit+1))
	if err != nil {
		return ctx, fmt.Errorf("read %s: %w", label, err)
	}
	route, err := decodePresubmitRemoteGoRoute(body)
	if err != nil {
		return ctx, fmt.Errorf("%s: %w", label, err)
	}
	digest := sha256.Sum256(body)
	return context.WithValue(ctx, presubmitRemoteGoKey{}, &presubmitRemoteGoState{
		route: route, digest: hex.EncodeToString(digest[:]), authority: authority,
	}), nil
}

func decodePresubmitRemoteGoRoute(body []byte) (presubmitRemoteGoRoute, error) {
	route := presubmitRemoteGoRoute{MinFreeGB: -1}
	if len(body) > presubmitRemoteGoRouteLimit {
		return route, fmt.Errorf("route file exceeds 64 KiB")
	}
	if err := consumerUniqueJSON(body); err != nil {
		return route, err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&route); err != nil {
		return route, err
	}
	switch {
	case route.SchemaVersion != presubmitRemoteGoSchema:
		return route, fmt.Errorf("invalid schema_version")
	case route.Host == "" || strings.HasPrefix(route.Host, "-") || strings.ContainsAny(route.Host, " \t\r\n'\\\"\x00"):
		return route, fmt.Errorf("invalid host")
	case !presubmitRemoteGoPath.MatchString(route.Root) || path.Clean(route.Root) != route.Root || strings.Count(route.Root, "/") < 2:
		return route, fmt.Errorf("invalid root")
	case !presubmitRemoteGoPath.MatchString(route.Go):
		return route, fmt.Errorf("invalid go path")
	case !presubmitRemoteGoVersion.MatchString(route.GoVersion):
		return route, fmt.Errorf("invalid go_version")
	case route.GateTimeout < 60 || route.GateTimeout > 14400:
		return route, fmt.Errorf("gate_timeout_seconds must be in 60..14400")
	case route.MinFreeGB < 0 || route.MinFreeGB > 1024:
		return route, fmt.Errorf("min_free_gb must be in 0..1024")
	}
	for _, input := range route.IgnoredInputs {
		if !validPresubmitRemoteGoIgnoredInput(input) {
			return route, fmt.Errorf("invalid ignored_inputs entry %q", input)
		}
	}
	return route, nil
}

func validPresubmitRemoteGoIgnoredInput(input string) bool {
	if input == "" || path.IsAbs(input) || path.Clean(input) != input || strings.ContainsRune(input, 0) {
		return false
	}
	for _, owned := range ProofCeremonyOwnedIgnoredInputs {
		if owned != "console/node_modules" && (input == owned || strings.HasPrefix(input, owned+"/")) {
			return true
		}
	}
	return false
}

func PresubmitRemoteGoGate(ctx context.Context, repo string, step ProofCheckStep, command presubmitRemoteGoCommand) (*presubmitRemoteGoState, bool) {
	state, _ := ctx.Value(presubmitRemoteGoKey{}).(*presubmitRemoteGoState)
	if state == nil || !strings.HasPrefix(step.Name, "go-test") {
		return nil, false
	}
	if !state.decided {
		state.decided = true
		state.localReason, state.decisionErr = state.decide(ctx, repo, command)
	}
	return state, state.localReason == ""
}

func PresubmitRemoteGoFallbackWarning(ctx context.Context) string {
	state, _ := ctx.Value(presubmitRemoteGoKey{}).(*presubmitRemoteGoState)
	if state == nil || state.localReason == "" {
		return ""
	}
	return presubmitRemoteGoWarning + state.localReason + "; go-test gates ran locally"
}

func (state *presubmitRemoteGoState) decide(ctx context.Context, repo string, command presubmitRemoteGoCommand) (string, error) {
	source := state.authority.SourceSnapshot
	if source == nil || !envelope.ValidFullGitObjectID(source.BaseSHA) || !envelope.ValidFullGitObjectID(source.HeadSHA) || !envelope.ValidFullGitObjectID(source.TreeSHA) {
		return "", fmt.Errorf("presubmit remote go requires the sealed source snapshot")
	}
	diff := command(ctx, "git", "-C", repo, "diff", "--name-only", "-z", "--no-renames", source.BaseSHA, source.HeadSHA, "--")
	changed, err := gitrepository.CommandOutput(ctx, diff, false)
	if err != nil {
		return "", fmt.Errorf("presubmit remote go read changed paths: %w", err)
	}
	for file := range strings.SplitSeq(string(changed), "\x00") {
		name := path.Base(file)
		if strings.HasSuffix(name, "_darwin.go") || strings.HasSuffix(name, "_darwin_test.go") {
			return fmt.Sprintf("macOS-only path changed (%q)", file), nil
		}
	}
	local := command(ctx, "go", "env", "GOVERSION")
	local.Dir = repo
	local.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	output, err := gitrepository.CommandOutput(ctx, local, false)
	if ctx.Err() != nil {
		return "", context.Cause(ctx)
	}
	if err != nil {
		return "local go env GOVERSION failed", nil
	}
	if strings.TrimSpace(string(output)) != state.route.GoVersion {
		return "local Go version differs from go_version", nil
	}
	if len(state.route.IgnoredInputs) > 0 {
		state.mainCheckout = proofMainCheckout(ctx, repo, command)
		if err := validatePresubmitRemoteGoInputs(ctx, repo, state.mainCheckout, state.route.IgnoredInputs); err != nil {
			return "", err
		}
	}
	reason := state.probe(ctx, command)
	if ctx.Err() != nil {
		return "", context.Cause(ctx)
	}
	return reason, nil
}

func (state *presubmitRemoteGoState) probe(ctx context.Context, command presubmitRemoteGoCommand) string {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	route := state.route
	remote := presubmitRemoteGoShellArgs("sh", "-c", presubmitRemoteGoProbe, "compound-presubmit-probe",
		route.Root, route.Go, fmt.Sprint(int64(route.MinFreeGB)*1024*1024))
	probe := command(ctx, "ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", route.Host, "--", remote)
	output, err := gitrepository.CommandOutput(ctx, probe, false)
	if err != nil {
		return fmt.Sprintf("Linux host probe failed (exit %d)", ExitCodeFromRunErr(err))
	}
	fields := strings.Fields(string(output))
	if len(fields) != 3 {
		return "Linux host probe returned invalid Go environment"
	}
	if fields[0] != route.GoVersion {
		return "Linux host Go version differs from go_version"
	}
	if fields[1] != "linux" {
		return "probe host GOOS is not linux"
	}
	return ""
}

const presubmitRemoteGoProbe = `set -eu
export GOTOOLCHAIN=local GOFLAGS= LC_ALL=C
for tool in git tar flock timeout head find readlink cut; do command -v "$tool" >/dev/null || exit 1; done
parent=${1%/*}
[ -d "$parent" ] && [ -w "$parent" ]
cache=$("$2" env GOCACHE)
case "$cache" in /*) ;; *) exit 1 ;; esac
while [ ! -e "$cache" ]; do
    cache=${cache%/*}
    cache=${cache:-/}
done
space=$(df -Pk "$cache")
printf '%s\n' "$space" | (
    read -r header
    read -r fs size used free rest
    [ "$free" -ge "$3" ]
)
"$2" env GOVERSION GOOS GOARCH`
