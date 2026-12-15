package authority

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func WorktreeRetirementRecoveryStoreDir(homePath string) string {
	return filepath.Join(homePath, "recovery", "bundles", "sha256")
}

func storeWorktreeRetirementRecoveryProofs(ctx context.Context, homePath string, plan WorktreeRetirementPlan) (WorktreeRetirementPlan, error) {
	if len(plan.RecoveryProofs) == 0 {
		return plan, fmt.Errorf("recovery evidence required before retirement")
	}
	dir := WorktreeRetirementRecoveryStoreDir(homePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return plan, fmt.Errorf("create recovery bundle store: %w", err)
	}
	byDigest := map[string]WorktreeRetirementRecoveryProof{}
	for _, proof := range plan.RecoveryProofs {
		hexDigest, ok := strings.CutPrefix(proof.Digest, "sha256:")
		if !ok || !validRetirementHex(hexDigest, 64) {
			return plan, fmt.Errorf("recovery proof %s has no sha256 digest", proof.Reference)
		}
		if _, done := byDigest[hexDigest]; done {
			continue
		}
		target := filepath.Join(dir, hexDigest+".bundle")
		if err := storeRetirementRecoveryFile(ctx, proof.Path, target, hexDigest); err != nil {
			return plan, err
		}
		byDigest[hexDigest] = WorktreeRetirementRecoveryProof{
			Reference: "sha256-file:" + hexDigest + ":" + target,
			Kind:      "sha256-file", Digest: "sha256:" + hexDigest, Path: target,
		}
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
	return stored, nil
}

func storeRetirementRecoveryFile(ctx context.Context, source, target, hexDigest string) error {
	if info, err := os.Lstat(target); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("stored recovery bundle %s is not a regular file", target)
		}
		got, err := hashRetirementRecoveryFile(ctx, target)
		if err != nil {
			return err
		}
		if got != hexDigest {
			return fmt.Errorf("stored recovery bundle %s does not match its digest", target)
		}
		return os.Chmod(target, 0o444)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("observe stored recovery bundle %s: %w", target, err)
	}
	info, err := os.Stat(source)
	if err != nil {
		return fmt.Errorf("stat recovery evidence: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > retirementRecoveryEvidenceLimit {
		return fmt.Errorf("recovery evidence %s must be a regular file of at most %d bytes", source, retirementRecoveryEvidenceLimit)
	}
	in, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("read recovery evidence: %w", err)
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+hexDigest+".*.tmp")
	if err != nil {
		return fmt.Errorf("store recovery bundle: %w", err)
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
		return fmt.Errorf("store recovery bundle %s: %w", target, err)
	}
	dirHandle, err := os.Open(filepath.Dir(target))
	if err != nil {
		return fmt.Errorf("sync recovery bundle store: %w", err)
	}
	defer dirHandle.Close()
	if err := dirHandle.Sync(); err != nil {
		return fmt.Errorf("sync recovery bundle store: %w", err)
	}
	return nil
}
