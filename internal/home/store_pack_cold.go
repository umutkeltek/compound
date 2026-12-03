package home

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

var relocateHomeMarginBytes int64 = 20 << 30

type RelocateOptions struct {
	ClassID string
	ToCold  bool
	Limit   int
	DryRun  bool
}

type RelocateBundle struct {
	Bundle string `json:"bundle"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type RelocateReport struct {
	SchemaVersion  string           `json:"schema_version"`
	Class          string           `json:"class"`
	Direction      string           `json:"direction"`
	From           string           `json:"from"`
	To             string           `json:"to"`
	DryRun         bool             `json:"dry_run"`
	Candidates     int              `json:"candidates"`
	CandidateBytes int64            `json:"candidate_bytes"`
	Moved          []RelocateBundle `json:"moved"`
	MovedBytes     int64            `json:"moved_bytes"`
	ReceiptPath    string           `json:"receipt_path,omitempty"`
}

func RelocatePackBundles(homePath string, opts RelocateOptions) (RelocateReport, error) {
	class, ok := PackClassByID(opts.ClassID)
	if !ok {
		return RelocateReport{}, fmt.Errorf("unknown pack class %q", opts.ClassID)
	}
	coldRoot, err := readyColdRoot(homePath, "bundles of store "+class.ID)
	if err != nil {
		return RelocateReport{}, err
	}
	if coldRoot == "" {
		return RelocateReport{}, fmt.Errorf("no cold_root is set in %s", HomeConfigPath(homePath))
	}
	classDir := packClassDir(homePath, class)
	coldDir := coldPackClassDir(coldRoot, class)
	from, to, direction, action := classDir, coldDir, "to-cold", "relocate-cold"
	if !opts.ToCold {
		from, to, direction, action = coldDir, classDir, "to-home", "relocate-home"
	}
	report := RelocateReport{SchemaVersion: "compound.home_pack_relocate.v1", Class: class.ID, Direction: direction,
		From: from, To: to, DryRun: opts.DryRun, Moved: []RelocateBundle{}}
	if _, err := os.Lstat(classDir); errors.Is(err, fs.ErrNotExist) {
		return report, nil
	}
	var receipts *os.File
	if !opts.DryRun {
		if opts.ToCold {
			if err := os.MkdirAll(coldDir, 0o755); err != nil {
				return report, err
			}
		}
		unlock, err := lockPackClass(classDir)
		if err != nil {
			return report, err
		}
		defer unlock()
		receiptPath := filepath.Join(homePath, filepath.FromSlash(PackReceiptRel))
		if err := os.MkdirAll(filepath.Dir(receiptPath), 0o755); err != nil {
			return report, err
		}
		receipts, err = os.OpenFile(receiptPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return report, err
		}
		defer receipts.Close()
		report.ReceiptPath = receiptPath
	}
	if pending, err := pendingPackJournals(classDir); err != nil {
		return report, err
	} else if len(pending) > 0 {
		return report, fmt.Errorf("store %s has an interrupted pack (%s); finish it first with `compound retention pack --class %s --yes`", class.ID, pending[0], class.ID)
	}
	_, bundles, err := listPackFiles(classDir)
	if err != nil {
		return report, err
	}
	for _, bundle := range bundles {
		src := filepath.Join(from, bundle+packTarSuffix)
		srcInfo, err := os.Lstat(src)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return report, err
		}
		if !srcInfo.Mode().IsRegular() {
			return report, fmt.Errorf("%s is not a regular file", src)
		}
		index, err := readPackIndex(classDir, bundle)
		if err != nil {
			return report, err
		}
		report.Candidates++
		report.CandidateBytes += index.BundleBytes
		if opts.Limit > 0 && len(report.Moved) >= opts.Limit {
			continue
		}
		moved := RelocateBundle{Bundle: bundle, Bytes: index.BundleBytes, SHA256: index.BundleSHA256}
		if opts.DryRun {
			report.Moved = append(report.Moved, moved)
			report.MovedBytes += moved.Bytes
			continue
		}
		if !opts.ToCold {
			if err := requireHomeRoom(classDir, index.BundleBytes); err != nil {
				return report, err
			}
		}
		dst := filepath.Join(to, bundle+packTarSuffix)
		if _, err := os.Lstat(dst); err == nil {
			got, size, err := fileSHA256(dst)
			if err != nil {
				return report, err
			}
			if got != index.BundleSHA256 || size != index.BundleBytes {
				return report, fmt.Errorf("bundle %s exists in both %s and %s and the copy in %s does not match its index; left both for review", bundle, from, to, to)
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return report, err
		} else if err := copyFileVerified(src, to, bundle+packTarSuffix, index.BundleSHA256, index.BundleBytes, srcInfo.Mode().Perm()); err != nil {
			return report, fmt.Errorf("bundle %s: %w", bundle, err)
		}
		if err := os.Remove(src); err != nil {
			return report, err
		}
		if err := syncDirectory(from); err != nil {
			return report, err
		}
		if err := writePackReceipt(receipts, packReceipt{Class: class.ID, Action: action, Phase: "committed", Bundle: bundle,
			Bytes: index.BundleBytes, SHA256: index.BundleSHA256}); err != nil {
			return report, err
		}
		report.Moved = append(report.Moved, moved)
		report.MovedBytes += moved.Bytes
	}
	return report, nil
}

func readPackIndex(classDir, bundle string) (packIndex, error) {
	var index packIndex
	data, err := os.ReadFile(filepath.Join(classDir, bundle+packIndexSuffix))
	if err != nil {
		return index, err
	}
	if err := json.Unmarshal(data, &index); err != nil || index.SchemaVersion != packIndexSchema || index.Bundle != bundle {
		return index, fmt.Errorf("index of bundle %s is unreadable or not for it: %v", bundle, err)
	}
	if len(index.BundleSHA256) != 64 || index.BundleBytes <= 0 {
		return index, fmt.Errorf("index of bundle %s has no bundle checksum or size", bundle)
	}
	return index, nil
}

func requireHomeRoom(dir string, need int64) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	free, known, err := volumeFreeBytes(d)
	if err != nil || !known {
		return err
	}
	if free < need+relocateHomeMarginBytes {
		return fmt.Errorf("the home's disk has %d bytes free; moving a %d-byte bundle back would leave less than %d; refusing", free, need, relocateHomeMarginBytes)
	}
	return nil
}

func coldBundleRefs(homePath string, inBody func(rel string) bool) ([]archiveBlobRef, error) {
	var refs []archiveBlobRef
	for _, class := range PackClasses() {
		classDir := packClassDir(homePath, class)
		_, bundles, err := listPackFiles(classDir)
		if err != nil {
			return nil, err
		}
		for _, bundle := range bundles {
			rel := PackRootRel + "/" + class.ID + "/" + bundle + packTarSuffix
			if inBody(rel) {
				continue
			}
			if _, err := os.Lstat(filepath.Join(classDir, bundle+packTarSuffix)); err == nil {
				continue
			}
			index, err := readPackIndex(classDir, bundle)
			if err != nil {
				return nil, err
			}
			refs = append(refs, archiveBlobRef{Path: rel, Size: index.BundleBytes, SHA256: index.BundleSHA256, Mode: 0o600})
		}
	}
	return refs, nil
}
