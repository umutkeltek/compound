package reviewartifact

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"compound/internal/envelope"
	"compound/internal/eventstore"
	"compound/internal/home"
)

type reviewResolutionMutation struct {
	Previous     *ReviewResolution      `json:"previous,omitempty"`
	Next         *ReviewResolution      `json:"next,omitempty"`
	Receipt      envelope.Receipt       `json:"receipt"`
	Result       ReviewResolutionResult `json:"result"`
	SourceSHA256 string                 `json:"source_sha256"`
}

func mutateQueueItemResolution(homePath string, item QueueItem, mutate func(string, string) (ReviewResolutionResult, error)) (result ReviewResolutionResult, err error) {
	sidecarPath, sourceRef, err := resolutionPaths(homePath, item)
	if err != nil {
		return result, err
	}
	err = home.WithHomeMutationGuard(homePath, func(guard *home.HomeMutationGuard) error {
		return guard.WithUse(homePath, func() error {
			return withReviewSidecarLock(sidecarPath, func() error {
				var mutationErr error
				result, mutationErr = mutate(sidecarPath, sourceRef)
				return mutationErr
			})
		})
	})
	return result, err
}

func withReviewSidecarLock(sidecarPath string, fn func() error) error {
	dir := filepath.Dir(sidecarPath)
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	before, err := f.Stat()
	if err != nil {
		return err
	}
	current, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !current.IsDir() || !os.SameFile(before, current) {
		return fmt.Errorf("review directory changed during lock acquisition")
	}
	return fn()
}

func requireNoResolutionMutation(sidecarPath string) error {
	if _, err := os.Lstat(home.PendingReviewResolutionPath(sidecarPath)); err == nil {
		return fmt.Errorf("review resolution needs recovery; use compound reviews resolve --item ID --recover")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func RecoverQueueItemResolution(homePath string, item QueueItem) (ReviewResolutionResult, error) {
	return mutateQueueItemResolution(homePath, item, func(sidecarPath, sourceRef string) (ReviewResolutionResult, error) {
		path := home.PendingReviewResolutionPath(sidecarPath)
		data, err := home.ReadRootedRegularFile(homePath, path, "pending review resolution")
		if err != nil {
			return ReviewResolutionResult{}, err
		}
		var txn reviewResolutionMutation
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&txn); err != nil {
			return ReviewResolutionResult{}, err
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			return ReviewResolutionResult{}, fmt.Errorf("pending review resolution has trailing JSON")
		}
		if txn.Result.ItemID != item.ID || txn.Result.Area != item.Area {
			return ReviewResolutionResult{}, fmt.Errorf("pending review resolution belongs to another item")
		}
		return settleResolutionMutation(homePath, sidecarPath, sourceRef, txn)
	})
}

func beginResolutionMutation(homePath, sidecarPath, sourceRef string, txn reviewResolutionMutation) (ReviewResolutionResult, error) {
	txn.Result.SidecarPath = relativeHomeRef(homePath, sidecarPath)
	currentSHA256, err := reviewResolutionSourceSHA256(homePath, sourceRef)
	if err != nil {
		return ReviewResolutionResult{}, err
	}
	txn.SourceSHA256 = currentSHA256
	if err := validateResolutionMutation(sourceRef, txn); err != nil {
		return ReviewResolutionResult{}, err
	}
	body, err := json.MarshalIndent(&txn, "", " ")
	if err != nil {
		return ReviewResolutionResult{}, err
	}
	if err := home.WriteFileAtomic(home.PendingReviewResolutionPath(sidecarPath), append(body, '\n'), 0o600); err != nil {
		return ReviewResolutionResult{}, err
	}
	return settleResolutionMutation(homePath, sidecarPath, sourceRef, txn)
}

func reviewResolutionSourceSHA256(homePath, sourceRef string) (string, error) {
	body, err := home.ReadRootedRegularFile(homePath, filepath.Join(homePath, filepath.FromSlash(sourceRef)), "review resolution source")
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:]), nil
}

