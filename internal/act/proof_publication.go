package act

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"compound/internal/envelope"
	"compound/internal/eventstore"
	"compound/internal/home"
)

const actProofPublicationSchema = "compound.act_proof_publication.v0.1"

type actProofPublication struct {
	Schema        string `json:"schema"`
	RequestDigest string `json:"request_digest"`
	Phase         string `json:"phase"`
	At            string `json:"at"`
	PreImageRef   string `json:"pre_image_ref"`
	PostImageRef  string `json:"post_image_ref,omitempty"`
	ReceiptID     string `json:"receipt_id,omitempty"`
	TransitionID  string `json:"transition_id,omitempty"`
}

type actProofJournal struct {
	file   *os.File
	path   string
	home   string
	digest string
	prefix string
}

func openActProofJournal(homePath string, ai envelope.ActionIntent, value []byte, restore bool) (*actProofJournal, error) {
	identity := sha256.Sum256([]byte(ai.ID))
	valueDigest := sha256.Sum256(value)
	ai.CreatedAt = ""
	binding, err := json.Marshal(struct {
		Intent  envelope.ActionIntent
		Value   [32]byte
		Restore bool
	}{ai, valueDigest, restore})
	if err != nil {
		return nil, err
	}
	requestDigest := sha256.Sum256(binding)
	key := hex.EncodeToString(identity[:])
	dir := filepath.Join(homePath, "work", "transactions", "act")
	if err := home.EnsureRootedDirectoryDurable(homePath, dir, "act proof journal", 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, key+".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, errors.Join(err, errors.New("act proof lock must be a regular file"))
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, fmt.Errorf("exact act proof journal is busy: %w", err)
	}
	digest := hex.EncodeToString(requestDigest[:])
	return &actProofJournal{file: file, path: filepath.Join(dir, key+"-"+digest+".json"), home: homePath, digest: digest, prefix: key + "-"}, nil
}

func (j *actProofJournal) close() { _ = j.file.Close() }

func (j *actProofJournal) read() (actProofPublication, error) {
	published, err := readActProofJournal(j.home, j.path)
	if err == nil && published.RequestDigest != j.digest {
		return published, errors.New("act proof journal belongs to a different request")
	}
	return published, err
}

func (j *actProofJournal) requireNoOtherPendingRequest() error {
	dir := filepath.Dir(j.path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), j.prefix) || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		record, err := readActProofJournal(j.home, path)
		if err != nil {
			return err
		}
		if record.Phase != "completed" {
			return fmt.Errorf("action has unresolved proof in %s", path)
		}
	}
	return nil
}

func readActProofJournal(homePath, path string) (actProofPublication, error) {
	var published actProofPublication
	body, err := home.ReadRootedRegularFile(homePath, path, "act proof journal")
	if err != nil {
		return published, err
	}
	if err := json.Unmarshal(body, &published); err != nil {
		return published, err
	}
	if published.Schema != actProofPublicationSchema || !strings.HasSuffix(path, "-"+published.RequestDigest+".json") {
		return published, errors.New("act proof journal belongs to a different or unreadable request")
	}
	return published, nil
}

func (j *actProofJournal) write(record actProofPublication) error {
	record.Schema = actProofPublicationSchema
	record.RequestDigest = j.digest
	body, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return home.WriteFileAtomic(j.path, body, 0o600)
}

func (j *actProofJournal) clear() error {
	if err := os.Remove(j.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir, err := os.Open(filepath.Dir(j.path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (j *actProofJournal) replay(store *ArtifactStore, ai envelope.ActionIntent, record actProofPublication) (Result, error) {
	if record.Phase != "proof_pending" && record.Phase != "completed" {
		return Result{}, actProofInterrupted(ai, record, j.path, errors.New("the outcome of the original adapter invocation is unresolved"))
	}
	at, err := time.Parse(time.RFC3339Nano, record.At)
	if err != nil {
		return Result{}, actProofInterrupted(ai, record, j.path, err)
	}
	pre, err := store.Get(record.PreImageRef)
	if err != nil {
		return Result{}, actProofInterrupted(ai, record, j.path, err)
	}
	post, err := store.Get(record.PostImageRef)
	if err != nil {
		return Result{}, actProofInterrupted(ai, record, j.path, err)
	}
	receipt, transition := receiptAndTransition(ai, record.PreImageRef, record.PostImageRef, pre, post, at)
	if receipt.ID != record.ReceiptID || transition.ID != record.TransitionID {
		return Result{}, actProofInterrupted(ai, record, j.path, errors.New("act proof IDs do not match the retained outcome"))
	}
	out := Result{Receipt: receipt, Transition: transition, PreImageRef: record.PreImageRef, PostImageRef: record.PostImageRef, PreImage: pre, PostImage: post}
	if _, err := publishActProof(j.home, out); err != nil {
		return observedActProof(j.home, out), actProofInterrupted(ai, record, j.path, err)
	}
	if record.Phase != "completed" {
		record.Phase = "completed"
		if err := j.write(record); err != nil {
			return out, actProofInterrupted(ai, record, j.path, err)
		}
	}
	return out, nil
}

func actProofInterrupted(ai envelope.ActionIntent, record actProofPublication, path string, cause error) error {
	return &RecoveryRequiredError{
		ActionIntentID: ai.ID, PreImageRef: record.PreImageRef, PostImageRef: record.PostImageRef, Cause: cause,
		detail: fmt.Sprintf("act: action %s requires recovery from %s (receipt %s, transition %s): %v", ai.ID, path, record.ReceiptID, record.TransitionID, cause),
	}
}

func publishActProof(homePath string, out Result) (receiptDefinitelyAbsent bool, err error) {
	if err := recordEnvelopeFn(homePath, out.Receipt.ID, &out.Receipt); err != nil {
		absent, observeErr := actProofRecordAbsent(homePath, out.Receipt.ID, &out.Receipt)
		return absent, fmt.Errorf("record receipt %s: %w", out.Receipt.ID, errors.Join(err, observeErr))
	}
	if err := recordEnvelopeFn(homePath, out.Transition.ID, &out.Transition); err != nil {
		return false, fmt.Errorf("record transition %s: %w", out.Transition.ID, err)
	}
	return false, nil
}

func actProofRecordAbsent(homePath, id string, value any) (bool, error) {
	store, err := eventstore.Open(homePath)
	if err != nil {
		return false, err
	}
	record, err := store.Read(id)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, checkActProofRecord(id, record, value)
}

func observedActProof(homePath string, out Result) Result {
	store, err := eventstore.Open(homePath)
	if err != nil {
		return Result{}
	}
	receipt, err := store.Read(out.Receipt.ID)
	if err != nil || checkActProofRecord(out.Receipt.ID, receipt, &out.Receipt) != nil {
		out.Receipt = envelope.Receipt{}
	}
	transition, err := store.Read(out.Transition.ID)
	if err != nil || checkActProofRecord(out.Transition.ID, transition, &out.Transition) != nil {
		out.Transition = envelope.Transition{}
	}
	return out
}

func checkActProofRecord(id string, record eventstore.Record, value any) error {
	expected, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, record.Bytes); err != nil {
		return err
	}
	if record.ID != id || !bytes.Equal(expected, compact.Bytes()) {
		return fmt.Errorf("act proof %s resolved to different bytes", id)
	}
	return nil
}

func mayHaveChangedOnWriteError(adapter Adapter) bool {
	switch adapter.(type) {
	case FileArtifactAdapter, *FileArtifactAdapter:
		return true
	default:
		return false
	}
}
