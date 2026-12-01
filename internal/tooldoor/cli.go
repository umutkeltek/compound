package tooldoor

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"compound/internal/home"
)

const usage = `usage:
  compound tools find <words...> [--limit N] [--json] [--home P]
      the tools that match, as call signatures, and whether each one is allowed
  compound tools run (<script.ts>|-) [--timeout DUR] [--json] [--home P]
      run a short script in a sandbox: no files, no settings, no network except the tool gateway;
      call tools as await tools.<server>.<tool>({...}) and print results with console.log
  compound tools call <server> <tool> [--args JSON] [--work WORK_ID] [--json] [--home P]
      call one tool directly: read-only tools at once, acting tools only when Compound policy allows the action
  compound tools refresh [--json] [--home P]
      re-read every tool server's tool list through mcporter into the catalog
  compound tools policy [--json] [--home P]
      the imported read-only tool list
  compound tools policy-import <policy.json> [--json] [--home P]
      replace the read-only tool list (schema ` + PolicySchema + `)
  compound tools runs [--recent N] [--json] [--home P]
      recent runs: which tools each script called, allowed or refused, without arguments or results`

func RunCLI(args []string) {
	os.Exit(Main(args, os.Stdin, os.Stdout, os.Stderr))
}

func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stdout, usage)
		return 0
	}
	sub, rest := args[0], args[1:]
	fs := flag.NewFlagSet("tools "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "")
	homeFlag := fs.String("home", "", "")
	limit := fs.Int("limit", DefaultFindLimit, "")
	recent := fs.Int("recent", 10, "")
	timeout := fs.Duration("timeout", 0, "")
	callArgs := fs.String("args", "", "")
	workID := fs.String("work", "", "")
	positional, err := parseInterspersed(fs, rest)
	if err != nil {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	homePath, err := home.Resolve(*homeFlag)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	switch sub {
	case "find":
		return cliFind(homePath, strings.Join(positional, " "), *limit, *asJSON, stdout, stderr)
	case "run":
		if len(positional) != 1 {
			fmt.Fprintln(stderr, "usage: compound tools run (<script.ts>|-) [--timeout DUR] [--json]")
			return 2
		}
		return cliRun(homePath, positional[0], *timeout, *asJSON, stdin, stdout, stderr)
	case "call":
		if len(positional) != 2 {
			fmt.Fprintln(stderr, "usage: compound tools call <server> <tool> [--args JSON] [--work WORK_ID] [--json]")
			return 2
		}
		return cliCall(homePath, positional[0], positional[1], *callArgs, *workID, *asJSON, stdout, stderr)
	case "refresh":
		return cliRefresh(homePath, *asJSON, stdout, stderr)
	case "policy":
		return cliPolicy(homePath, *asJSON, stdout, stderr)
	case "policy-import":
		if len(positional) != 1 {
			fmt.Fprintln(stderr, "usage: compound tools policy-import <policy.json>")
			return 2
		}
		return cliPolicyImport(homePath, positional[0], *asJSON, stdout, stderr)
	case "runs":
		return cliRuns(homePath, *recent, *asJSON, stdout, stderr)
	}
	fmt.Fprintln(stderr, usage)
	return 2
}