func validateResolutionMutation(sourceRef string, txn reviewResolutionMutation) error {
	sha, err := hex.DecodeString(txn.SourceSHA256)
	if err != nil || len(sha) != sha256.Size {
		return fmt.Errorf("pending review resolution source digest is invalid")
	}
	active := txn.Next
	wantOperation := "resolved"
	if active == nil {
		active = txn.Previous
		wantOperation = "undone"
	} else if txn.Previous != nil {
		return fmt.Errorf("pending review mutation should open or remove exactly one resolution")
	}
	if active == nil || active.SourceArtifactRef != sourceRef || txn.Result.ReceiptID != txn.Receipt.ID ||
		txn.Result.SidecarPath != strings.TrimSuffix(sourceRef, ".json")+".reviewed.json" || txn.Result.Operation != wantOperation ||
		txn.Result.SchemaVersion != ReviewResolutionResultSchemaVersion ||
		txn.Receipt.Outcome != "completed" || txn.Receipt.MoveType != "audit_only" || !txn.Receipt.StateDelta.Changed {
		return fmt.Errorf("pending review resolution identity is invalid")
	}
	if txn.Next != nil && txn.Next.ReceiptID != txn.Receipt.ID {
		return fmt.Errorf("pending resolution and receipt are not linked")
	}
	return errors.Join(active.Validate(), txn.Receipt.Validate())
}

var recordResolutionReceipt = func(store *eventstore.Store, receipt envelope.Receipt) (eventstore.PutResult, error) {
	return store.PutJSON(receipt.ID, &receipt, " ")
}

func settleResolutionMutation(homePath, sidecarPath, sourceRef string, txn reviewResolutionMutation) (ReviewResolutionResult, error) {
	if err := validateResolutionMutation(sourceRef, txn); err != nil {
		return ReviewResolutionResult{}, err
	}
	currentSHA256, err := reviewResolutionSourceSHA256(homePath, sourceRef)
	if err != nil {
		return ReviewResolutionResult{}, err
	}
	if currentSHA256 != txn.SourceSHA256 {
		return ReviewResolutionResult{}, fmt.Errorf("review artifact changed after resolution authorization; recovery requires the original owner revision")
	}
	journal := home.PendingReviewResolutionPath(sidecarPath)
	removed := journal + "." + txn.Receipt.ID
	if txn.Next != nil {
		if _, err := os.Lstat(sidecarPath); errors.Is(err, os.ErrNotExist) {
			if err := writeExclusiveJSON(sidecarPath, txn.Next); err != nil {
				return ReviewResolutionResult{}, err
			}
		} else if err != nil {
			return ReviewResolutionResult{}, err
		}
		if err := checkActiveResolution(homePath, sidecarPath, sourceRef, *txn.Next); err != nil {
			return ReviewResolutionResult{}, err
		}
	} else {
		if _, err := os.Lstat(removed); errors.Is(err, os.ErrNotExist) {
			if err := checkActiveResolution(homePath, sidecarPath, sourceRef, *txn.Previous); err != nil {
				return ReviewResolutionResult{}, err
			}
			if err := os.Rename(sidecarPath, removed); err != nil {
				return ReviewResolutionResult{}, err
			}
		} else if err != nil {
			return ReviewResolutionResult{}, err
		}
		if err := checkActiveResolution(homePath, removed, sourceRef, *txn.Previous); err != nil {
			return ReviewResolutionResult{}, err
		}
		if _, err := os.Lstat(sidecarPath); !errors.Is(err, os.ErrNotExist) {
			return ReviewResolutionResult{}, errors.Join(fmt.Errorf("review sidecar changed during undo"), err)
		}
	}
	if err := syncResolutionDirectory(sidecarPath); err != nil {
		return ReviewResolutionResult{}, err
	}
	store, err := eventstore.Open(homePath)
	if err != nil {
		return ReviewResolutionResult{}, err
	}
	put, err := recordResolutionReceipt(store, txn.Receipt)
	if err != nil {
		return ReviewResolutionResult{}, fmt.Errorf("finish review resolution with --recover: %w", err)
	}
	if err := os.Remove(journal); err != nil {
		return ReviewResolutionResult{}, err
	}
	if err := syncResolutionDirectory(sidecarPath); err != nil {
		return ReviewResolutionResult{}, err
	}
	if txn.Next == nil {
		_ = os.Remove(removed)
	}
	txn.Result.SidecarPath = sidecarPath
	txn.Result.ReceiptPath = put.DiagnosticPath
	return txn.Result, nil
}

func syncResolutionDirectory(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
