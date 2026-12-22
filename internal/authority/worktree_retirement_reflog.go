package authority

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"compound/internal/envelope"
)

const retirementReflogPinMessage = "compound worktree retirement: pin reflog commit"

type retirementLockedRefCheckKey struct{}

type retirementLockedRefCheck struct {
	ref   string
	tip   string
	check func() error
	ran   bool
}

var afterRetirementRefTransactionPrepared = func(repo, ref string) {}

func retirementReflogPinRef(planID, commit string) string {
	return "refs/retired/" + planID + "/reflog/" + commit
}

const gitShowRefFormat = "--show-ref-format"

func retirementRefStorageFormat(ctx context.Context, git WorktreeRetirementGit, root string) (string, error) {
	format, err := git.Run(ctx, root, "rev-parse", gitShowRefFormat)
	if err != nil {
		return "", err
	}
	if gitPredatesRefFormats := strings.TrimSpace(format) == gitShowRefFormat; gitPredatesRefFormats {
		format, err = git.Run(ctx, root, "config", "--default", "files", "--get", "extensions.refStorage")
	}
	return strings.TrimSpace(format), err
}

func retirementCandidateReflogPath(ctx context.Context, git WorktreeRetirementGit, plan WorktreeRetirementPlan) (string, error) {
	format, err := retirementRefStorageFormat(ctx, git, plan.RepoRoot)
	if err != nil {
		return "", fmt.Errorf("read ref storage format: %w", err)
	}
	if format != "files" {
		return "", fmt.Errorf("ref storage %q keeps reflogs where retirement cannot read them; refusing to delete %s", format, plan.CandidateRef)
	}
	path, err := git.Run(ctx, plan.RepoRoot, "rev-parse", "--path-format=absolute", "--git-path", "logs/"+plan.CandidateRef)
	if err != nil {
		return "", fmt.Errorf("locate candidate reflog: %w", err)
	}
	if path = strings.TrimSpace(path); !filepath.IsAbs(path) {
		return "", fmt.Errorf("candidate reflog path %q is not absolute", path)
	}
	return path, nil
}

func readRetirementReflogCommits(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read candidate reflog %s: %w", path, err)
	}
	seen := map[string]bool{}
	var commits []string
	for number, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Fields(strings.SplitN(line, "\t", 2)[0])
		if len(fields) < 2 || !envelope.ValidFullGitObjectID(fields[0]) || !envelope.ValidFullGitObjectID(fields[1]) {
			return nil, fmt.Errorf("candidate reflog %s line %d is not a reflog entry", path, number+1)
		}
		for _, id := range fields[:2] {
			if strings.Trim(id, "0") == "" || seen[id] {
				continue
			}
			seen[id] = true
			commits = append(commits, id)
		}
	}
	return commits, nil
}

func retirementSealedHistory(ctx context.Context, plan WorktreeRetirementPlan) (map[string]bool, error) {
	if len(plan.RecoveryProofs) == 0 {
		return nil, fmt.Errorf("no sealed recovery bundle to read the sealed history from")
	}
	proof := plan.RecoveryProofs[0]
	header, err := readRetirementBundleHeader(proof.Path)
	if err != nil {
		return nil, err
	}
	objectFormat, err := retirementBundleObjectFormat(header)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", proof.Path, err)
	}
	ctx, cancel := context.WithTimeout(ctx, retirementRecoveryRestoreTimeout)
	defer cancel()
	scratch, err := os.MkdirTemp("", "compound-retirement-history-")
	if err != nil {
		return nil, fmt.Errorf("read sealed history: %w", err)
	}
	defer os.RemoveAll(scratch)
	repo := filepath.Join(scratch, "repo.git")
	if _, err := runRetirementScratchGit(ctx, scratch, "init", "--bare", "--quiet", "--object-format="+objectFormat, repo); err != nil {
		return nil, fmt.Errorf("read sealed history: %w", err)
	}
	for _, args := range [][]string{
		{"bundle", "unbundle", proof.Path},
		{"update-ref", "refs/sealed/tip", plan.CandidateTip},
	} {
		if _, err := runRetirementScratchGit(ctx, repo, args...); err != nil {
			return nil, fmt.Errorf("read sealed history from %s: %w", proof.Path, err)
		}
	}
	out, err := runRetirementScratchGit(ctx, repo, "rev-list", "refs/sealed/tip")
	if err != nil {
		return nil, fmt.Errorf("read sealed history from %s: %w", proof.Path, err)
	}
	history := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if id := strings.TrimSpace(line); envelope.ValidFullGitObjectID(id) {
			history[id] = true
		}
	}
	if !history[plan.CandidateTip] {
		return nil, fmt.Errorf("sealed history from %s does not hold the candidate tip", proof.Path)
	}
	return history, nil
}

func retirementReflogCommitsOffHistory(commits []string, history map[string]bool) []string {
	var off []string
	for _, commit := range commits {
		if !history[commit] {
			off = append(off, commit)
		}
	}
	return off
}

