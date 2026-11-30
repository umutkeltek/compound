package tooldoor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	MaxScriptBytes   = 64 << 10
	maxStderrBytes   = 8 << 10
	killGrace        = 2 * time.Second
	sandboxHeapMB    = 256
	scriptFileName   = "main.ts"
	profileFileName  = "sandbox.sb"
	sandboxDirPrefix = "compound-tool-door-"
)

var forbiddenScript = regexp.MustCompile("(?m)(^|[;{}\\s])import\\s*(\\(|\\{|\\*|[\"'`]|[A-Za-z_$][\\w$]*\\s*(,|\\s+from\\b))|\\bimport\\s*\\.\\s*meta\\b|\\brequire\\s*\\(")

var ErrNoSandbox = errors.New("no OS sandbox on this machine: the tool door runs scripts only inside macOS sandbox-exec")

type SandboxResult struct {
	Stdout          string
	Stderr          string
	ExitCode        int
	TimedOut        bool
	StdoutTruncated bool
}

type SandboxRequest struct {
	Script         string
	GatewayPort    int
	GatewayToken   string
	Timeout        time.Duration
	MaxOutputBytes int
}

type Sandbox interface {
	Run(ctx context.Context, req SandboxRequest) (SandboxResult, error)
}

type DenoSandbox struct {
	Deno    string
	Profile string
}

func CheckScript(script string) error {
	if strings.TrimSpace(script) == "" {
		return errors.New("empty script")
	}
	if len(script) > MaxScriptBytes {
		return fmt.Errorf("script above %d bytes", MaxScriptBytes)
	}
	if match := forbiddenScript.FindString(script); match != "" {
		return fmt.Errorf("script may not use %q: call tools only through the tools object and print results with console.log", strings.TrimSpace(match))
	}
	return nil
}

func Prelude(port int, token string) string {
	return fmt.Sprintf(`const __doorURL = "http://127.0.0.1:%d/call";
const __doorToken = %q;
async function __doorCall(server: string, tool: string, args: unknown = {}): Promise<unknown> {
  const response = await fetch(__doorURL, { method: "POST", headers: { "authorization": "Bearer " + __doorToken, "content-type": "application/json" }, body: JSON.stringify({ server, tool, args: args ?? {} }) });
  const body = await response.json();
  if (!body.ok) throw new Error(body.error);
  return body.result;
}
const tools: any = new Proxy({}, { get: (_s: unknown, server: string | symbol) => typeof server === "symbol" ? undefined : new Proxy({}, { get: (_t: unknown, tool: string | symbol) => typeof tool === "symbol" || tool === "then" ? undefined : (args?: unknown) => __doorCall(server, tool, args) }) });
`, port, token)
}

func SandboxProfile(denoPath, runDir string, port int) string {
	readRoots := denoReadRoots(denoPath)
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n")
	b.WriteString(`(deny file-read* file-write* (subpath "/Users") (subpath "/Volumes") (subpath "/private/tmp") (subpath "/private/var/folders") (subpath "/private/etc") (subpath "/opt") (subpath "/usr/local") (subpath "/Library/Keychains") (subpath "/private/var/root") (subpath "/home") (subpath "/root"))` + "\n")
	b.WriteString("(deny process-exec)\n")
	b.WriteString(fmt.Sprintf("(allow process-exec (literal %s))\n", sbString(denoPath)))
	b.WriteString("(deny network-outbound)\n")
	b.WriteString(fmt.Sprintf("(allow network-outbound (remote ip %s))\n", sbString("localhost:"+strconv.Itoa(port))))
	b.WriteString(fmt.Sprintf("(allow file-read* (literal %s)", sbString(denoPath)))
	for _, root := range readRoots.subpaths {
		b.WriteString(fmt.Sprintf(" (subpath %s)", sbString(root)))
	}
	for _, entry := range readRoots.literals {
		b.WriteString(fmt.Sprintf(" (literal %s)", sbString(entry)))
	}
	b.WriteString(")\n")
	b.WriteString(fmt.Sprintf("(allow file-read* file-write* (subpath %s))\n", sbString(runDir)))
	return b.String()
}

type readRoots struct {
	subpaths []string
	literals []string
}

