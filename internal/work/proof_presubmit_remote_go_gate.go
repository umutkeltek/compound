package work

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"compound/internal/authority/gitrepository"
	"compound/internal/proofscope"
)

type PresubmitRemoteEvidence struct {
	RouteDigest    string `json:"route_digest"`
	TreeSHA        string `json:"tree_sha"`
	GOOS           string `json:"goos"`
	GOARCH         string `json:"goarch"`
	GoVersion      string `json:"go_version"`
	LoadStart      string `json:"load_start,omitempty"`
	LoadEnd        string `json:"load_end,omitempty"`
	TarBytes       int64  `json:"tar_bytes"`
	LocalOnlyTests int    `json:"local_only_tests,omitempty"`
}

//go:embed proof_presubmit_remote_go.sh
var presubmitRemoteGoScript string

var (
	presubmitRemoteGoUnsafeID = regexp.MustCompile(`[^A-Za-z0-9_.-]`)
	presubmitRemoteGoStart    = regexp.MustCompile(`(?m)^presubmit-remote: start tree=([0-9a-f]+) goos=(\S+) goarch=(\S+) go=(\S+) load=(\S+)$`)
	presubmitRemoteGoEnd      = regexp.MustCompile(`(?m)^presubmit-remote: end exit=([0-9]+) load=(\S+)$`)
)

func RunPresubmitRemoteGoGate(ctx context.Context, repo string, step ProofCheckStep, state *presubmitRemoteGoState, command presubmitRemoteGoCommand, runLocal func(context.Context, string, ProofCheckStep) ([]byte, error)) ([]byte, *PresubmitRemoteEvidence, error) {
	evidence := &PresubmitRemoteEvidence{RouteDigest: state.digest}
	if state.decisionErr != nil {
		return nil, evidence, state.decisionErr
	}
	testCommand, err := parsePresubmitGoTestCommand(step.Command)
	if err != nil {
		return nil, evidence, err
	}
	localArgv, localPackages, localTests, err := state.localTests(ctx, repo, testCommand)
	if err != nil {
		return nil, evidence, fmt.Errorf("find local-only Go tests: %w", err)
	}
	source := state.authority.SourceSnapshot
	runID := presubmitRemoteGoUnsafeID.ReplaceAllString(state.authority.RunAttemptID+"-"+step.Name, "_")
	tmp, err := os.MkdirTemp("", "compound-presubmit-remote-go-")
	if err != nil {
		return nil, evidence, err
	}
	defer os.RemoveAll(tmp)
	tarPath := filepath.Join(tmp, "source.tar")
	archive := command(ctx, "git", "-C", repo, "archive", "--format=tar", "-o", tarPath, source.HeadSHA)
	output, err := gitrepository.CommandOutput(ctx, archive, true)
	if err != nil {
		return output, evidence, fmt.Errorf("presubmit remote go git archive: %w", err)
	}
	if err := appendPresubmitRemoteGoInputs(ctx, repo, state.mainCheckout, tarPath, state.route.IgnoredInputs); err != nil {
		return nil, evidence, err
	}
	tarFile, err := os.Open(tarPath)
	if err != nil {
		return nil, evidence, err
	}
	defer tarFile.Close()
	info, err := tarFile.Stat()
	if err != nil {
		return nil, evidence, err
	}
	evidence.TarBytes = info.Size()
	if reason := state.workerHoldReason(); reason != "" {
		state.localReason = reason
		output, err := runLocal(ctx, repo, step)
		output, err = CheckLocalGoGate(step, output, err)
		return output, nil, err
	}
	route := state.route
	args := []string{"sh", "-c", presubmitRemoteGoScript, "compound-presubmit", route.Root, runID,
		strconv.FormatInt(evidence.TarBytes, 10), source.TreeSHA, strconv.Itoa(route.GateTimeout), route.Go, "--"}
	ssh := presubmitRemoteGoSSH(ctx, command, route.Host, presubmitRemoteGoShellArgs(append(args, step.Command[1:]...)...))
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		return nil, evidence, err
	}
	defer readEnd.Close()
	defer writeEnd.Close()
	ssh.Stdin = readEnd
	transfer := make(chan error, 1)
	lifelineCtx, stopLifeline := context.WithCancel(ctx)
	defer stopLifeline()
	go func() {
		var transferErr error
		defer func() {
			_ = writeEnd.Close()
			transfer <- transferErr
		}()
		if _, transferErr = io.CopyN(writeEnd, tarFile, evidence.TarBytes); transferErr != nil {
			return
		}
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-lifelineCtx.Done():
				return
			case <-ticker.C:
				if _, err := writeEnd.Write([]byte{'.'}); err != nil {
					return
				}
			}
		}
	}()
	output, runErr := gitrepository.CommandOutput(ctx, ssh, true)
	stopLifeline()
	_ = readEnd.Close()
	_ = writeEnd.Close()
	transferErr := <-transfer

	start := presubmitRemoteGoStart.FindSubmatch(output)
	if start != nil {
		evidence.TreeSHA, evidence.GOOS, evidence.GOARCH, evidence.GoVersion, evidence.LoadStart =
			string(start[1]), string(start[2]), string(start[3]), string(start[4]), string(start[5])
	}
	end := presubmitRemoteGoEnd.FindSubmatch(output)
	if end != nil {
		evidence.LoadEnd = string(end[2])
	}
	output, testErr := goGateOutput(output)
	if runErr != nil {
		if ExitCodeFromRunErr(runErr) == 255 {
			output = bytes.ReplaceAll(output, []byte(route.Host), []byte("<remote-host>"))
		}
		return output, evidence, runErr
	}
	if transferErr != nil {
		return output, evidence, fmt.Errorf("presubmit remote go transfer: %w", transferErr)
	}
	if evidence.TreeSHA != source.TreeSHA || evidence.GOOS != state.hostPlatform.os ||
		evidence.GOARCH != state.hostPlatform.arch || evidence.GoVersion != route.GoVersion {
		err := fmt.Errorf("presubmit remote go missing start marker for the expected tree, Go version and Linux platform")
		return appendPresubmitGoDiagnostic(output, err), evidence, err
	}
	if end == nil || string(end[1]) != "0" {
		err := fmt.Errorf("presubmit remote go missing end marker with exit=0")
		return appendPresubmitGoDiagnostic(output, err), evidence, err
	}
	if err := validatePresubmitGoResults(output, testCommand.packages); err != nil {
		return appendPresubmitGoDiagnostic(output, err), evidence, err
	}
	if testErr != nil {
		return appendPresubmitGoDiagnostic(output, testErr), evidence, testErr
	}
	if localTests == 0 {
		return output, evidence, nil
	}
	evidence.LocalOnlyTests = localTests
	output = appendPresubmitGoLine(output, fmt.Sprintf("presubmit-remote: local-only tests=%d packages=%d", localTests, len(localPackages)))
	step.Command = localArgv
	localOutput, err := runLocal(ctx, repo, step)
	localOutput, testErr = goGateOutput(localOutput)
	output = append(output, localOutput...)
	if err == nil {
		err = validatePresubmitGoResults(localOutput, localPackages)
		if err == nil {
			err = testErr
		}
		if err != nil {
			output = appendPresubmitGoDiagnostic(output, err)
		}
	} else if len(localOutput) == 0 {
		output = appendPresubmitGoDiagnostic(output, err)
	}
	return output, evidence, err
}

