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
	"runtime"
	"strings"
	"syscall"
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
	route                       presubmitRemoteGoRoute
	digest                      string
	authority                   PresubmitExecutionAuthority
	workerHoldPath              string
	decided                     bool
	localReason                 string
	decisionErr                 error
	mainCheckout                string
	localPlatform, hostPlatform presubmitGoPlatform
}

func ContextWithPresubmitRemoteGo(ctx context.Context, home string) (context.Context, error) {
	authority, native := PresubmitExecutionFromContext(ctx)
	if !native {
		return ctx, nil
	}
	label := "presubmit-remote-go.json"
	routePath := filepath.Join(home, "config", label)
	info, err := os.Lstat(routePath)
	if errors.Is(err, os.ErrNotExist) {
		return ctx, nil
	}
	if err != nil {
		return ctx, fmt.Errorf("read %s: %w", label, err)
	}
	if !info.Mode().IsRegular() {
		return ctx, fmt.Errorf("%s must be a regular file", label)
	}
	file, err := os.OpenFile(routePath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ctx, fmt.Errorf("read %s: %w", label, err)
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return ctx, fmt.Errorf("stat %s: %w", label, err)
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return ctx, fmt.Errorf("%s changed before it could be read", label)
	}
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
		workerHoldPath: filepath.Join(home, "state", "away", "worker-hold.json"),
		localPlatform:  presubmitGoPlatform{runtime.GOOS, runtime.GOARCH},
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
	case !presubmitRemoteGoPath.MatchString(route.Root) || path.Clean(route.Root) != route.Root || strings.Count(route.Root, "/") < 2 || strings.Contains(route.Root, ".."):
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
	} else if state.localReason == "" && state.decisionErr == nil {
		state.localReason = state.workerHoldReason()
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
	host, reason := state.probe(ctx, command)
	if ctx.Err() != nil {
		return "", context.Cause(ctx)
	}
	if reason != "" {
		return reason, nil
	}
	state.hostPlatform = host
	if state.localPlatform == state.hostPlatform {
		return "", nil
	}
	diff := command(ctx, "git", "-C", repo, "diff", "--name-only", "-z", "--no-renames", "--diff-filter=d", source.BaseSHA, source.HeadSHA, "--")
	changed, err := gitrepository.CommandOutput(ctx, diff, false)
	if err != nil {
		return "", fmt.Errorf("presubmit remote go read changed paths: %w", err)
	}
	return state.platformFallback(repo, string(changed))
}

func (state *presubmitRemoteGoState) workerHoldReason() string {
	if state.workerHoldPath == "" {
		return ""
	}
	const unreadable = "Linux worker hold could not be read"
	file, err := os.OpenFile(state.workerHoldPath, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		return unreadable
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return unreadable
	}
	body, err := io.ReadAll(io.LimitReader(file, presubmitRemoteGoRouteLimit+1))
	var hold *struct {
		Held bool `json:"held"`
	}
	if err != nil || len(body) > presubmitRemoteGoRouteLimit || json.Unmarshal(body, &hold) != nil || hold == nil {
		return unreadable
	}
	if hold.Held {
		return "Linux worker is held by the VM pool guard"
	}
	return ""
}

func (state *presubmitRemoteGoState) probe(ctx context.Context, command presubmitRemoteGoCommand) (presubmitGoPlatform, string) {
	if reason := state.workerHoldReason(); reason != "" {
		return presubmitGoPlatform{}, reason
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	route := state.route
	remote := presubmitRemoteGoShellArgs("sh", "-c", presubmitRemoteGoProbe, "compound-presubmit-probe",
		route.Root, route.Go, fmt.Sprint(int64(route.MinFreeGB)*1024*1024))
	probe := presubmitRemoteGoSSH(ctx, command, route.Host, remote)
	output, err := gitrepository.CommandOutput(ctx, probe, false)
	if err != nil {
		return presubmitGoPlatform{}, fmt.Sprintf("Linux host probe failed (exit %d)", ExitCodeFromRunErr(err))
	}
	fields := strings.Fields(string(output))
	if len(fields) != 3 {
		return presubmitGoPlatform{}, "Linux host probe returned invalid Go environment"
	}
	if fields[0] != route.GoVersion {
		return presubmitGoPlatform{}, "Linux host Go version differs from go_version"
	}
	if fields[1] != "linux" {
		return presubmitGoPlatform{}, "probe host GOOS is not linux"
	}
	return presubmitGoPlatform{fields[1], fields[2]}, ""
}

func presubmitRemoteGoSSH(ctx context.Context, command presubmitRemoteGoCommand, host, remote string) *exec.Cmd {
	return command(ctx, "ssh", "-T", "-e", "none", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10",
		"-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=4", "-o", "ControlMaster=no",
		"-o", "ControlPath=none", "-o", "ClearAllForwardings=yes", "-o", "PermitLocalCommand=no",
		"-o", "ForwardAgent=no", "-o", "LogLevel=ERROR", host, "--", remote)
}

const presubmitRemoteGoProbe = `set -eu
export GOTOOLCHAIN=local GOFLAGS= LC_ALL=C
for tool in git tar flock timeout head find readlink cut; do command -v "$tool" >/dev/null || exit 1; done
parent=${1%/*}
[ -d "$parent" ] && [ -w "$parent" ]
mkdir -p -m 700 "$1"
available=
for slot in 0 1 2 3; do
    if ( flock -n 9 ) 9>>"$1/slot-$slot.lock"; then
        available=yes
        break
    fi
done
[ "$available" = yes ]
require_space() {
    space=$(df -Pk "$1") || return 1
    printf '%s\n' "$space" | (
        read -r header
        read -r fs size used free rest
        [ "$free" -ge "$2" ]
    )
}
require_space "$1" 2097152
cache=$("$2" env GOCACHE)
case "$cache" in /*) ;; *) exit 1 ;; esac
while [ ! -e "$cache" ]; do
    cache=${cache%/*}
    cache=${cache:-/}
done
require_space "$cache" "$3"
"$2" env GOVERSION GOOS GOARCH`