func pinRetirementReflogCommits(ctx context.Context, git WorktreeRetirementGit, plan WorktreeRetirementPlan, commits []string) ([]string, error) {
	pins := make([]string, 0, len(commits))
	for _, commit := range commits {
		pin := retirementReflogPinRef(plan.ID, commit)
		zero := strings.Repeat("0", len(commit))
		if _, err := git.Run(ctx, plan.RepoRoot, "update-ref", "-m", retirementReflogPinMessage, "--no-deref", pin, commit, zero); err != nil {
			current, resolveErr := retirementResolveCommit(ctx, git, plan.RepoRoot, pin)
			if resolveErr != nil || current != commit {
				return nil, fmt.Errorf("pin reflog commit %s at %s: %w", commit, pin, err)
			}
		}
		pins = append(pins, pin)
	}
	return pins, nil
}

func verifyRetirementReflogPins(ctx context.Context, git WorktreeRetirementGit, plan WorktreeRetirementPlan, commits []string) error {
	for _, commit := range commits {
		pin := retirementReflogPinRef(plan.ID, commit)
		current, err := retirementResolveCommit(ctx, git, plan.RepoRoot, pin)
		if err != nil || current != commit {
			return fmt.Errorf("reflog pin %s no longer holds %s", pin, commit)
		}
	}
	return nil
}

func storeRetirementReflogBundle(ctx context.Context, git WorktreeRetirementGit, homePath string, plan WorktreeRetirementPlan, pins, commits []string) (WorktreeRetirementRecoveryProof, error) {
	dir, err := ensureRetirementRecoveryStoreDir(homePath)
	if err != nil {
		return WorktreeRetirementRecoveryProof{}, err
	}
	scratch, err := os.MkdirTemp("", "compound-retirement-reflog-")
	if err != nil {
		return WorktreeRetirementRecoveryProof{}, fmt.Errorf("bundle reflog pins: %w", err)
	}
	defer os.RemoveAll(scratch)
	path := filepath.Join(scratch, "reflog.bundle")
	if _, err := git.Run(ctx, plan.RepoRoot, append([]string{"--no-replace-objects", "bundle", "create", "--quiet", path}, pins...)...); err != nil {
		return WorktreeRetirementRecoveryProof{}, fmt.Errorf("bundle reflog pins: %w", err)
	}
	header, err := readRetirementBundleHeader(path)
	if err != nil {
		return WorktreeRetirementRecoveryProof{}, err
	}
	heads := map[string]bool{}
	for _, line := range header {
		if strings.HasPrefix(line, "-") {
			return WorktreeRetirementRecoveryProof{}, fmt.Errorf("reflog pin bundle needs prerequisite commits")
		}
		if fields := strings.Fields(line); len(fields) == 2 && !strings.HasPrefix(line, "@") {
			heads[fields[0]] = true
		}
	}
	objectFormat, err := retirementBundleObjectFormat(header)
	if err != nil {
		return WorktreeRetirementRecoveryProof{}, err
	}
	for _, commit := range commits {
		if !heads[commit] {
			return WorktreeRetirementRecoveryProof{}, fmt.Errorf("reflog pin bundle does not hold %s as a head", commit)
		}
		if err := restoreRetirementRecoveryBundle(ctx, path, objectFormat, commit); err != nil {
			return WorktreeRetirementRecoveryProof{}, err
		}
	}
	hexDigest, err := hashRetirementRecoveryFile(ctx, path)
	if err != nil {
		return WorktreeRetirementRecoveryProof{}, err
	}
	target := filepath.Join(dir, hexDigest+".bundle")
	immutable, err := storeRetirementRecoveryFile(ctx, path, target, hexDigest)
	if err != nil {
		return WorktreeRetirementRecoveryProof{}, err
	}
	if !immutable {
		return WorktreeRetirementRecoveryProof{}, fmt.Errorf("%w: reflog pin bundle %s could not be made immutable", errRetirementSealUnavailable, target)
	}
	if err := syncRetirementStoreDir(dir); err != nil {
		return WorktreeRetirementRecoveryProof{}, fmt.Errorf("sync recovery bundle store %s: %w", dir, err)
	}
	return WorktreeRetirementRecoveryProof{
		Reference: "sha256-file:" + hexDigest + ":" + target,
		Kind:      "sha256-file", Digest: "sha256:" + hexDigest, Path: target,
	}, nil
}

