package home

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var relocateHomeMarginBytes int64 = 20 << 30

type RelocateOptions struct {
	ClassID    string
	ToCold     bool
	ToNAS      bool
	FromNAS    bool
	CheckNAS   bool
	NASMinDays int
	Limit      int
	Bundles    []string
	DryRun     bool
}

type RelocateBundle struct {
	Bundle string `json:"bundle"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	Undo   string `json:"undo,omitempty"`
}

type RelocateReport struct {
	SchemaVersion  string           `json:"schema_version"`
	Class          string           `json:"class"`
	Direction      string           `json:"direction"`
	From           string           `json:"from"`
	To             string           `json:"to"`
	DryRun         bool             `json:"dry_run"`
	NASMinDays     int              `json:"nas_min_days,omitempty"`
	Candidates     int              `json:"candidates"`
	CandidateBytes int64            `json:"candidate_bytes"`
	Moved          []RelocateBundle `json:"moved"`
	SkippedNAS     []string         `json:"skipped_nas,omitempty"`
	Checked        *RelocateBundle  `json:"checked,omitempty"`
	MovedBytes     int64            `json:"moved_bytes"`
	ReceiptPath    string           `json:"receipt_path,omitempty"`
}

func RelocatePackBundles(homePath string, opts RelocateOptions) (RelocateReport, error) {
	if opts.CheckNAS {
		if opts.ToNAS {
			return RelocateReport{}, fmt.Errorf("choose check or move")
		}
		opts.ToNAS = true
	}
	if (opts.ToNAS && opts.FromNAS) || (opts.ToCold && (opts.ToNAS || opts.FromNAS)) {
		return RelocateReport{}, fmt.Errorf("choose one relocation direction")
	}
	if opts.ToNAS && opts.NASMinDays == 0 {
		opts.NASMinDays = defaultNASMinDays
	}
	if opts.NASMinDays != 0 && (!opts.ToNAS || !validNASMinDays(opts.NASMinDays)) {
		return RelocateReport{}, fmt.Errorf("NAS age must be 2 to 30 days and only applies to NAS moves and checks")
	}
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
	home := tarPlace{dir: classDir}
	cold, err := coldPlace(homePath, class, coldRoot)
	if err != nil {
		return RelocateReport{}, err
	}
	from, to, direction, action := cold, home, "to-home", "relocate-home"
	switch {
	case opts.ToCold:
		from, to, direction, action = home, cold, "to-cold", "relocate-cold"
	case opts.ToNAS, opts.FromNAS:
		nas, err := packNASPlace(homePath, class, coldRoot, false)
		if err != nil {
			return RelocateReport{}, err
		}
		if opts.ToNAS {
			if !separatePackDisks(cold.dev, nas.dev) {
				return RelocateReport{}, fmt.Errorf("pack_nas_root and cold_root must be on different disks")
			}
			to, direction, action = nas, "to-nas", "relocate-nas"
		} else {
			from, to, direction, action = nas, cold, "from-nas", "restore-nas"
		}
	}
	if opts.CheckNAS {
		direction, action = "check-nas", "check-nas"
	}
	report := RelocateReport{SchemaVersion: "compound.home_pack_relocate.v1", Class: class.ID, Direction: direction,
		From: from.dir, To: to.dir, NASMinDays: opts.NASMinDays, DryRun: opts.DryRun, Moved: []RelocateBundle{}}
	if _, err := os.Lstat(classDir); errors.Is(err, fs.ErrNotExist) {
		if len(opts.Bundles) > 0 {
			return report, fmt.Errorf("store %s has no bundles; asked for %s", class.ID, strings.Join(opts.Bundles, ", "))
		}
		return report, nil
	}
	var receipts *os.File
	if !opts.DryRun {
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
	if bundles, err = selectBundles(class, bundles, opts.Bundles); err != nil {
		return report, err
	}
	now := time.Now()
	prepared := false
	for _, bundle := range bundles {
		if opts.ToNAS && !nasBundleOldEnough(bundle, now, opts.NASMinDays) {
			continue
		}
		src := filepath.Join(from.dir, bundle+packTarSuffix)
		srcInfo, err := os.Lstat(src)
		fromNAS := opts.FromNAS
		if fromNAS || (!opts.ToCold && !opts.ToNAS && errors.Is(err, fs.ErrNotExist)) {
			src, err = nasBundlePath(homePath, class, coldRoot, bundle)
			if IsColdRootMissing(err) && !opts.FromNAS && len(opts.Bundles) == 0 {
				report.SkippedNAS = append(report.SkippedNAS, bundle)
				continue
			}
			if err != nil {
				return report, err
			}
			if src == "" {
				continue
			}
			fromNAS = true
			srcInfo, err = os.Lstat(src)
		}
		if !fromNAS && errors.Is(err, fs.ErrNotExist) {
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
		if (opts.ToNAS || fromNAS) && (index.Class != class.ID || !isLowerHex64(index.BundleSHA256) || !strings.HasPrefix(bundle, index.Day+"-") || len(index.Day) != 10) {
			return report, fmt.Errorf("invalid NAS bundle index for %s", bundle)
		}
		report.Candidates++
		report.CandidateBytes += index.BundleBytes
		if opts.Limit > 0 && len(report.Moved) >= opts.Limit {
			continue
		}
		moved := RelocateBundle{Bundle: bundle, Bytes: index.BundleBytes, SHA256: index.BundleSHA256,
			Undo: relocateUndoCommand(homePath, class.ID, bundle, opts.ToCold)}
		if opts.ToNAS || opts.FromNAS {
			undo := "--to-nas"
			if opts.ToNAS {
				undo = "--from-nas"
			}
			moved.Undo = fmt.Sprintf("compound retention pack --home %s --class %s %s --bundle %s --yes", shellQuote(homePath), class.ID, undo, bundle)
		}
		if opts.CheckNAS {
			moved.Undo = ""
			if opts.DryRun {
				continue
			}
		}
		if opts.DryRun {
			report.Moved = append(report.Moved, moved)
			report.MovedBytes += moved.Bytes
			continue
		}
		if !prepared {
			switch {
			case opts.ToNAS:
				to, err = packNASPlace(homePath, class, coldRoot, true)
			case opts.ToCold, opts.FromNAS:
				to, err = prepareColdClassDir(homePath, class, "bundles of store "+class.ID)
			}
			if err != nil {
				return report, err
			}
			if to.dir != report.To || opts.ToNAS && !separatePackDisks(from.dev, to.dev) {
				return report, fmt.Errorf("destination changed during relocation")
			}
			prepared = true
		}
		if !opts.ToCold && !opts.ToNAS {
			if err := requireHomeRoom(to.dir, index.BundleBytes); err != nil {
				return report, err
			}
		}
		mode := srcInfo.Mode().Perm()
		if opts.ToNAS || fromNAS {
			mode = 0o600
		}
		if opts.ToNAS || fromNAS {
			source := from
			if fromNAS && !opts.FromNAS {
				source = tarPlace{dir: filepath.Dir(src)}
			}
			if err := farCopyMatches(src, source, index.BundleSHA256, index.BundleBytes); err != nil {
				return report, err
			}
		}
		if err := placeFarCopy(src, to, bundle, index, mode); err != nil {
			return report, fmt.Errorf("bundle %s: %w", bundle, err)
		}
		rec := packReceipt{Class: class.ID, Action: action, Bundle: bundle, Bytes: index.BundleBytes, SHA256: index.BundleSHA256,
			From: src, To: filepath.Join(to.dir, bundle+packTarSuffix), Undo: moved.Undo, NASMinDays: opts.NASMinDays}
		rec.Phase = "copied"
		if err := writePackReceipt(receipts, rec); err != nil {
			return report, err
		}
		if opts.ToNAS {
			if err := publishNASPointer(homePath, class, coldRoot, src, srcInfo, to, index); err != nil {
				return report, err
			}
			if opts.CheckNAS {
				if err := checkNASRestore(rec.To, from, index); err != nil {
					return report, err
				}
			}
		}
		if opts.CheckNAS || fromNAS {
			if err := retireNASPointer(homePath, class, index); err != nil {
				return report, err
			}
		} else {
			if err := os.Remove(src); err != nil {
				return report, err
			}
			if err := syncDirectory(from.dir); err != nil {
				return report, err
			}
		}
		rec.Phase = "committed"
		if err := writePackReceipt(receipts, rec); err != nil {
			return report, err
		}
		if opts.CheckNAS {
			report.Checked = &moved
			return report, nil
		}
		report.Moved = append(report.Moved, moved)
		report.MovedBytes += moved.Bytes
	}
	return report, nil
}

func coldPlace(homePath string, class PackClass, coldRoot string) (tarPlace, error) {
	dev, err := coldRootReady(coldRoot, homePath)
	if err != nil {
		return tarPlace{}, &ColdRootMissingError{Root: coldRoot, What: "bundles of store " + class.ID, Cause: err}
	}
	return tarPlace{dir: coldPackClassDir(coldRoot, class), dev: dev, cold: true}, nil
}

func placeFarCopy(src string, to tarPlace, bundle string, index packIndex, mode os.FileMode) error {
	name := bundle + packTarSuffix
	dst := filepath.Join(to.dir, name)
	info, err := os.Lstat(dst)
	if errors.Is(err, fs.ErrNotExist) {
		return copyFileVerified(src, to, name, index.BundleSHA256, index.BundleBytes, mode)
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s exists and is not a regular file; left both for review", dst)
	}
	if err := farCopyMatches(dst, to, index.BundleSHA256, index.BundleBytes); err != nil {
		return fmt.Errorf("a copy exists at %s and does not match its index; left both for review: %w", dst, err)
	}
	return nil
}

func selectBundles(class PackClass, all, want []string) ([]string, error) {
	if len(want) == 0 {
		return all, nil
	}
	have := make(map[string]bool, len(all))
	for _, b := range all {
		have[b] = true
	}
	seen := map[string]bool{}
	var out []string
	for _, b := range want {
		if !have[b] {
			return nil, fmt.Errorf("store %s has no bundle %q", class.ID, b)
		}
		if !seen[b] {
			seen[b] = true
			out = append(out, b)
		}
	}
	sort.Strings(out)
	return out, nil
}

func relocateUndoCommand(homePath, classID, bundle string, toCold bool) string {
	back := "--from-cold"
	if !toCold {
		back = "--to-cold"
	}
	return fmt.Sprintf("compound retention pack --home %s --class %s %s --bundle %s --yes", shellQuote(homePath), classID, back, bundle)
}

func shellQuote(s string) string {
	safe := s != ""
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("/._-+~", c)) {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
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

func packRelParts(rel, suffix string) (PackClass, string, bool) {
	parts := strings.Split(rel, "/")
	if len(parts) != 4 || parts[0]+"/"+parts[1] != PackRootRel {
		return PackClass{}, "", false
	}
	class, ok := PackClassByID(parts[2])
	if !ok {
		return PackClass{}, "", false
	}
	bundle, ok := strings.CutSuffix(parts[3], suffix)
	if !ok || !validBundleName(bundle) {
		return PackClass{}, "", false
	}
	return class, bundle, true
}

func validBundleName(bundle string) bool {
	if bundle == "" || strings.HasPrefix(bundle, ".") {
		return false
	}
	for _, c := range bundle {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func archivePackTarRel(rel string) bool {
	_, _, ok := packRelParts(rel, packTarSuffix)
	return ok
}

type packBodyCheck struct {
	indexes []string
	tars    map[string]bool
}

func (c *packBodyCheck) observe(rel string) {
	if _, _, ok := packRelParts(rel, packIndexSuffix); ok {
		c.indexes = append(c.indexes, rel)
	} else if archivePackTarRel(rel) {
		if c.tars == nil {
			c.tars = map[string]bool{}
		}
		c.tars[rel] = true
	}
}

func (c *packBodyCheck) tarsApart(homePath string) ([]archiveBlobRef, error) {
	var refs []archiveBlobRef
	for _, rel := range c.indexes {
		class, bundle, _ := packRelParts(rel, packIndexSuffix)
		tarRel := PackRootRel + "/" + class.ID + "/" + bundle + packTarSuffix
		if c.tars[tarRel] {
			continue
		}
		index, err := readPackIndex(packClassDir(homePath, class), bundle)
		if err != nil {
			return nil, fmt.Errorf("bundle %s of store %s is in the archive without its tar, and its index cannot be read: %w", bundle, class.ID, err)
		}
		refs = append(refs, archiveBlobRef{Path: tarRel, Size: index.BundleBytes, SHA256: index.BundleSHA256, Mode: 0o600})
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Path < refs[j].Path })
	return refs, nil
}

func coldTarsNeedBlobsApart(refs []archiveBlobRef) error {
	class := strings.Split(refs[0].Path, "/")[2]
	return fmt.Errorf("this home keeps %d bundle tar(s) outside the home (first: %s); only --format %s carries them. "+
		"Use that format, or move them back first with `compound retention pack --class %s --from-cold --yes`",
		len(refs), refs[0].Path, ArchiveFormatStreamedV4BlobsApart, class)
}
