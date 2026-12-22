package agentloop

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	commandOutputLimit = 12_000
	fileOutputLimit    = 50_000
	readLineLimit      = 2_000
	imageByteLimit     = 5 << 20
	killGrace          = 2 * time.Second
)

const (
	bashUsage  = "command (string, required), timeout (seconds)"
	readUsage  = "path (string, required), offset (first line, from 1), limit (number of lines)"
	editUsage  = "path (string, required), edits (list of {old_text, new_text, replace_all}, required)"
	writeUsage = "path (string, required), content (string, required)"
)

type Result struct {
	Text  string
	Image string
	Name  string
}

type Toolbox struct {
	Dir            string
	OutputDir      string
	CommandTimeout time.Duration
	Images         bool
	HiddenEnv      []string
	Started        time.Time
	runs           int
}

func object(properties map[string]any, required ...string) map[string]any {
	return map[string]any{"type": "object", "properties": properties, "required": required}
}

func property(kind, description string) map[string]any {
	return map[string]any{"type": kind, "description": description}
}

func (t *Toolbox) Definitions() []map[string]any {
	define := func(name, description string, parameters map[string]any) map[string]any {
		return map[string]any{"type": "function", "function": map[string]any{"name": name, "description": description, "parameters": parameters}}
	}
	return []map[string]any{
		define("bash", fmt.Sprintf("Run a shell command in %s and return its output and exit code. Stopped after %d seconds unless timeout says otherwise; jobs started with & keep running.", t.Dir, int(t.CommandTimeout.Seconds())), object(map[string]any{
			"command": property("string", "The command to run"),
			"timeout": property("number", "Seconds before the command is stopped"),
		}, "command")),
		define("read", "Show a text file (up to 2000 lines at a time) or an image.", object(map[string]any{
			"path":   property("string", "File to show"),
			"offset": property("number", "First line to show, counted from 1"),
			"limit":  property("number", "Number of lines to show"),
		}, "path")),
		define("edit", "Replace exact text in one file. Either every edit is applied or none is.", object(map[string]any{
			"path": property("string", "File to change"),
			"edits": map[string]any{"type": "array", "description": "Replacements, applied in order", "items": object(map[string]any{
				"old_text":    property("string", "Exact text now in the file; must occur once unless replace_all is true"),
				"new_text":    property("string", "Text to put in its place"),
				"replace_all": property("boolean", "Replace every occurrence"),
			}, "old_text", "new_text")},
		}, "path", "edits")),
		define("write", "Create a file or replace all of it. Folders are created as needed.", object(map[string]any{
			"path":    property("string", "File to write"),
			"content": property("string", "The whole new content"),
		}, "path", "content")),
	}
}

func (t *Toolbox) Run(ctx context.Context, name string, args map[string]any) Result {
	var result Result
	var err error
	switch strings.ToLower(name) {
	case "bash", "shell", "execute", "run":
		result, err = t.bash(ctx, args)
	case "read":
		result, err = t.read(args)
	case "edit":
		result, err = t.edit(args)
	case "write":
		result, err = t.write(args)
	default:
		err = fmt.Errorf("there is no tool %q; the tools are bash, read, edit and write", name)
	}
	if err != nil {
		result.Text = strings.TrimSpace(result.Text + "\nError: " + err.Error())
	}
	return result
}

func (t *Toolbox) path(args map[string]any) string {
	path := textArgument(args, "path")
	if rest, home := strings.CutPrefix(path, "~/"); home {
		path = filepath.Join(os.Getenv("HOME"), rest)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(t.Dir, path)
	}
	return filepath.Clean(path)
}

func (t *Toolbox) environment() []string {
	kept := []string{"PAGER=cat", "GIT_PAGER=cat"}
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		hidden := false
		for _, secret := range t.HiddenEnv {
			hidden = hidden || name == secret
		}
		if !hidden {
			kept = append(kept, entry)
		}
	}
	return kept
}

func (t *Toolbox) bash(ctx context.Context, args map[string]any) (Result, error) {
	if err := missing("bash", args, bashUsage, "command"); err != nil {
		return Result{}, err
	}
	timeout := t.CommandTimeout
	if seconds := numberArgument(args, "timeout"); seconds > 0 {
		timeout = time.Duration(min(seconds, 86_400) * float64(time.Second))
	}
	if err := os.MkdirAll(t.OutputDir, 0o755); err != nil {
		return Result{}, err
	}
	t.runs++
	saved := filepath.Join(t.OutputDir, fmt.Sprintf("bash-%04d.log", t.runs))
	output, err := os.Create(saved)
	if err != nil {
		return Result{}, err
	}
	defer output.Close()
	shell := "bash"
	if _, err := exec.LookPath(shell); err != nil {
		shell = "sh"
	}
	command := exec.Command(shell, "-c", textArgument(args, "command"))
	command.Dir, command.Env = t.Dir, t.environment()
	command.Stdout, command.Stderr = output, output
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	began := time.Now()
	if err := command.Start(); err != nil {
		return Result{}, err
	}
	ended := make(chan error, 1)
	go func() { ended <- command.Wait() }()
	stopped := false
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	select {
	case err = <-ended:
	case <-ctx.Done():
		stopped, err = true, stop(command.Process.Pid, ended)
	case <-deadline.C:
		stopped, err = true, stop(command.Process.Pid, ended)
	}
	body, readErr := os.ReadFile(saved)
	if readErr != nil {
		return Result{}, readErr
	}
	text := shorten(strings.TrimRight(collapseProgress(strings.ToValidUTF8(string(body), "\uFFFD")), "\n"), commandOutputLimit, saved)
	if text == "" {
		text = "(no output)"
	}
	return Result{Text: text + "\n" + t.ending(err, stopped, timeout, time.Since(began))}, nil
}