func goGateOutput(raw []byte) ([]byte, error) {
	var out bytes.Buffer
	results := &proofscope.GoTestOutput{Out: &out}
	_, _ = results.Write(raw)
	err := results.Finish()
	return out.Bytes(), err
}

func CheckLocalGoGate(step ProofCheckStep, output []byte, err error) ([]byte, error) {
	if len(step.Command) < 3 || step.Command[0] != "go" || step.Command[1] != "test" || step.Command[2] != "-json" {
		return output, err
	}
	output, check := goGateOutput(output)
	if err == nil && check != nil {
		return appendPresubmitGoDiagnostic(output, check), check
	}
	return output, err
}

func validatePresubmitGoResults(output []byte, packages []string) error {
	results := make(map[string]bool, len(packages))
	for line := range bytes.Lines(output) {
		if !bytes.HasPrefix(line, []byte("ok")) && !bytes.HasPrefix(line, []byte("?")) {
			continue
		}
		fields := bytes.Fields(line)
		if len(fields) < 2 || !bytes.Equal(fields[0], []byte("ok")) &&
			!(bytes.Equal(fields[0], []byte("?")) && bytes.HasSuffix(bytes.TrimSpace(line), []byte("[no test files]"))) {
			continue
		}
		pkg := string(fields[1])
		if bytes.Contains(line, []byte("[no tests to run]")) {
			return fmt.Errorf("Go package %s reported [no tests to run]", pkg)
		}
		results[pkg] = true
	}
	for _, pkg := range packages {
		if !results[pkg] {
			return fmt.Errorf("missing Go test result for package %s", pkg)
		}
	}
	return nil
}

func appendPresubmitGoDiagnostic(output []byte, err error) []byte {
	return appendPresubmitGoLine(output, err.Error())
}

func appendPresubmitGoLine(output []byte, line string) []byte {
	if len(output) != 0 && output[len(output)-1] != '\n' {
		output = append(output, '\n')
	}
	return append(append(output, line...), '\n')
}

func presubmitRemoteGoShellArgs(args ...string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
	}
	return strings.Join(quoted, " ")
}

func presubmitRemoteGoVerdict(report ProofCheckReport) string {
	host := "none"
	for _, step := range report.Steps {
		if !strings.HasPrefix(step.Name, "go-test") {
			continue
		}
		if step.PresubmitRemote != nil {
			return "remote"
		}
		if step.Status == "ok" || step.Status == "failed" ||
			(step.Status == "deferred" && strings.Contains(step.SkipReason, "cut this gate")) {
			host = "local"
		}
	}
	if host == "local" {
		for _, warning := range report.Warnings {
			if strings.HasPrefix(warning, presubmitRemoteGoWarning) {
				return "local_fallback"
			}
		}
	}
	return host
}