func denoReadRoots(denoPath string) readRoots {
	marker := string(filepath.Separator) + "Cellar" + string(filepath.Separator)
	index := strings.Index(denoPath, marker)
	if index < 0 {
		return readRoots{}
	}
	prefix := denoPath[:index]
	return readRoots{
		subpaths: []string{filepath.Join(prefix, "Cellar"), filepath.Join(prefix, "opt")},
		literals: []string{prefix, filepath.Dir(prefix)},
	}
}

func sbString(value string) string {
	return strconv.Quote(value)
}

func (s DenoSandbox) Run(ctx context.Context, req SandboxRequest) (SandboxResult, error) {
	if s.Profile == "" {
		return SandboxResult{}, ErrNoSandbox
	}
	if s.Deno == "" {
		return SandboxResult{}, errors.New("deno not found: install Deno to run tool scripts")
	}
	if err := CheckScript(req.Script); err != nil {
		return SandboxResult{}, err
	}
	return s.launch(ctx, req)
}

func (s DenoSandbox) launch(ctx context.Context, req SandboxRequest) (SandboxResult, error) {
	denoPath, err := filepath.EvalSymlinks(s.Deno)
	if err != nil {
		return SandboxResult{}, err
	}
	base, err := os.MkdirTemp("", sandboxDirPrefix)
	if err != nil {
		return SandboxResult{}, err
	}
	defer os.RemoveAll(base)
	runDir, err := filepath.EvalSymlinks(base)
	if err != nil {
		return SandboxResult{}, err
	}
	script := Prelude(req.GatewayPort, req.GatewayToken) + "\n" + req.Script + "\n"
	if err := os.WriteFile(filepath.Join(runDir, scriptFileName), []byte(script), 0o600); err != nil {
		return SandboxResult{}, err
	}
	profilePath := filepath.Join(runDir, profileFileName)
	if err := os.WriteFile(profilePath, []byte(SandboxProfile(denoPath, runDir, req.GatewayPort)), 0o600); err != nil {
		return SandboxResult{}, err
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = DefaultRunTimeout
	}
	if timeout > MaxRunTimeout {
		timeout = MaxRunTimeout
	}
	maxOutput := req.MaxOutputBytes
	if maxOutput <= 0 {
		maxOutput = DefaultMaxOutputBytes
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.Command(s.Profile, "-f", profilePath, denoPath, "run",
		"--quiet", "--no-prompt", "--no-remote", "--no-npm", "--no-config", "--no-lock",
		"--allow-net=127.0.0.1:"+strconv.Itoa(req.GatewayPort),
		"--v8-flags=--max-old-space-size="+strconv.Itoa(sandboxHeapMB),
		scriptFileName)
	cmd.Dir = runDir
	cmd.Env = []string{
		"HOME=" + runDir,
		"DENO_DIR=" + filepath.Join(runDir, ".deno"),
		"TMPDIR=" + runDir,
		"NO_COLOR=1",
		"DENO_NO_UPDATE_CHECK=1",
		"DENO_NO_PROMPT=1",
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdout, stderr bytes.Buffer
	stdoutWriter := &limitedWriter{buf: &stdout, max: maxOutput}
	cmd.Stdout = stdoutWriter
	cmd.Stderr = &limitedWriter{buf: &stderr, max: maxStderrBytes}
	if err := cmd.Start(); err != nil {
		return SandboxResult{}, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timedOut := false
	var waitErr error
	select {
	case waitErr = <-done:
	case <-runCtx.Done():
		timedOut = errors.Is(runCtx.Err(), context.DeadlineExceeded)
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		select {
		case waitErr = <-done:
		case <-time.After(killGrace):
			waitErr = errors.New("sandbox process did not exit after kill")
		}
	}
	result := SandboxResult{
		Stdout:          stdout.String(),
		Stderr:          redactRunDir(stderr.String(), runDir),
		ExitCode:        exitCode(cmd, waitErr),
		TimedOut:        timedOut,
		StdoutTruncated: stdoutWriter.truncated,
	}
	return result, nil
}

func redactRunDir(text, runDir string) string {
	return strings.ReplaceAll(text, runDir, "<run>")
}

func exitCode(cmd *exec.Cmd, err error) int {
	if cmd.ProcessState != nil {
		return cmd.ProcessState.ExitCode()
	}
	if err != nil {
		return -1
	}
	return 0
}
