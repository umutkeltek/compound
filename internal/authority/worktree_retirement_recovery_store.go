package authority

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	RetirementRecoverySealImmutable   = "immutable"
	RetirementRecoverySealUnavailable = "unavailable"
)

var errRetirementSealUnavailable = errors.New("recovery_store_seal: unavailable")

var (
	sealRetirementStoredCopy        = sealRetirementStoredCopyOnDisk
	retirementStoredCopyIsImmutable = retirementStoredCopyImmutable
	syncRetirementStoreDir          = syncRetirementPath
)

func WorktreeRetirementRecoveryStoreDir(homePath string) string {
	return filepath.Join(homePath, "recovery", "bundles", "sha256")
}

func syncRetirementPath(path string) error {
	handle, err := os.Open(path)
	if err != nil {
		return err
	}
	defer handle.Close()
	return handle.Sync()
}

func ensureRetirementRecoveryStoreDir(homePath string) (string, error) {
	realHome, err := filepath.EvalSymlinks(homePath)
	if err != nil {
		return "", fmt.Errorf("resolve COMPOUND_HOME: %w", err)
	}
	if info, err := os.Lstat(realHome); err != nil || !info.IsDir() {
		return "", fmt.Errorf("COMPOUND_HOME %s is not a directory", realHome)
	}
	synced := []string{realHome}
	leaf := WorktreeRetirementRecoveryStoreDir(realHome)
	rel, err := filepath.Rel(realHome, leaf)
	if err != nil {
		return "", fmt.Errorf("locate recovery bundle store: %w", err)
	}
	dir := realHome
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		dir = filepath.Join(dir, part)
		if err := os.Mkdir(dir, 0o755); err != nil && !os.IsExist(err) {
			return "", fmt.Errorf("create recovery bundle store: %w", err)
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return "", fmt.Errorf("observe recovery bundle store: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", fmt.Errorf("recovery bundle store component %s is not a real directory", dir)
		}
		synced = append(synced, dir)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("resolve recovery bundle store: %w", err)
	}
	if resolved != dir {
		return "", fmt.Errorf("recovery bundle store %s resolves outside COMPOUND_HOME to %s", dir, resolved)
	}
	for i := len(synced) - 1; i >= 0; i-- {
		if err := syncRetirementStoreDir(synced[i]); err != nil {
			return "", fmt.Errorf("sync recovery bundle store %s: %w", synced[i], err)
		}
	}
	return dir, nil
}

func storeWorktreeRetirementRecoveryProofs(ctx context.Context, homePath string, plan WorktreeRetirementPlan) (WorktreeRetirementPlan, string, error) {
	if len(plan.RecoveryProofs) == 0 {
		return plan, "", fmt.Errorf("recovery evidence required before retirement")
	}
	dir, err := ensureRetirementRecoveryStoreDir(homePath)
	if err != nil {
		return plan, "", err
	}
	sealing := RetirementRecoverySealImmutable
	var sealCause error
	byDigest := map[string]WorktreeRetirementRecoveryProof{}
	for _, proof := range plan.RecoveryProofs {
		hexDigest, ok := strings.CutPrefix(proof.Digest, "sha256:")
		if !ok || !validRetirementHex(hexDigest, 64) {
			return plan, "", fmt.Errorf("recovery proof %s has no sha256 digest", proof.Reference)
		}
		if _, done := byDigest[hexDigest]; done {
			continue
		}
		target := filepath.Join(dir, hexDigest+".bundle")
		immutable, err := storeRetirementRecoveryFile(ctx, proof.Path, target, hexDigest)
		if errors.Is(err, errRetirementSealUnavailable) {
			sealCause, immutable, err = errors.Join(sealCause, err), false, nil
		}
		if err != nil {
			return plan, "", err
		}
		if !immutable {
			sealing = RetirementRecoverySealUnavailable
		}
		byDigest[hexDigest] = WorktreeRetirementRecoveryProof{
			Reference: "sha256-file:" + hexDigest + ":" + target,
			Kind:      "sha256-file", Digest: "sha256:" + hexDigest, Path: target,
		}
	}
	if err := syncRetirementStoreDir(dir); err != nil {
		return plan, "", fmt.Errorf("sync recovery bundle store %s: %w", dir, err)
	}
	stored := plan
	stored.RecoveryProofs = make([]WorktreeRetirementRecoveryProof, 0, len(byDigest))
	stored.RecoveryRefs = make([]string, 0, len(byDigest))
	for _, proof := range byDigest {
		stored.RecoveryProofs = append(stored.RecoveryProofs, proof)
	}
	sort.Slice(stored.RecoveryProofs, func(i, j int) bool {
		return stored.RecoveryProofs[i].Reference < stored.RecoveryProofs[j].Reference
	})
	for _, proof := range stored.RecoveryProofs {
		stored.RecoveryRefs = append(stored.RecoveryRefs, proof.Reference)
	}
	return stored, sealing, sealCause
}

