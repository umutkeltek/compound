package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"compound/internal/authority/gitrepository"
	"compound/internal/work"
)

func runProofCheckSealedSnapshotContext(
	ctx context.Context,
	repoPath string,
	dryRun bool,
	source gitrepository.Snapshot,
	ciOnly bool,
	ciConsole bool,
	now time.Time,
) (proofCheckReport, error) {
	originalRepo, err := resolveProofCheckRepo(repoPath)
	if err != nil {
		return proofCheckReport{}, err
	}
	ctx = context.WithValue(ctx, proofCheckCacheOriginKey{}, originalRepo)
	sealedRepo, leftOut, cleanup, err := prepareProofCheckSealedWorkspace(ctx, originalRepo, source)
	if err != nil {
		return proofCheckReport{}, err
	}

	report, runErr := runProofCheckSnapshotContext(
		ctx,
		sealedRepo,
		dryRun,
		source,
		ciOnly,
		ciConsole,
		now,
	)
	if cleanupErr := cleanup(); cleanupErr != nil {
		runErr = errors.Join(runErr, fmt.Errorf("remove sealed proof workspace: %w", cleanupErr))
	}
	report.Repo = originalRepo
	report.Warnings = append(report.Warnings, leftOut...)
	return report, runErr
}

func prepareProofCheckSealedWorkspace(
	ctx context.Context,
	repo string,
	source gitrepository.Snapshot,
) (string, []string, func() error, error) {
	tmpRoot, err := os.MkdirTemp("", "compound-proofcheck-sealed-*")
	if err != nil {
		return "", nil, nil, fmt.Errorf("create sealed proof workspace: %w", err)
	}
	cleanup := func() error { return removeProofCheckSealedWorkspace(tmpRoot) }
	sealedRepo := filepath.Join(tmpRoot, "repo")
	if output, cloneErr := proofCheckCommandContext(
		ctx,
		"git",
		"clone",
		"--quiet",
		"--shared",
		"--no-checkout",
		"--",
		repo,
		sealedRepo,
	).CombinedOutput(); cloneErr != nil {
		cleanupErr := cleanup()
		return "", nil, nil, fmt.Errorf(
			"clone sealed proof workspace: %w",
			errors.Join(
				fmt.Errorf("%w: %s", cloneErr, strings.TrimSpace(string(output))),
				cleanupErr,
			),
		)
	}
	if output, checkoutErr := proofCheckCommandContext(
		ctx,
		"git",
		"-C",
		sealedRepo,
		"-c",
		"advice.detachedHead=false",
		"checkout",
		"--quiet",
		"--detach",
		"--force",
		source.HeadSHA,
	).CombinedOutput(); checkoutErr != nil {
		cleanupErr := cleanup()
		return "", nil, nil, fmt.Errorf(
			"checkout sealed proof head %s: %w",
			source.HeadSHA,
			errors.Join(
				fmt.Errorf("%w: %s", checkoutErr, strings.TrimSpace(string(output))),
				cleanupErr,
			),
		)
	}
	leftOut, err := work.CopyProofCeremonyInputs(ctx, repo, sealedRepo, proofCheckCommandContext)
	if err != nil {
		return "", nil, nil, errors.Join(err, cleanup())
	}
	return sealedRepo, leftOut, cleanup, nil
}

// removeProofCheckSealedWorkspace removes a workspace that may hold read-only
// folders. Copied ceremony inputs keep their source modes, and a folder its owner
// cannot write refuses every unlink inside it, so one read-only private folder
// would otherwise turn a finished battery into a cleanup error with no report.
// The walk does not follow symlinks, so it only changes modes inside the workspace.
func removeProofCheckSealedWorkspace(root string) error {
	err := os.RemoveAll(root)
	if err == nil || !errors.Is(err, fs.ErrPermission) {
		return err
	}
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, entryErr error) error {
		if entryErr != nil {
			return entryErr
		}
		if !entry.IsDir() {
			return nil
		}
		return os.Chmod(path, 0o700)
	})
	if walkErr != nil {
		return errors.Join(err, walkErr)
	}
	return os.RemoveAll(root)
}
