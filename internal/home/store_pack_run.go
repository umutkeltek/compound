package home

// The pack run: select old files of one declared class, write one verified
// bundle per UTC day, publish it, and only then remove the loose originals.
// See store_pack.go for the layout and the commit order.

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	defaultPackMaxBundleBytes   int64 = 1 << 30
	defaultPackMaxBundleMembers       = 25_000
)

// PackOptions configures one pack run.
type PackOptions struct {
	ClassID   string
	OlderThan time.Duration
	Now       time.Time
	DryRun    bool
	// Bundle split limits; zero means the defaults.
	MaxBundleBytes   int64
	MaxBundleMembers int
}

// PackDay summarizes one UTC day of eligible files.
type PackDay struct {
	Day     string   `json:"day"`
	Files   int      `json:"files"`
	Bytes   int64    `json:"bytes"`
	Bundles []string `json:"bundles"`
}

// PackReport is the exact before/after result of one run (or its plan).
type PackReport struct {
	SchemaVersion string `json:"schema_version"`
	Class         string `json:"class"`
	Root          string `json:"root"`
	PackDir       string `json:"pack_dir"`
	TarDir        string `json:"tar_dir,omitempty"`
	OlderThan     string `json:"older_than"`
	Cutoff        string `json:"cutoff"`
	DryRun        bool   `json:"dry_run"`

	LooseBefore     int   `json:"loose_before"`
	LooseAfter      int   `json:"loose_after"`
	PackFilesBefore int   `json:"pack_files_before"`
	PackFilesAfter  int   `json:"pack_files_after"`
	EntriesBefore   int   `json:"entries_before"`
	EntriesAfter    int   `json:"entries_after"`
	Eligible        int   `json:"eligible"`
	EligibleBytes   int64 `json:"eligible_bytes"`
	SkippedRecent   int   `json:"skipped_recent"`
	SkippedOther    int   `json:"skipped_other"`
	BundlesCreated  int   `json:"bundles_created"`
	Packed          int   `json:"packed"`
	PackedBytes     int64 `json:"packed_bytes"`

	Recovered   []string  `json:"recovered,omitempty"`
	Days        []PackDay `json:"days,omitempty"`
	ReceiptPath string    `json:"receipt_path,omitempty"`
}

type packCandidate struct {
	rel   string
	abs   string
	size  int64
	mode  fs.FileMode
	mtime time.Time
	dev   uint64
	ino   uint64
}

type packJournal struct {
	SchemaVersion string   `json:"schema_version"`
	Class         string   `json:"class"`
	Bundle        string   `json:"bundle"`
	CreatedAt     string   `json:"created_at"`
	Members       []string `json:"members"`
	PublishByLink bool     `json:"publish_by_link,omitempty"`
	TarSHA256     string   `json:"tar_sha256,omitempty"`
}

