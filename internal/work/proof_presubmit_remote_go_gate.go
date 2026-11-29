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

	"compound/internal/authority/gitrepository"
)

type PresubmitRemoteEvidence struct {
	RouteDigest string `json:"route_digest"`
	TreeSHA     string `json:"tree_sha"`
	GOOS        string `json:"goos"`
	GOARCH      string `json:"goarch"`
	GoVersion   string `json:"go_version"`
	LoadStart   string `json:"load_start,omitempty"`
	LoadEnd     string `json:"load_end,omitempty"`
	TarBytes    int64  `json:"tar_bytes"`
}

//go:embed proof_presubmit_remote_go.sh
var presubmitRemoteGoScript string

var (
	presubmitRemoteGoUnsafeID = regexp.MustCompile(`[^A-Za-z0-9_.-]`)
	presubmitRemoteGoStart    = regexp.MustCompile(`(?m)^presubmit-remote: start tree=([0-9a-f]+) goos=(\S+) goarch=(\S+) go=(\S+) load=(\S+)$`)
	presubmitRemoteGoEnd      = regexp.MustCompile(`(?m)^presubmit-remote: end exit=[0-9]+ load=(\S+)$`)
)

func RunPresubmitRemoteGoGate(ctx context.Context, repo string, step ProofCheckStep, state *presubmitRemoteGoState, command presubmitRemoteGoCommand) ([]byte, *PresubmitRemoteEvidence, error) {
	evidence := &PresubmitRemoteEvidence{RouteDigest: state.digest}
	if state.decisionErr != nil {
		return nil, evidence, state.decisionErr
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
	route := state.route
	args := []string{"sh", "-c", presubmitRemoteGoScript, "compound-presubmit", route.Root, runID,
		strconv.FormatInt(evidence.TarBytes, 10), source.TreeSHA, strconv.Itoa(route.GateTimeout), route.Go, "--"}
	ssh := command(ctx, "ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=4", route.Host, "--", presubmitRemoteGoShellArgs(append(args, step.Command[1:]...)...))
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		return nil, evidence, err
	}
	defer readEnd.Close()
	defer writeEnd.Close()
	ssh.Stdin = readEnd
	transfer := make(chan error, 1)
	go func() {
		_, err := io.CopyN(writeEnd, tarFile, evidence.TarBytes)
		transfer <- err
	}()
	output, runErr := gitrepository.CommandOutput(ctx, ssh, true)
	_ = readEnd.Close()
	_ = writeEnd.Close()
	transferErr := <-transfer

	start := presubmitRemoteGoStart.FindSubmatch(output)
	if start != nil {
		evidence.TreeSHA, evidence.GOOS, evidence.GOARCH, evidence.GoVersion, evidence.LoadStart =
			string(start[1]), string(start[2]), string(start[3]), string(start[4]), string(start[5])
	}
	if end := presubmitRemoteGoEnd.FindSubmatch(output); end != nil {
		evidence.LoadEnd = string(end[1])
	}
	if runErr != nil {
		if ExitCodeFromRunErr(runErr) == 255 {
			output = bytes.ReplaceAll(output, []byte(route.Host), []byte("<remote-host>"))
		}
		return output, evidence, runErr
	}
	if transferErr != nil {
		return output, evidence, fmt.Errorf("presubmit remote go transfer: %w", transferErr)
	}
	if evidence.TreeSHA != source.TreeSHA || evidence.GOOS != "linux" || evidence.GoVersion != route.GoVersion {
		return output, evidence, fmt.Errorf("presubmit remote go missing start marker for the expected tree and Linux Go version")
	}
	return output, evidence, nil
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