func deleteRetirementCandidateRef(ctx context.Context, git WorktreeRetirementGit, homePath string, plan WorktreeRetirementPlan, pending *WorktreeRetirementPending, persist func() error) error {
	logPath, err := retirementCandidateReflogPath(ctx, git, plan)
	if err != nil {
		return err
	}
	commits, err := readRetirementReflogCommits(logPath)
	if err != nil {
		return err
	}
	history, err := retirementSealedHistory(ctx, plan)
	if err != nil {
		return err
	}
	off := retirementReflogCommitsOffHistory(commits, history)
	pinned := map[string]bool{}
	if len(off) > 0 {
		pins, err := pinRetirementReflogCommits(ctx, git, plan, off)
		if err != nil {
			return err
		}
		proof, err := storeRetirementReflogBundle(ctx, git, homePath, plan, pins, off)
		if err != nil {
			return err
		}
		pending.ReflogPins, pending.ReflogBundle = off, &proof
		if err := persist(); err != nil {
			return err
		}
		for _, commit := range off {
			pinned[commit] = true
		}
	}
	if pending.ReflogBundle != nil {
		if err := verifyRetirementStoredCopy(ctx, *pending.ReflogBundle); err != nil {
			return err
		}
	}
	check := func() error {
		lockedPath, err := retirementCandidateReflogPath(ctx, git, plan)
		if err != nil {
			return err
		}
		if lockedPath != logPath {
			return fmt.Errorf("candidate reflog moved from %s to %s during the delete", logPath, lockedPath)
		}
		again, err := readRetirementReflogCommits(logPath)
		if err != nil {
			return err
		}
		for _, commit := range again {
			if !pinned[commit] && !history[commit] {
				return fmt.Errorf("reflog of %s names commit %s that is neither in the sealed history nor pinned", plan.CandidateRef, commit)
			}
		}
		return verifyRetirementReflogPins(ctx, git, plan, off)
	}
	guard := &retirementLockedRefCheck{ref: plan.CandidateRef, tip: plan.CandidateTip, check: check}
	lockedCtx := context.WithValue(ctx, retirementLockedRefCheckKey{}, guard)
	if _, err := git.Run(lockedCtx, plan.RepoRoot, "update-ref", "-d", "--no-deref", plan.CandidateRef, plan.CandidateTip); err != nil {
		return err
	}
	if !guard.ran {
		return fmt.Errorf("candidate ref %s was deleted without the locked reflog check", plan.CandidateRef)
	}
	return nil
}

func retirementLockedRefDeleteRequested(ctx context.Context, args []string) *retirementLockedRefCheck {
	guard, ok := ctx.Value(retirementLockedRefCheckKey{}).(*retirementLockedRefCheck)
	if !ok || guard == nil {
		return nil
	}
	if len(args) != 5 || args[0] != "update-ref" || args[1] != "-d" || args[2] != "--no-deref" || args[3] != guard.ref || args[4] != guard.tip {
		return nil
	}
	return guard
}

func runRetirementLockedRefDelete(ctx context.Context, repo string, guard *retirementLockedRefCheck) (string, error) {
	gitArgs := []string{"-c", "core.hooksPath=" + os.DevNull, "-C", repo, "update-ref", "--stdin"}
	cmd := exec.CommandContext(ctx, "git", gitArgs...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", err
	}
	replies := bufio.NewReader(stdout)
	fail := func(cause error) (string, error) {
		_ = stdin.Close()
		_ = cmd.Wait()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		exitCode := -1
		if cmd.ProcessState != nil {
			exitCode = cmd.ProcessState.ExitCode()
		}
		output := strings.TrimSpace(stderr.String())
		if cause != nil {
			output = strings.TrimSpace(cause.Error() + "\n" + output)
		}
		return output, &WorktreeRetirementCommandError{Argv: append([]string{"git"}, gitArgs...), ExitCode: exitCode, Output: output}
	}
	send := func(command, want string) error {
		if _, err := fmt.Fprintf(stdin, "%s\n", command); err != nil {
			return err
		}
		if want == "" {
			return nil
		}
		line, err := replies.ReadString('\n')
		if err != nil {
			return fmt.Errorf("update-ref --stdin stopped before %q", want)
		}
		if strings.TrimSpace(line) != want {
			return fmt.Errorf("update-ref --stdin answered %q, want %q", strings.TrimSpace(line), want)
		}
		return nil
	}
	steps := [][2]string{
		{"start", "start: ok"},
		{"option no-deref", ""},
		{"delete " + guard.ref + " " + guard.tip, ""},
		{"prepare", "prepare: ok"},
	}
	for _, step := range steps {
		if err := send(step[0], step[1]); err != nil {
			return fail(err)
		}
	}
	afterRetirementRefTransactionPrepared(repo, guard.ref)
	guard.ran = true
	if checkErr := guard.check(); checkErr != nil {
		if err := send("abort", "abort: ok"); err != nil {
			return fail(errors.Join(checkErr, err))
		}
		return fail(fmt.Errorf("ref transaction aborted, %s kept: %w", guard.ref, checkErr))
	}
	if err := send("commit", "commit: ok"); err != nil {
		return fail(err)
	}
	if err := stdin.Close(); err != nil {
		return fail(err)
	}
	if err := cmd.Wait(); err != nil {
		return fail(err)
	}
	return "", nil
}