type packReceipt struct {
	TS         string `json:"ts"`
	Class      string `json:"class"`
	Action     string `json:"action"`
	Phase      string `json:"phase"`
	Bundle     string `json:"bundle,omitempty"`
	Member     string `json:"member,omitempty"`
	Day        string `json:"day,omitempty"`
	Members    int    `json:"members,omitempty"`
	Bytes      int64  `json:"bytes,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Before     int    `json:"entries_before,omitempty"`
	After      int    `json:"entries_after,omitempty"`
	From       string `json:"from,omitempty"`
	To         string `json:"to,omitempty"`
	Undo       string `json:"undo,omitempty"`
	NASMinDays int    `json:"nas_min_days,omitempty"`
}

// packTestHookAfterIndex runs after a bundle index is published and before any
// loose original is removed (tests use it to simulate a crash).
var packTestHookAfterIndex = func(bundle string) error { return nil }

// PackStore runs (or, with DryRun, plans) one pack of a declared class.
func PackStore(homePath string, opts PackOptions) (PackReport, error) {
	class, ok := PackClassByID(opts.ClassID)
	if !ok {
		return PackReport{}, fmt.Errorf("unknown pack class %q; declared: %s", opts.ClassID, strings.Join(PackClassIDs(), ", "))
	}
	coldRoot, err := readyColdRoot(homePath, "new bundles of store "+class.ID)
	if err != nil {
		return PackReport{}, fmt.Errorf("refusing to pack: %w", err)
	}
	floor := PackAgeFloor(class, coldRoot != "")
	if opts.OlderThan == 0 {
		opts.OlderThan = floor
	}
	if opts.OlderThan < floor {
		return PackReport{}, fmt.Errorf("--older-than %s is below the age floor of class %q (%s); refusing", opts.OlderThan, class.ID, floor)
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now().UTC()
	}
	if opts.MaxBundleBytes <= 0 {
		opts.MaxBundleBytes = defaultPackMaxBundleBytes
	}
	if opts.MaxBundleMembers <= 0 {
		opts.MaxBundleMembers = defaultPackMaxBundleMembers
	}
	classDir := packClassDir(homePath, class)
	place := tarPlace{dir: classDir}
	if coldRoot != "" {
		place = tarPlace{dir: coldPackClassDir(coldRoot, class), cold: true}
	}
	tarDir := place.dir
	cutoff := opts.Now.Add(-opts.OlderThan)
	report := PackReport{
		SchemaVersion: "compound.home_pack_report.v1",
		Class:         class.ID, Root: class.Root,
		PackDir:   filepath.ToSlash(filepath.Join(PackRootRel, class.ID)),
		OlderThan: opts.OlderThan.String(), Cutoff: cutoff.UTC().Format(time.RFC3339),
		DryRun: opts.DryRun,
	}
	if tarDir != classDir {
		report.TarDir = tarDir
	}
	// Count before this run creates its directory and lock.
	packFilesBefore, _, err := listPackFiles(classDir)
	if err != nil {
		return report, err
	}
	_, lockErr := os.Lstat(filepath.Join(classDir, packLockName))
	lockMissing := errors.Is(lockErr, fs.ErrNotExist)
	var receipts *os.File
	if !opts.DryRun {
		if err := os.MkdirAll(filepath.Join(classDir, packLookupDir), class.dirMode()); err != nil {
			return report, err
		}
		if place.cold {
			if place, err = prepareColdClassDir(homePath, class, "new bundles of store "+class.ID); err != nil {
				return report, fmt.Errorf("refusing to pack: %w", err)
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
		var recovered []string
		err = withPackClassWriterLock(homePath, class, func() error {
			var recoverErr error
			recovered, recoverErr = recoverPackClass(homePath, class, receipts)
			return recoverErr
		})
		report.Recovered = recovered
		if err != nil {
			return report, fmt.Errorf("finish interrupted pack: %w", err)
		}
	} else if pending, err := pendingPackJournals(classDir); err != nil {
		return report, err
	} else {
		report.Recovered = pending
	}

	_, existing, err := listPackFiles(classDir)
	if err != nil {
		return report, err
	}
	packFiles := packFilesBefore
	report.PackFilesBefore = packFiles
	candidates, loose, skippedRecent, skippedOther, err := scanPackCandidates(homePath, class, cutoff)
	if err != nil {
		return report, err
	}
	report.LooseBefore = loose
	report.SkippedRecent, report.SkippedOther = skippedRecent, skippedOther
	report.EntriesBefore = loose + packFiles

	// Group by UTC day of mtime, then split by the bundle limits.
	byDay := map[string][]packCandidate{}
	for _, c := range candidates {
		day := c.mtime.UTC().Format("2006-01-02")
		byDay[day] = append(byDay[day], c)
		report.Eligible++
		report.EligibleBytes += c.size
	}
	days := make([]string, 0, len(byDay))
	for day := range byDay {
		days = append(days, day)
	}
	sort.Strings(days)
	newShards := map[string]bool{}
	nextSeq := nextPackSeqs(existing)
	for _, day := range days {
		members := byDay[day]
		sort.Slice(members, func(i, j int) bool { return members[i].rel < members[j].rel })
		summary := PackDay{Day: day}
		for start := 0; start < len(members); {
			end, bytes := start, int64(0)
			for end < len(members) && end-start < opts.MaxBundleMembers &&
				(end == start || bytes+members[end].size <= opts.MaxBundleBytes) {
				bytes += members[end].size
				end++
			}
			nextSeq[day]++
			bundle := fmt.Sprintf("%s-%03d", day, nextSeq[day])
			for packNameTaken(classDir, tarDir, bundle) {
				nextSeq[day]++
				bundle = fmt.Sprintf("%s-%03d", day, nextSeq[day])
			}
			batch := members[start:end]
			summary.Bundles = append(summary.Bundles, bundle)
			summary.Files += len(batch)
			summary.Bytes += bytes
			for _, m := range batch {
				key := packShardKey(m.rel)
				if _, err := os.Lstat(packShardPath(classDir, key)); errors.Is(err, fs.ErrNotExist) {
					newShards[key] = true
				}
			}
			if !opts.DryRun {
				commit := func() error {
					return commitPackBundle(homePath, class, place, bundle, day, batch, opts.Now, receipts)
				}
				if class.archiveLock {
					// Archive-history and restore-history move files in this
					// store under the autonomy admission lock; hold it per bundle.
					inner := commit
					commit = func() error { return WithAutonomyAdmissionLock(homePath, inner) }
				}
				if class.private {
					inner := commit
					commit = func() error { return withPackClassWriterLock(homePath, class, inner) }
				}
				if err := commit(); err != nil {
					report.Days = append(report.Days, summary)
					return report, fmt.Errorf("bundle %s: %w", bundle, err)
				}
				report.BundlesCreated++
				report.Packed += len(batch)
				report.PackedBytes += bytes
			}
			start = end
		}
		report.Days = append(report.Days, summary)
	}
	bundles := 0
	for _, d := range report.Days {
		bundles += len(d.Bundles)
	}
	if opts.DryRun {
		report.LooseAfter = loose - report.Eligible
		perBundle := 2
		if tarDir != classDir {
			perBundle = 1
		}
		report.PackFilesAfter = packFiles + perBundle*bundles + len(newShards)
		if lockMissing && bundles > 0 {
			report.PackFilesAfter++
		}
	} else {
		after, _, err := listPackFiles(classDir)
		if err != nil {
			return report, err
		}
		report.PackFilesAfter = after
		_, looseAfter, _, _, err := scanPackCandidates(homePath, class, cutoff)
		if err != nil {
			return report, err
		}
		report.LooseAfter = looseAfter
	}
	report.EntriesAfter = report.LooseAfter + report.PackFilesAfter
	if receipts != nil {
		if err := writePackReceipt(receipts, packReceipt{Class: class.ID, Action: "run", Phase: "committed",
			Members: report.Packed, Bytes: report.PackedBytes, Before: report.EntriesBefore, After: report.EntriesAfter}); err != nil {
			return report, err
		}
	}
	return report, nil
}

func withPackClassWriterLock(homePath string, class PackClass, fn func() error) error {
	if !class.private {
		return fn()
	}
	acquired, err := withPrivateArtifactDirectoryLock(homePath, false, func(*os.Root) error { return fn() })
	if err == nil && !acquired {
		err = fmt.Errorf("store %s: the private artifact writer lock was not acquired", class.ID)
	}
	return err
}

func packDirModeFor(classDir string) os.FileMode {
	if info, err := os.Stat(classDir); err == nil && info.Mode().Perm() == 0o700 {
		return 0o700
	}
	return 0o755
}

func lockPackClass(classDir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(classDir, packLockName), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("another pack run holds %s: %w", filepath.Join(classDir, packLockName), err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

// listPackFiles counts the files a class adds to the home (bundles, indexes,
// journals, lookup shards, lock) and returns the existing bundle names.
func listPackFiles(classDir string) (int, []string, error) {
	count := 0
	var bundles []string
	err := filepath.WalkDir(classDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		count++
		if name, ok := strings.CutSuffix(d.Name(), packIndexSuffix); ok && filepath.Dir(p) == classDir {
			bundles = append(bundles, name)
		}
		return nil
	})
	sort.Strings(bundles)
	return count, bundles, err
}

func nextPackSeqs(bundles []string) map[string]int {
	seqs := map[string]int{}
	for _, b := range bundles {
		i := strings.LastIndexByte(b, '-')
		if i < 0 {
			continue
		}
		if n, err := strconv.Atoi(b[i+1:]); err == nil && n > seqs[b[:i]] {
			seqs[b[:i]] = n
		}
	}
	return seqs
}

// scanPackCandidates walks the class store. It returns the files old enough
// to pack, the loose file count, and the counts of skipped files.
func scanPackCandidates(homePath string, class PackClass, cutoff time.Time) ([]packCandidate, int, int, int, error) {
	root := filepath.Join(homePath, filepath.FromSlash(class.Root))
	var out []packCandidate
	loose, recent, other := 0, 0, 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			if p != root && class.Flat {
				return fs.SkipDir
			}
			return nil
		}
		loose++
		info, err := d.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				loose--
				return nil
			}
			return err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		// Never pack what a writer may still touch: only single-link regular
		// files with a published (non-temp) name, older than the cutoff.
		if !info.Mode().IsRegular() || !ok || st.Nlink != 1 || !class.eligibleName(d.Name()) {
			other++
			return nil
		}
		// In a store filled by renames (operational archive moves keep the
		// old mtime) age is the later of the content change and the inode
		// change, so a moved file waits the full floor after its move.
		if !info.ModTime().Before(cutoff) || (class.ageFromMove && !packStatChangeTime(st).Before(cutoff)) {
			recent++
			return nil
		}
		rel, err := filepath.Rel(homePath, p)
		if err != nil {
			return err
		}
		out = append(out, packCandidate{
			rel: filepath.ToSlash(rel), abs: p, size: info.Size(), mode: info.Mode().Perm(),
			mtime: info.ModTime(), dev: uint64(st.Dev), ino: uint64(st.Ino),
		})
		return nil
	})
	return out, loose, recent, other, err
}

// commitPackBundle writes, verifies and publishes one bundle, then removes the
// loose originals.
func commitPackBundle(homePath string, class PackClass, place tarPlace, bundle, day string, members []packCandidate, now time.Time, receipts *os.File) error {
	classDir := packClassDir(homePath, class)
	journal := packJournal{SchemaVersion: packJournalSchema, Class: class.ID, Bundle: bundle, CreatedAt: now.UTC().Format(time.RFC3339), PublishByLink: true}
	for _, m := range members {
		journal.Members = append(journal.Members, m.rel)
	}
	writeJournal := func() error {
		journalBytes, err := json.Marshal(journal)
		if err != nil {
			return err
		}
		return writeFileSynced(classDir, bundle+packJournalSuffix, journalBytes, 0o644)
	}
	if err := writeJournal(); err != nil {
		return err
	}
	index, err := writeVerifiedBundle(place, class, bundle, day, members, now, func(tarSHA string) error {
		journal.TarSHA256 = tarSHA
		return writeJournal()
	})
	if errors.Is(err, errPackNameTaken) {
		if rmErr := os.Remove(filepath.Join(classDir, bundle+packJournalSuffix)); rmErr != nil {
			return errors.Join(err, rmErr)
		}
		return errors.Join(err, syncDirectory(classDir))
	}
	if err != nil {
		return err
	}
	indexBytes, err := json.MarshalIndent(index, "", " ")
	if err != nil {
		return err
	}
	if err := writeFileSynced(classDir, bundle+packIndexSuffix, indexBytes, 0o644); err != nil {
		return err
	}
	if err := addPackLookupRows(homePath, class, index, receipts); err != nil {
		return err
	}
	if err := packTestHookAfterIndex(bundle); err != nil {
		return err
	}
	// Remove each original only if it is still the exact file that was packed.
	for _, m := range members {
		info, err := os.Lstat(m.abs)
		if err != nil {
			return fmt.Errorf("recheck %s: %w", m.rel, err)
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || info.Size() != m.size || !info.ModTime().Equal(m.mtime) || uint64(st.Dev) != m.dev || uint64(st.Ino) != m.ino {
			return fmt.Errorf("%s changed while it was packed; bundle %s kept with its journal for the next run", m.rel, bundle)
		}
		if err := os.Remove(m.abs); err != nil {
			return err
		}
	}
	for _, dir := range uniqueDirs(members) {
		if err := syncDirectory(dir); err != nil {
			return err
		}
	}
	if err := os.Remove(filepath.Join(classDir, bundle+packJournalSuffix)); err != nil {
		return err
	}
	if err := syncDirectory(classDir); err != nil {
		return err
	}
	return writePackReceipt(receipts, packReceipt{Class: class.ID, Action: "pack", Phase: "committed", Bundle: bundle, Day: day,
		Members: len(members), Bytes: index.BundleBytes, SHA256: index.BundleSHA256})
}

func uniqueDirs(members []packCandidate) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range members {
		d := filepath.Dir(m.abs)
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// writeVerifiedBundle writes the tar under a temp name, fsyncs it, reads every
// member back (as a tar stream and at its indexed offset) and compares the
// SHA-256 with the original's, then links it into place without replacing.
func writeVerifiedBundle(place tarPlace, class PackClass, bundle, day string, members []packCandidate, now time.Time, beforePublish func(tarSHA string) error) (packIndex, error) {
	index := packIndex{SchemaVersion: packIndexSchema, Class: class.ID, Bundle: bundle, Day: day, CreatedAt: now.UTC().Format(time.RFC3339)}
	tmp, err := os.CreateTemp(place.dir, "."+bundle+".tar.tmp-*")
	if err != nil {
		return index, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	defer tmp.Close()
	if err := place.holds(tmp); err != nil {
		return index, err
	}
	cw := &countingWriter{w: tmp}
	tw := tar.NewWriter(cw)
	for _, m := range members {
		src, err := os.Open(m.abs)
		if err != nil {
			return index, err
		}
		hdr := &tar.Header{Name: m.rel, Mode: int64(m.mode), Size: m.size, ModTime: m.mtime.UTC(), Typeflag: tar.TypeReg, Format: tar.FormatPAX}
		if err := tw.WriteHeader(hdr); err != nil {
			src.Close()
			return index, err
		}
		offset := cw.n
		h := sha256.New()
		n, err := io.Copy(io.MultiWriter(tw, h), src)
		src.Close()
		if err != nil {
			return index, fmt.Errorf("copy %s: %w", m.rel, err)
		}
		if n != m.size {
			return index, fmt.Errorf("%s changed size while packing (%d != %d)", m.rel, n, m.size)
		}
		sum := hex.EncodeToString(h.Sum(nil))
		if class.ID == "artifacts" && sum != path.Base(m.rel) {
			return index, fmt.Errorf("artifact %s content does not match its name (SHA-256 %s); not packing a corrupt object", m.rel, sum)
		}
		index.Members = append(index.Members, packMember{Path: m.rel, Offset: offset, Size: m.size, SHA256: sum,
			Mode: uint32(m.mode), MTime: m.mtime.UTC().Format(time.RFC3339Nano)})
	}
	if err := tw.Close(); err != nil {
		return index, err
	}
	if err := tmp.Sync(); err != nil {
		return index, err
	}
	bundleSHA, err := verifyBundleFile(tmpPath, index.Members)
	if err != nil {
		return index, fmt.Errorf("verify before publish: %w", err)
	}
	index.BundleBytes = cw.n
	index.BundleSHA256 = bundleSHA
	if err := tmp.Close(); err != nil {
		return index, err
	}
	if err := beforePublish(bundleSHA); err != nil {
		return index, err
	}
	final := filepath.Join(place.dir, bundle+packTarSuffix)
	if err := os.Link(tmpPath, final); errors.Is(err, fs.ErrExist) {
		return index, fmt.Errorf("%w: %s", errPackNameTaken, final)
	} else if err != nil {
		return index, fmt.Errorf("publish bundle %s: %w", bundle, err)
	}
	return index, syncDirectory(place.dir)
}

var errPackNameTaken = errors.New("a bundle tar with this name already exists, so nothing of this run was published; run the pack again")

func packNameTaken(classDir, tarDir, bundle string) bool {
	paths := []string{
		filepath.Join(classDir, bundle+packTarSuffix),
		filepath.Join(classDir, bundle+packIndexSuffix),
		filepath.Join(classDir, bundle+packJournalSuffix),
		filepath.Join(tarDir, bundle+packTarSuffix),
	}
	for _, p := range paths {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

// verifyBundleFile reads every member back both as a tar stream and at its
// recorded offset and checks name, size and SHA-256. It returns the SHA-256
// of the whole bundle file.
func verifyBundleFile(bundlePath string, members []packMember) (string, error) {
	f, err := os.Open(bundlePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	whole := sha256.New()
	tr := tar.NewReader(io.TeeReader(f, whole))
	for i := 0; ; i++ {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			if i != len(members) {
				return "", fmt.Errorf("bundle holds %d members, index lists %d", i, len(members))
			}
			break
		}
		if err != nil {
			return "", err
		}
		if i >= len(members) || hdr.Name != members[i].Path || hdr.Size != members[i].Size {
			return "", fmt.Errorf("bundle member %d (%s) does not match the index", i, hdr.Name)
		}
		h := sha256.New()
		if _, err := io.Copy(h, tr); err != nil {
			return "", err
		}
		if hex.EncodeToString(h.Sum(nil)) != members[i].SHA256 {
			return "", fmt.Errorf("bundle member %s SHA-256 mismatch in tar stream", hdr.Name)
		}
	}
	if _, err := io.Copy(whole, f); err != nil {
		return "", err
	}
	for _, m := range members {
		h := sha256.New()
		if _, err := io.Copy(h, io.NewSectionReader(f, m.Offset, m.Size)); err != nil {
			return "", err
		}
		if hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
			return "", fmt.Errorf("bundle member %s SHA-256 mismatch at offset %d", m.Path, m.Offset)
		}
	}
	return hex.EncodeToString(whole.Sum(nil)), nil
}

func packedMemberCheck(homePath string, class PackClass, rel string, loc packLocation) error {
	f, err := openPackedMember(homePath, class, rel, loc)
	if err != nil {
		return err
	}
	n, err := io.Copy(io.Discard, f)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if n != loc.Size {
		return fmt.Errorf("store %s: %s in bundle %s read %d bytes, index says %d", class.ID, rel, loc.Bundle, n, loc.Size)
	}
	return nil
}

func addPackLookupRows(homePath string, class PackClass, index packIndex, receipts *os.File) error {
	classDir := packClassDir(homePath, class)
	byShard := map[string][]packMember{}
	for _, m := range index.Members {
		key := packShardKey(m.Path)
		byShard[key] = append(byShard[key], m)
	}
	keys := make([]string, 0, len(byShard))
	for k := range byShard {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lookupDir := filepath.Join(classDir, packLookupDir)
	if err := os.MkdirAll(lookupDir, packDirModeFor(classDir)); err != nil {
		return err
	}
	for _, key := range keys {
		rows, err := loadPackShard(packShardPath(classDir, key))
		if err != nil {
			return err
		}
		merged := make(map[string]packLocation, len(rows)+len(byShard[key]))
		for k, v := range rows {
			merged[k] = v
		}
		var moved []packReceipt
		for _, m := range byShard[key] {
			if prior, ok := merged[m.Path]; ok && prior.Bundle != index.Bundle {
				if prior.SHA256 != m.SHA256 || prior.Size != m.Size {
					return fmt.Errorf("%s already packed in bundle %s with different bytes", m.Path, prior.Bundle)
				}
				checkErr := packedMemberCheck(homePath, class, m.Path, prior)
				if checkErr == nil {
					continue
				}
				moved = append(moved, packReceipt{Class: class.ID, Action: "prior-member-unreadable", Phase: "committed",
					Bundle: prior.Bundle, Member: m.Path, To: index.Bundle, Reason: checkErr.Error()})
			}
			merged[m.Path] = packLocation{Bundle: index.Bundle, Offset: m.Offset, Size: m.Size, SHA256: m.SHA256}
		}
		if err := writeFileSynced(lookupDir, key+".tsv", formatPackShard(merged), 0o644); err != nil {
			return err
		}
		for _, rec := range moved {
			if err := writePackReceipt(receipts, rec); err != nil {
				return err
			}
		}
	}
	return nil
}

func pendingPackJournals(classDir string) ([]string, error) {
	entries, err := os.ReadDir(classDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), packJournalSuffix); ok && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, name)
		}
	}
	return out, nil
}

// recoverPackClass finishes or rolls back every interrupted commit, and
// removes temp files left by a crash. It runs under the class lock.
func recoverPackClass(homePath string, class PackClass, receipts *os.File) ([]string, error) {
	classDir := packClassDir(homePath, class)
	dirs := []string{classDir}
	if coldRoot, err := readyColdRoot(homePath, "interrupted bundles of store "+class.ID); err != nil {
		return nil, err
	} else if coldRoot != "" {
		dirs = append(dirs, coldPackClassDir(coldRoot, class))
	}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) && dir != classDir {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") && strings.Contains(e.Name(), ".tmp-") {
				if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return nil, err
				}
			}
		}
	}
	pending, err := pendingPackJournals(classDir)
	if err != nil {
		return nil, err
	}
	var done []string
	for _, bundle := range pending {
		action, err := recoverPackBundle(homePath, class, bundle, receipts)
		if err != nil {
			return done, fmt.Errorf("bundle %s: %w", bundle, err)
		}
		done = append(done, bundle+": "+action)
		if err := writePackReceipt(receipts, packReceipt{Class: class.ID, Action: action, Phase: "committed", Bundle: bundle}); err != nil {
			return done, err
		}
	}
	return done, nil
}

func recoverPackBundle(homePath string, class PackClass, bundle string, receipts *os.File) (string, error) {
	classDir := packClassDir(homePath, class)
	journalPath := filepath.Join(classDir, bundle+packJournalSuffix)
	indexBytes, err := os.ReadFile(filepath.Join(classDir, bundle+packIndexSuffix))
	if errors.Is(err, fs.ErrNotExist) {
		// The index was never published: no reader can see the bundle and no
		// original was removed. Roll back.
		return rollbackPackBundle(homePath, class, bundle, journalPath)
	}
	if err != nil {
		return "", err
	}
	var index packIndex
	if err := json.Unmarshal(indexBytes, &index); err != nil || index.SchemaVersion != packIndexSchema || index.Bundle != bundle {
		return "", fmt.Errorf("index unreadable or not for this bundle: %v", err)
	}
	tarPath, err := packBundlePath(homePath, class, bundle)
	if err != nil {
		return "", err
	}
	if _, err := verifyBundleFile(tarPath, index.Members); err != nil {
		return "", fmt.Errorf("published bundle fails verification; originals kept: %w", err)
	}
	if err := addPackLookupRows(homePath, class, index, receipts); err != nil {
		return "", err
	}
	// Roll forward: remove an original only when its bytes equal the member.
	for _, m := range index.Members {
		abs := filepath.Join(homePath, filepath.FromSlash(m.Path))
		f, err := os.Open(abs)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		h := sha256.New()
		_, copyErr := io.Copy(h, f)
		f.Close()
		if copyErr != nil {
			return "", copyErr
		}
		if hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
			return "", fmt.Errorf("%s differs from its packed copy; left both for review", m.Path)
		}
		if err := os.Remove(abs); err != nil {
			return "", err
		}
		if err := syncDirectory(filepath.Dir(abs)); err != nil {
			return "", err
		}
	}
	if err := os.Remove(journalPath); err != nil {
		return "", err
	}
	return "rollforward", syncDirectory(classDir)
}

func rollbackPackBundle(homePath string, class PackClass, bundle, journalPath string) (string, error) {
	classDir := packClassDir(homePath, class)
	var journal packJournal
	if data, err := os.ReadFile(journalPath); err != nil {
		return "", err
	} else if err := json.Unmarshal(data, &journal); err != nil {
		journal = packJournal{}
	}
	dirs := []string{classDir}
	if coldRoot, err := readyColdRoot(homePath, "bundle "+bundle); err != nil {
		return "", err
	} else if coldRoot != "" {
		dirs = append(dirs, coldPackClassDir(coldRoot, class))
	}
	action := "rollback"
	for _, dir := range dirs {
		tarPath := filepath.Join(dir, bundle+packTarSuffix)
		info, err := os.Lstat(tarPath)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		ours := false
		switch {
		case journal.TarSHA256 != "" && info.Mode().IsRegular():
			sum, _, err := fileSHA256(tarPath)
			if err != nil {
				return "", err
			}
			ours = sum == journal.TarSHA256
		case !journal.PublishByLink && dir == classDir:
			ours = true
		}
		if !ours {
			action = "rollback-kept-other-tar"
			continue
		}
		if err := os.Remove(tarPath); err != nil {
			return "", err
		}
		if err := syncDirectory(dir); err != nil {
			return "", err
		}
	}
	if err := os.Remove(journalPath); err != nil {
		return "", err
	}
	return action, syncDirectory(classDir)
}

func writePackReceipt(f *os.File, rec packReceipt) error {
	if f == nil {
		return nil
	}
	rec.TS = time.Now().UTC().Format(time.RFC3339Nano)
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

func PackAgeFloor(class PackClass, toCold bool) time.Duration {
	if toCold && class.ColdAgeFloor > 0 {
		return class.ColdAgeFloor
	}
	return class.AgeFloor
}
