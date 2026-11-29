package knowledge

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"compound/internal/home"
	"compound/internal/mem"
)

var runKnowledgeExtraction = extractOne

func processExtractionRequest(homePath string, store *mem.Store, id string, opts ExtractOptions, now time.Time) (req ExtractionRequest, ran bool, err error) {
	err = withExtractionLock(homePath, id, func() error {
		var readErr error
		req, readErr = readExtractionRequest(homePath, id)
		if readErr != nil {
			return readErr
		}
		if req.State == ExtractionStateDone && (opts.Pending || len(req.CandidateIDs) > 0) {
			return nil
		}
		if opts.Pending && req.State != ExtractionStatePending {
			if req.State != ExtractionStateRunning {
				return nil
			}
			ran = true
			req.State = ExtractionStateError
			req.Error = "previous extraction was interrupted; retry this exact request with --item"
			return writeExtractionRequestFile(homePath, req)
		}
		ran = true
		req.State = ExtractionStateRunning
		req.Error = ""
		req.CompletedAt = ""
		if err := writeExtractionRequestFile(homePath, req); err != nil {
			return err
		}

		candidateIDs, route, err := runKnowledgeExtraction(homePath, store, &req, opts, now)
		if err != nil {
			req.State = ExtractionStateError
			req.Error = err.Error()
			if saveErr := writeExtractionRequestFile(homePath, req); saveErr != nil {
				return errors.Join(err, saveErr)
			}
			return nil
		}
		req.State = ExtractionStateDone
		req.CompletedAt = rfc3339(now)
		req.CandidateIDs = candidateIDs
		req.RouteEvidence = &route
		return writeExtractionRequestFile(homePath, req)
	})
	return req, ran, err
}

func withExtractionLock(homePath, id string, fn func() error) error {
	dir := filepath.Join(homePath, "lock")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "knowledge-extract-"+shortDigest(id)+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return fn()
}

func extractionRequestPath(homePath, id string) (string, error) {
	if id == "" || id == "." || id == ".." || id != filepath.Base(id) || strings.ContainsAny(id, `/\`) {
		return "", fmt.Errorf("invalid knowledge extraction request id %q", id)
	}
	return filepath.Join(homePath, "inbox", "knowledge-extractions", id+".json"), nil
}

func readExtractionRequest(homePath, id string) (ExtractionRequest, error) {
	path, err := extractionRequestPath(homePath, id)
	if err != nil {
		return ExtractionRequest{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ExtractionRequest{}, err
	}
	var req ExtractionRequest
	if err := json.Unmarshal(data, &req); err != nil {
		return ExtractionRequest{}, err
	}
	if req.ID != id {
		return ExtractionRequest{}, fmt.Errorf("knowledge extraction request id %q does not match %q", req.ID, id)
	}
	return req, req.Validate()
}

func writeExtractionRequestFile(homePath string, req ExtractionRequest) error {
	if err := req.Validate(); err != nil {
		return err
	}
	path, err := extractionRequestPath(homePath, req.ID)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(req, "", " ")
	if err != nil {
		return err
	}
	return home.WriteFileAtomic(path, append(data, '\n'), 0o644)
}
