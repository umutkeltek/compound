package decisions

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"compound/internal/home"
)

var publishRepairSource = publishLifecycleRepair

type repairPublication struct {
	path        string
	expected    []byte
	replacement []byte
	fields      int
}

func decisionRepairSHA256(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func publishLifecycleRepair(sourceRoot string, update repairPublication) (bool, error) {
	parent := filepath.Dir(update.path)
	root, err := os.OpenRoot(parent)
	if err != nil {
		return false, err
	}
	defer root.Close()
	parentInfo, err := root.Stat(".")
	if err != nil {
		return false, err
	}
	verifyParent := func() error {
		current, err := os.Stat(parent)
		if err != nil {
			return err
		}
		if !os.SameFile(parentInfo, current) {
			return fmt.Errorf("decision repair source parent changed: %s", parent)
		}
		return nil
	}
	name := filepath.Base(update.path)
	expectedInfo, err := root.Lstat(name)
	if err != nil {
		return false, err
	}
	current, err := home.ReadRootedRegularFile(sourceRoot, update.path, "decision repair source")
	if err != nil {
		return false, err
	}
	if !expectedInfo.Mode().IsRegular() || !bytes.Equal(current, update.expected) {
		return false, fmt.Errorf("reviewed decision repair source changed before publication: %s", update.path)
	}

	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return false, err
	}
	stage := ".compound-decision-repair-" + hex.EncodeToString(nonce[:])
	file, err := root.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false, err
	}
	var publication *home.RootedFileCAS
	defer func() {
		if publication == nil || publication.State() == home.RootedFileCASNotPublished {
			_ = root.Remove(stage)
		}
	}()
	if _, err := file.Write(update.replacement); err != nil {
		file.Close()
		return false, err
	}
	if err := file.Chmod(expectedInfo.Mode().Perm()); err != nil {
		file.Close()
		return false, err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return false, err
	}
	stageInfo, err := file.Stat()
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return false, errors.Join(err, closeErr)
	}
	if err := verifyParent(); err != nil {
		return false, err
	}
	publication, err = home.BeginRootedFileCAS(root, name, stage, update.expected, expectedInfo, update.replacement, stageInfo)
	if err != nil {
		if publication != nil && publication.State() != home.RootedFileCASNotPublished {
			return true, fmt.Errorf("decision repair publication needs recovery at %s: %w", filepath.Join(parent, stage), err)
		}
		return false, err
	}
	if err := verifyParent(); err != nil {
		rollbackErr := publication.Rollback()
		return rollbackErr != nil, errors.Join(err, rollbackErr)
	}
	if err := publication.Commit(); err != nil {
		return true, fmt.Errorf("decision repair publication cleanup needs recovery at %s: %w", filepath.Join(parent, stage), err)
	}
	return false, nil
}