func storeRetirementRecoveryFile(ctx context.Context, source, target, hexDigest string) (bool, error) {
	if info, err := os.Lstat(target); err == nil {
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("stored recovery bundle %s is not a regular file", target)
		}
		got, err := hashRetirementRecoveryFile(ctx, target)
		if err != nil {
			return false, err
		}
		if got != hexDigest {
			return false, fmt.Errorf("stored recovery bundle %s does not match its digest", target)
		}
		return finishRetirementStoredCopy(target, info)
	} else if !os.IsNotExist(err) {
		return false, fmt.Errorf("observe stored recovery bundle %s: %w", target, err)
	}
	info, err := os.Stat(source)
	if err != nil {
		return false, fmt.Errorf("stat recovery evidence: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > retirementRecoveryEvidenceLimit {
		return false, fmt.Errorf("recovery evidence %s must be a regular file of at most %d bytes", source, retirementRecoveryEvidenceLimit)
	}
	in, err := os.Open(source)
	if err != nil {
		return false, fmt.Errorf("read recovery evidence: %w", err)
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+hexDigest+".*.tmp")
	if err != nil {
		return false, fmt.Errorf("store recovery bundle: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	hash := sha256.New()
	copied, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(contextReader{ctx: ctx, reader: in}, retirementRecoveryEvidenceLimit+1))
	if err == nil && copied > retirementRecoveryEvidenceLimit {
		err = fmt.Errorf("recovery evidence %s grew over the %d byte limit", source, retirementRecoveryEvidenceLimit)
	}
	if err == nil && hex.EncodeToString(hash.Sum(nil)) != hexDigest {
		err = fmt.Errorf("recovery evidence %s changed before it was stored", source)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(tmpPath, 0o444)
	}
	if err == nil {
		err = os.Rename(tmpPath, target)
	}
	if err != nil {
		return false, fmt.Errorf("store recovery bundle %s: %w", target, err)
	}
	stored, err := os.Lstat(target)
	if err != nil {
		return false, fmt.Errorf("observe stored recovery bundle %s: %w", target, err)
	}
	return finishRetirementStoredCopy(target, stored)
}

func finishRetirementStoredCopy(target string, info os.FileInfo) (bool, error) {
	immutable, err := retirementStoredCopyIsImmutable(target)
	if err != nil {
		return false, fmt.Errorf("observe stored recovery bundle %s: %w", target, err)
	}
	if !immutable {
		if info.Mode().Perm() != 0o444 {
			if err := os.Chmod(target, 0o444); err != nil {
				return false, fmt.Errorf("make stored recovery bundle %s read-only: %w", target, err)
			}
		}
		immutable, err = sealRetirementStoredCopy(target)
		if err != nil {
			return false, fmt.Errorf("%w: seal stored recovery bundle %s: %v", errRetirementSealUnavailable, target, err)
		}
	} else if info.Mode().Perm()&0o222 != 0 {
		return false, fmt.Errorf("stored recovery bundle %s is immutable but writable", target)
	}
	if err := syncRetirementPath(target); err != nil {
		return false, fmt.Errorf("sync stored recovery bundle %s: %w", target, err)
	}
	return immutable, nil
}

func verifyRetirementStoredCopies(ctx context.Context, plan WorktreeRetirementPlan) error {
	for _, proof := range plan.RecoveryProofs {
		if err := verifyRetirementStoredCopy(ctx, proof); err != nil {
			return err
		}
	}
	return nil
}

func verifyRetirementStoredCopy(ctx context.Context, proof WorktreeRetirementRecoveryProof) error {
	info, err := os.Lstat(proof.Path)
	if err != nil {
		return fmt.Errorf("stored recovery bundle %s: %w", proof.Path, err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o222 != 0 {
		return fmt.Errorf("stored recovery bundle %s is no longer a read-only regular file", proof.Path)
	}
	immutable, err := retirementStoredCopyIsImmutable(proof.Path)
	if err != nil {
		return fmt.Errorf("stored recovery bundle %s: %w", proof.Path, err)
	}
	if !immutable {
		return fmt.Errorf("stored recovery bundle %s lost its immutable flag", proof.Path)
	}
	got, err := hashRetirementRecoveryFile(ctx, proof.Path)
	if err != nil {
		return err
	}
	if "sha256:"+got != proof.Digest {
		return fmt.Errorf("stored recovery bundle %s no longer matches its digest", proof.Path)
	}
	return nil
}