func (t *Toolbox) ending(err error, stopped bool, timeout, took time.Duration) string {
	state := "exit 0"
	var exit *exec.ExitError
	switch {
	case stopped:
		state = fmt.Sprintf("stopped after the %s limit; jobs started with & still run. Pass a larger timeout if it needs longer", timeout)
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		state = fmt.Sprintf("exit %d", exit.ExitCode())
	case err != nil:
		state = err.Error()
	}
	return fmt.Sprintf("[%s | took %s | %s since the start]", state, took.Round(100*time.Millisecond), time.Since(t.Started).Round(time.Second))
}

func stop(pid int, ended <-chan error) error {
	signalForeground(pid, syscall.SIGTERM)
	select {
	case err := <-ended:
		signalForeground(pid, syscall.SIGKILL)
		return err
	case <-time.After(killGrace):
	}
	signalForeground(pid, syscall.SIGKILL)
	_ = syscall.Kill(pid, syscall.SIGKILL)
	return <-ended
}

func (t *Toolbox) read(args map[string]any) (Result, error) {
	if err := missing("read", args, readUsage, "path"); err != nil {
		return Result{}, err
	}
	path := t.path(args)
	info, err := os.Stat(path)
	if err != nil {
		return Result{}, err
	}
	if info.IsDir() {
		entries, err := os.ReadDir(path)
		if err != nil {
			return Result{}, err
		}
		var list strings.Builder
		for _, entry := range entries {
			list.WriteString(entry.Name())
			if entry.IsDir() {
				list.WriteByte('/')
			}
			list.WriteByte('\n')
		}
		return Result{Text: path + " is a folder:\n" + shorten(list.String(), commandOutputLimit, "")}, nil
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return Result{}, err
	}
	if kind := http.DetectContentType(body); strings.HasPrefix(kind, "image/") && !strings.Contains(kind, "svg") {
		return t.image(path, kind, body), nil
	}
	if bytes.IndexByte(body[:min(len(body), 8000)], 0) >= 0 {
		return Result{}, fmt.Errorf("%s is a binary file of %d bytes; look at it with a command such as file, xxd or strings", path, len(body))
	}
	if len(body) == 0 {
		return Result{Text: path + " is empty"}, nil
	}
	lines := strings.SplitAfter(string(body), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	first := max(int(numberArgument(args, "offset")), 1)
	if first > len(lines) {
		return Result{}, fmt.Errorf("%s has only %d lines", path, len(lines))
	}
	count := readLineLimit
	if limit := int(numberArgument(args, "limit")); limit > 0 {
		count = limit
	}
	last, size := first-1, 0
	for last < len(lines) && last-first+1 < count && (size == 0 || size+len(lines[last]) <= fileOutputLimit) {
		size += len(lines[last])
		last++
	}
	text := shorten(strings.Join(lines[first-1:last], ""), fileOutputLimit, path)
	if first > 1 || last < len(lines) {
		text = strings.TrimRight(text, "\n") + fmt.Sprintf("\n[lines %d-%d of %d; pass offset to see others]", first, last, len(lines))
	}
	return Result{Text: text}, nil
}

func (t *Toolbox) image(path, kind string, body []byte) Result {
	switch {
	case !t.Images:
		return Result{Text: fmt.Sprintf("%s is an image (%s, %d bytes), and this model cannot see images. Get at its content with a program instead.", path, kind, len(body))}
	case len(body) > imageByteLimit:
		return Result{Text: fmt.Sprintf("%s is an image of %d bytes, too large to show. Make a smaller copy and read that.", path, len(body))}
	}
	return Result{Text: fmt.Sprintf("%s (%s, %d bytes) is shown in the next message", path, kind, len(body)), Image: "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(body), Name: path}
}

func (t *Toolbox) write(args map[string]any) (Result, error) {
	if err := missing("write", args, writeUsage, "path", "content"); err != nil {
		return Result{}, err
	}
	path, content := t.path(args), textArgument(args, "content")
	_, statErr := os.Stat(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return Result{}, err
	}
	verb := "Replaced"
	if errors.Is(statErr, os.ErrNotExist) {
		verb = "Created"
	}
	return Result{Text: fmt.Sprintf("%s %s (%d lines, %d bytes)", verb, path, strings.Count(content, "\n")+1, len(content))}, nil
}