func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}
		if args[0] == "-" {
			positional = append(positional, "-")
			args = args[1:]
			continue
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

func cliFind(homePath, query string, limit int, asJSON bool, stdout, stderr io.Writer) int {
	text, results, err := FindText(homePath, query, limit)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if asJSON {
		return writeJSON(stdout, stderr, results)
	}
	fmt.Fprint(stdout, text)
	return 0
}

func FindText(homePath, query string, limit int) (string, []FindResult, error) {
	if strings.TrimSpace(query) == "" {
		return "", nil, errors.New("say what the tool should do, for example: compound tools find search console clicks")
	}
	catalog, err := LoadCatalog(homePath)
	if err != nil {
		return "", nil, err
	}
	policy, err := LoadPolicy(homePath)
	if err != nil {
		return "", nil, err
	}
	results := Find(catalog, policy.Policy, query, limit)
	var b strings.Builder
	if len(results) == 0 {
		fmt.Fprintf(&b, "No tool matches %q among %d tools on %d servers.\n", query, catalog.ToolCount(), len(catalog.Servers))
		return b.String(), results, nil
	}
	if age := catalog.Age(time.Now()); age > CatalogStaleAfter {
		fmt.Fprintf(&b, "Note: the tool list is %d days old; `compound tools refresh` re-reads it.\n", int(age.Hours()/24))
	}
	for _, result := range results {
		state := "allowed, read-only"
		switch {
		case !result.Allowed:
			state = "refused: " + result.Reason
		case result.Mode == "act":
			state = result.Reason
		}
		fmt.Fprintf(&b, "%s\n  %s\n  [%s]\n", result.Signature, result.Description, state)
	}
	b.WriteString("Read tools: chain them in compound_tools_run (const r = await tools.<server>.<tool>({...}); console.log(JSON.stringify(r));). Acting tools and pictures: compound_tools_call {server, tool, args}.\n")
	return b.String(), results, nil
}

func cliRun(homePath, source string, timeout time.Duration, asJSON bool, stdin io.Reader, stdout, stderr io.Writer) int {
	var script []byte
	var err error
	if source == "-" {
		script, err = io.ReadAll(io.LimitReader(stdin, MaxScriptBytes+1))
	} else {
		script, err = os.ReadFile(source)
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	door, err := OpenDoor(homePath)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	outcome, runErr := door.Run(ctx, RunOptions{Script: string(script), Timeout: timeout, Caller: "cli"})
	if asJSON {
		payload := struct {
			RunOutcome
			Refusal string `json:"refusal,omitempty"`
		}{RunOutcome: outcome}
		if runErr != nil {
			payload.Refusal = runErr.Error()
		}
		writeJSON(stdout, stderr, payload)
	} else {
		fmt.Fprint(stdout, RunText(outcome, runErr))
	}
	if runErr != nil {
		return 1
	}
	if outcome.ExitCode != 0 {
		return 3
	}
	return 0
}

func RunText(outcome RunOutcome, runErr error) string {
	var b strings.Builder
	if runErr != nil {
		fmt.Fprintf(&b, "Refused: %v\n", runErr)
	}
	if outcome.Output != "" {
		b.WriteString(outcome.Output)
		if !strings.HasSuffix(outcome.Output, "\n") {
			b.WriteString("\n")
		}
	}
	if outcome.OutputTruncated {
		b.WriteString("[output cut at the size limit]\n")
	}
	if outcome.TimedOut {
		b.WriteString("[stopped at the time limit]\n")
	}
	if runErr == nil && outcome.ExitCode != 0 && outcome.Errors != "" {
		fmt.Fprintf(&b, "[script failed, exit %d]\n%s\n", outcome.ExitCode, strings.TrimSpace(outcome.Errors))
	}
	allowed, refused := 0, 0
	for _, call := range outcome.Calls {
		if call.Decision == decisionAllowed {
			allowed++
		} else {
			refused++
		}
	}
	fmt.Fprintf(&b, "[run %s: %d tool calls, %d refused]\n", outcome.RunID, allowed, refused)
	return b.String()
}

func cliRefresh(homePath string, asJSON bool, stdout, stderr io.Writer) int {
	catalog, err := RefreshCatalog(context.Background(), homePath, ResolveBinaries(), time.Now())
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if asJSON {
		return writeJSON(stdout, stderr, map[string]any{"servers": len(catalog.Servers), "tools": catalog.ToolCount(), "observed_at": catalog.ObservedAt, "path": CatalogPath(homePath)})
	}
	withTools := 0
	for _, server := range catalog.Servers {
		if len(server.Tools) > 0 {
			withTools++
		}
	}
	fmt.Fprintf(stdout, "Tool catalog: %d tools on %d of %d servers (%s)\n", catalog.ToolCount(), withTools, len(catalog.Servers), CatalogPath(homePath))
	return 0
}

func cliPolicy(homePath string, asJSON bool, stdout, stderr io.Writer) int {
	loaded, err := LoadPolicy(homePath)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if asJSON {
		return writeJSON(stdout, stderr, map[string]any{"present": loaded.Present, "revision": loaded.Revision, "policy": loaded.Policy})
	}
	if !loaded.Present {
		fmt.Fprintln(stdout, "No read-only tool list imported: every tool is refused.")
		return 0
	}
	fmt.Fprintf(stdout, "Read-only tool list %s\n", loaded.Revision)
	for _, entry := range loaded.Policy.ReadOnly {
		line := fmt.Sprintf("  %s: %s", entry.Server, strings.Join(entry.Tools, ", "))
		if len(entry.Except) > 0 {
			line += " (except " + strings.Join(entry.Except, ", ") + ")"
		}
		fmt.Fprintf(stdout, "%s — %s\n", line, entry.Reason)
	}
	return 0
}

func cliPolicyImport(homePath, source string, asJSON bool, stdout, stderr io.Writer) int {
	record, err := ImportPolicy(homePath, source, time.Now())
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if asJSON {
		return writeJSON(stdout, stderr, record)
	}
	fmt.Fprintf(stdout, "Imported %d read-only and %d act entries (%s); previous %s\n", record.EntryCount, record.ActCount, record.SourceRevision, emptyAs(record.PreviousRevision, "none"))
	return 0
}

func cliRuns(homePath string, recent int, asJSON bool, stdout, stderr io.Writer) int {
	runs, err := RecentRuns(homePath, recent)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if asJSON {
		return writeJSON(stdout, stderr, runs)
	}
	if len(runs) == 0 {
		fmt.Fprintln(stdout, "No tool door runs yet.")
		return 0
	}
	for _, run := range runs {
		var calls []string
		for _, call := range run.Calls {
			calls = append(calls, fmt.Sprintf("%s.%s=%s", call.Server, call.Tool, call.Decision))
		}
		status := fmt.Sprintf("exit %d", run.ExitCode)
		if run.Refusal != "" {
			status = "refused"
		}
		fmt.Fprintf(stdout, "%s %s %s %s\n", run.StartedAt, run.Caller, status, strings.Join(calls, " "))
	}
	return 0
}

func emptyAs(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func writeJSON(stdout, stderr io.Writer, value any) int {
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

func cliCall(homePath, server, tool, args, workID string, asJSON bool, stdout, stderr io.Writer) int {
	door, err := OpenDoor(homePath)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	outcome, callErr := door.Call(ctx, CallOptions{Server: server, Tool: tool, Args: json.RawMessage(args), WorkID: workID, Caller: "cli"})
	if asJSON {
		payload := struct {
			CallOutcome
			Refusal string `json:"refusal,omitempty"`
		}{CallOutcome: outcome}
		if callErr != nil {
			payload.Refusal = callErr.Error()
		}
		writeJSON(stdout, stderr, payload)
	} else {
		fmt.Fprintln(stdout, CallContent(outcome, callErr)[0].Text)
	}
	if callErr != nil {
		return 1
	}
	return 0
}
