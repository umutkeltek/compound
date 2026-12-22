package agentloop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const usageText = `compound-agent: a small coding agent that checks its work before it says it is done

  compound-agent run --base-url URL --model NAME [options] < task.md
  compound-agent version

`

func CLI(args []string, version string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	switch args[0] {
	case "version", "--version":
		fmt.Fprintln(stdout, version)
		return 0
	case "run":
		return runCommand(args[1:], version, stdin, stdout, stderr)
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usageText)
		return 0
	}
	fmt.Fprintf(stderr, "unknown command %q\n%s", args[0], usageText)
	return 2
}

func runCommand(args []string, version string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("compound-agent run", flag.ContinueOnError)
	flags.SetOutput(stderr)
	baseURL := flags.String("base-url", os.Getenv("COMPOUND_AGENT_BASE_URL"), "Chat Completions address, ending before /chat/completions")
	model := flags.String("model", os.Getenv("COMPOUND_AGENT_MODEL"), "model name to ask for")
	keyEnv := flags.String("key-env", "COMPOUND_AGENT_API_KEY", "environment variable that holds the API key")
	effort := flags.String("effort", "", "reasoning effort to ask for; empty leaves it to the model")
	window := flags.Int("context-window", 131_072, "the model's context window, in tokens")
	maxOutput := flags.Int("max-output-tokens", 32_768, "the model's longest reply, in tokens")
	images := flags.Bool("images", false, "the model can see images")
	dir := flags.String("dir", ".", "folder to work in")
	taskFile := flags.String("task-file", "", "file with the task; without it the task is read from standard input")
	trajectoryPath := flags.String("trajectory", "", "write the run record (ATIF) to this file")
	timeout := flags.Duration("command-timeout", 5*time.Minute, "time limit for a shell command that sets none")
	rechecks := flags.Int("rechecks", 1, "how often the agent must check its result against the task before it may finish")
	configFile := flags.String("config", "", "JSON file with any of these options by name; an option given on the command line wins")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	err := applyConfig(flags, *configFile)
	var task string
	if err == nil {
		task, err = readTask(*taskFile, flags.Args(), stdin)
	}
	if err == nil && (*baseURL == "" || *model == "") {
		err = errors.New("--base-url and --model are required")
	}
	if err == nil && (*window < 8_192 || *maxOutput < 1 || *rechecks < 0) {
		err = errors.New("--context-window must be at least 8192, --max-output-tokens positive and --rechecks not negative")
	}
	folder, dirErr := filepath.Abs(*dir)
	if err = errors.Join(err, dirErr); err != nil {
		fmt.Fprintln(stderr, "compound-agent:", err)
		return 2
	}
	log := func(format string, args ...any) { fmt.Fprintf(stderr, "compound-agent: "+format+"\n", args...) }
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	outcome, err := Run(ctx, Config{
		Dir: folder, Task: task, Version: version, ContextWindow: *window, MaxOutputTokens: *maxOutput, Images: *images,
		CommandTimeout: *timeout, OutputDir: filepath.Join(os.TempDir(), fmt.Sprintf("compound-agent-%d", os.Getpid())),
		Rechecks: *rechecks, TrajectoryPath: *trajectoryPath, HiddenEnv: []string{*keyEnv}, Log: log,
		Client: &Client{
			BaseURL: *baseURL, Key: os.Getenv(*keyEnv), Model: *model, Effort: *effort, IdleTimeout: 15 * time.Minute, MaxRetries: 8,
			Backoff: defaultBackoff, Log: log,
			HTTP: &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: 30 * time.Second}).DialContext}},
		},
	})
	log("%d model calls, %d tokens in (%d cached), %d out, %d recheck(s), files changed by a recheck: %t",
		outcome.ModelCalls, outcome.Usage.Prompt, outcome.Usage.Cached, outcome.Usage.Completion, outcome.Rechecks, outcome.ChangedByRecheck)
	if err != nil {
		log("stopped: %v", err)
		return 1
	}
	fmt.Fprintln(stdout, outcome.Summary)
	return 0
}

func applyConfig(flags *flag.FlagSet, path string) error {
	if path == "" {
		return nil
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var options map[string]any
	if err := decoder.Decode(&options); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	given := map[string]bool{"config": true}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	for name, value := range options {
		if given[name] {
			continue
		}
		if err := flags.Set(name, fmt.Sprint(value)); err != nil {
			return fmt.Errorf("%s: option %q: %w", path, name, err)
		}
	}
	return nil
}

func readTask(path string, rest []string, stdin io.Reader) (string, error) {
	var body []byte
	var err error
	switch {
	case path != "":
		body, err = os.ReadFile(path)
	case len(rest) > 0:
		body = []byte(strings.Join(rest, " "))
	default:
		body, err = io.ReadAll(stdin)
	}
	if err == nil && strings.TrimSpace(string(body)) == "" {
		err = errors.New("the task is empty")
	}
	return string(body), err
}
