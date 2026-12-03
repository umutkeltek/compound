package home

// Store packing keeps the home's file count bounded. Old immutable files of a
// declared store move into one verified bundle per UTC day, and every reader of
// that store resolves a home-relative path to its loose file or its bundle
// member through OpenStoreFile / ReadStoreFile / StatStoreFile / ListStoreDir.
//
// Layout under PackRootRel/<class>/:
//
//	<bundle>.tar          POSIX tar of the members, named by home-relative path
//	<bundle>.index.json   offset, size and SHA-256 of every member (bundle authority)
//	<bundle>.commit.json  journal; present only while a bundle is being committed
//	lookup/<xx>.tsv       derived path -> member lookup, sharded by sha256(path)[:1 byte]
//	.lock                 flock that keeps one pack run per class
//
// Commit order (store_pack_run.go): journal, verified tar, index, lookup
// shards, remove loose originals, remove journal. A crash before the index
// exists rolls back; after it, the next run rolls forward. While a journal
// exists a member may be both loose and packed with identical bytes; without a
// journal that state is a conflict and the reader fails loudly.

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// PackRootRel is the home-relative directory that holds every pack class.
	PackRootRel = "archives/packs"
	// PackReceiptRel is the receipt journal of pack runs.
	PackReceiptRel = "state/retention-receipts/pack.jsonl"

	packIndexSchema   = "compound.home_pack_index.v1"
	packJournalSchema = "compound.home_pack_journal.v1"
	packLookupDir     = "lookup"
	packLockName      = ".lock"
	packTarSuffix     = ".tar"
	packIndexSuffix   = ".index.json"
	packJournalSuffix = ".commit.json"
)

// PackClass declares one store whose old files may be packed. Only stores
// whose files are immutable once written are declared, and every reader of a
// declared store goes through the store-file functions in this file.
type PackClass struct {
	ID           string        `json:"id"`
	Root         string        `json:"root"`
	Description  string        `json:"description"`
	AgeFloor     time.Duration `json:"age_floor"`
	ColdAgeFloor time.Duration `json:"cold_age_floor,omitempty"`
	// Flat stores keep members directly under Root; nested stores keep a tree.
	Flat bool `json:"flat"`
	// eligibleName accepts the base names a writer publishes (never temps).
	eligibleName func(string) bool `json:"-"`
	// archiveLock: the store's writers (archive-history, restore-history)
	// hold the autonomy admission lock, so each bundle commit holds it too.
	archiveLock bool `json:"-"`
	// ageFromMove: files arrive by rename, which keeps the old mtime, so a
	// file's age also counts from its inode change time. Content-addressed
	// stores leave it off: a bulk permission repair moves every ctime and
	// changes no content.
	ageFromMove bool `json:"-"`
	private     bool `json:"-"`
}

var packClasses = []PackClass{
	{
		ID:           "artifacts",
		Root:         "artifacts/sha256",
		Description:  "public content-addressed artifacts; immutable, named by their SHA-256",
		AgeFloor:     30 * 24 * time.Hour,
		ColdAgeFloor: 7 * 24 * time.Hour,
		Flat:         true,
		eligibleName: isLowerHex64,
	},
	{
		ID:           "private-artifacts",
		Root:         privateArtifactRelativeDir,
		Description:  "private content-addressed artifacts (proof and capture evidence); immutable, named by their SHA-256",
		AgeFloor:     30 * 24 * time.Hour,
		ColdAgeFloor: 7 * 24 * time.Hour,
		Flat:         true,
		eligibleName: isLowerHex64,
		private:      true,
	},
	{
		ID:           "memory-candidate-archive",
		Root:         OperationalArchiveFilesRel + "/inbox/memory-candidates",
		Description:  "archived memory candidates moved by home archive-history; immutable once archived",
		AgeFloor:     30 * 24 * time.Hour,
		Flat:         true,
		eligibleName: func(name string) bool { return strings.HasSuffix(name, ".json") && !strings.HasPrefix(name, ".") },
		archiveLock:  true,
		ageFromMove:  true,
	},
}

// PackClasses returns the declared pack classes sorted by ID.
func PackClasses() []PackClass {
	out := append([]PackClass(nil), packClasses...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// PackClassIDs returns the declared class IDs.
func PackClassIDs() []string {
	ids := make([]string, 0, len(packClasses))
	for _, class := range PackClasses() {
		ids = append(ids, class.ID)
	}
	return ids
}

// PackClassByID resolves one declared class.
func PackClassByID(id string) (PackClass, bool) {
	for _, class := range packClasses {
		if class.ID == id {
			return class, true
		}
	}
	return PackClass{}, false
}

func isLowerHex64(name string) bool {
	if len(name) != 64 {
		return false
	}
	for _, r := range name {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// packClassForRel returns the class whose store holds rel (a cleaned,
// home-relative slash path to a file), or false.
func packClassForRel(rel string) (PackClass, bool) {
	for _, class := range packClasses {
		rest, ok := strings.CutPrefix(rel, class.Root+"/")
		if !ok || rest == "" {
			continue
		}
		if class.Flat && strings.Contains(rest, "/") {
			continue
		}
		return class, true
	}
	return PackClass{}, false
}

func packClassDir(homePath string, class PackClass) string {
	return filepath.Join(homePath, filepath.FromSlash(PackRootRel), class.ID)
}

// PackConflictError reports a member that exists both loose and packed with no
// commit in progress. The store must not be read until an operator resolves it.
type PackConflictError struct {
	Class  string
	Rel    string
	Bundle string
}

func (e *PackConflictError) Error() string {
	return fmt.Sprintf("store %s: %s exists both loose and in bundle %s with no pack commit in progress; refusing to read the store (compare the two copies, then remove one)", e.Class, e.Rel, e.Bundle)
}

// packMember is one bundle member as recorded in a bundle index.
type packMember struct {
	Path   string `json:"path"`
	Offset int64  `json:"offset"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Mode   uint32 `json:"mode"`
	MTime  string `json:"mtime"`
}

type packIndex struct {
	SchemaVersion string       `json:"schema_version"`
	Class         string       `json:"class"`
	Bundle        string       `json:"bundle"`
	Day           string       `json:"day"`
	CreatedAt     string       `json:"created_at"`
	BundleBytes   int64        `json:"bundle_bytes"`
	BundleSHA256  string       `json:"bundle_sha256"`
	Members       []packMember `json:"members"`
}

// packLocation is one lookup row: where a packed path lives.
type packLocation struct {
	Bundle string
	Offset int64
	Size   int64
	SHA256 string
}

func packShardKey(rel string) string {
	sum := sha256.Sum256([]byte(rel))
	return hex.EncodeToString(sum[:1])
}

func packShardPath(classDir, key string) string {
	return filepath.Join(classDir, packLookupDir, key+".tsv")
}

// --- lookup shard cache -----------------------------------------------------

type packShardCacheEntry struct {
	modTime time.Time
	size    int64
	rows    map[string]packLocation
}

var packShardCache = struct {
	sync.Mutex
	entries map[string]packShardCacheEntry
}{entries: map[string]packShardCacheEntry{}}

// lookupPacked returns where rel is packed, or false. A missing pack class
// directory or shard means nothing of that shard is packed.
func lookupPacked(homePath string, class PackClass, rel string) (packLocation, bool, error) {
	shard := packShardPath(packClassDir(homePath, class), packShardKey(rel))
	rows, err := loadPackShard(shard)
	if err != nil {
		return packLocation{}, false, err
	}
	loc, ok := rows[rel]
	return loc, ok, nil
}

func loadPackShard(shard string) (map[string]packLocation, error) {
	info, err := os.Lstat(shard)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("pack lookup %s is not a regular file", shard)
	}
	packShardCache.Lock()
	cached, ok := packShardCache.entries[shard]
	packShardCache.Unlock()
	if ok && cached.modTime.Equal(info.ModTime()) && cached.size == info.Size() {
		return cached.rows, nil
	}
	data, err := os.ReadFile(shard)
	if err != nil {
		return nil, err
	}
	rows, err := parsePackShard(data)
	if err != nil {
		return nil, fmt.Errorf("pack lookup %s: %w", shard, err)
	}
	packShardCache.Lock()
	packShardCache.entries[shard] = packShardCacheEntry{modTime: info.ModTime(), size: info.Size(), rows: rows}
	packShardCache.Unlock()
	return rows, nil
}

func parsePackShard(data []byte) (map[string]packLocation, error) {
	rows := map[string]packLocation{}
	for i, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 5 {
			return nil, fmt.Errorf("line %d: want 5 fields, got %d", i+1, len(fields))
		}
		offset, err1 := strconv.ParseInt(fields[2], 10, 64)
		size, err2 := strconv.ParseInt(fields[3], 10, 64)
		if err1 != nil || err2 != nil || offset < 0 || size < 0 || len(fields[4]) != 64 {
			return nil, fmt.Errorf("line %d: malformed row", i+1)
		}
		rows[fields[0]] = packLocation{Bundle: fields[1], Offset: offset, Size: size, SHA256: fields[4]}
	}
	return rows, nil
}

func formatPackShard(rows map[string]packLocation) []byte {
	keys := make([]string, 0, len(rows))
	for k := range rows {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		loc := rows[k]
		fmt.Fprintf(&b, "%s\t%s\t%d\t%d\t%s\n", k, loc.Bundle, loc.Offset, loc.Size, loc.SHA256)
	}
	return []byte(b.String())
}

// --- readers ----------------------------------------------------------------

// StoreFile is an opened loose file or packed bundle member. Reading a packed
// member to EOF verifies its SHA-256; a mismatch is returned as a read error.
type StoreFile struct {
	io.Reader
	Size   int64
	Packed bool
	Bundle string
	closer io.Closer
}

// Close releases the underlying file.
func (f *StoreFile) Close() error { return f.closer.Close() }

func cleanStoreRel(homePath, pathOrRel string) (string, error) {
	rel := pathOrRel
	if filepath.IsAbs(pathOrRel) {
		r, err := filepath.Rel(homePath, pathOrRel)
		if err != nil {
			return "", err
		}
		rel = r
	}
	rel = path.Clean(filepath.ToSlash(rel))
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, "/") {
		return "", fmt.Errorf("store path %q is outside the home", pathOrRel)
	}
	return rel, nil
}

// OpenStoreFile opens a home file by absolute path or home-relative path. For
// a declared pack class it resolves a packed member transparently; for any
// other path it opens the loose file. A missing file returns an error that
// wraps fs.ErrNotExist.
func OpenStoreFile(homePath, pathOrRel string) (*StoreFile, error) {
	rel, err := cleanStoreRel(homePath, pathOrRel)
	if err != nil {
		return nil, err
	}
	abs := filepath.Join(homePath, filepath.FromSlash(rel))
	class, packable := packClassForRel(rel)
	loose, looseErr := openLooseRegular(abs)
	if looseErr != nil && !errors.Is(looseErr, fs.ErrNotExist) {
		return nil, looseErr
	}
	if !packable {
		if looseErr != nil {
			return nil, looseErr
		}
		return loose, nil
	}
	loc, packed, err := lookupPacked(homePath, class, rel)
	if err != nil {
		if loose != nil {
			loose.Close()
		}
		return nil, err
	}
	if loose != nil {
		if packed && !packCommitInProgress(homePath, class, loc.Bundle) {
			loose.Close()
			return nil, &PackConflictError{Class: class.ID, Rel: rel, Bundle: loc.Bundle}
		}
		return loose, nil
	}
	if !packed {
		// A *fs.PathError keeps os.IsNotExist true for callers that test it.
		return nil, &fs.PathError{Op: "open", Path: abs, Err: fs.ErrNotExist}
	}
	return openPackedMember(homePath, class, rel, loc)
}

func openPackedStoreFile(homePath, pathOrRel string) (*StoreFile, error) {
	rel, err := cleanStoreRel(homePath, pathOrRel)
	if err != nil {
		return nil, err
	}
	notPacked := &fs.PathError{Op: "open", Path: filepath.Join(homePath, filepath.FromSlash(rel)), Err: fs.ErrNotExist}
	class, packable := packClassForRel(rel)
	if !packable {
		return nil, notPacked
	}
	loc, packed, err := lookupPacked(homePath, class, rel)
	if err != nil {
		return nil, err
	}
	if !packed {
		return nil, notPacked
	}
	return openPackedMember(homePath, class, rel, loc)
}

func (c PackClass) dirMode() os.FileMode {
	if c.private {
		return 0o700
	}
	return 0o755
}

func openLooseRegular(abs string) (*StoreFile, error) {
	info, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", abs)
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	return &StoreFile{Reader: f, Size: info.Size(), closer: f}, nil
}

func packCommitInProgress(homePath string, class PackClass, bundle string) bool {
	_, err := os.Lstat(filepath.Join(packClassDir(homePath, class), bundle+packJournalSuffix))
	return err == nil
}

func openPackedMember(homePath string, class PackClass, rel string, loc packLocation) (*StoreFile, error) {
	f, err := openPackBundle(homePath, class, loc.Bundle)
	if err != nil {
		var missing *ColdRootMissingError
		if errors.As(err, &missing) {
			missing.What = fmt.Sprintf("store %s: %s (packed in bundle %s)", class.ID, rel, loc.Bundle)
			return nil, missing
		}
		return nil, fmt.Errorf("store %s: %s is packed in %s but the bundle cannot be opened: %w", class.ID, rel, loc.Bundle, err)
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if loc.Offset+loc.Size > info.Size() {
		f.Close()
		return nil, fmt.Errorf("store %s: %s member range exceeds bundle %s", class.ID, rel, loc.Bundle)
	}
	reader := &verifyingReader{
		r: io.NewSectionReader(f, loc.Offset, loc.Size), h: sha256.New(),
		want: loc.SHA256, label: fmt.Sprintf("store %s: %s in bundle %s", class.ID, rel, loc.Bundle),
	}
	return &StoreFile{Reader: reader, Size: loc.Size, Packed: true, Bundle: loc.Bundle, closer: f}, nil
}

type verifyingReader struct {
	r     io.Reader
	h     hash.Hash
	want  string
	label string
	done  bool
}

func (v *verifyingReader) Read(p []byte) (int, error) {
	n, err := v.r.Read(p)
	v.h.Write(p[:n])
	if errors.Is(err, io.EOF) && !v.done {
		v.done = true
		if got := hex.EncodeToString(v.h.Sum(nil)); got != v.want {
			return n, fmt.Errorf("%s: SHA-256 %s, index says %s", v.label, got, v.want)
		}
	}
	return n, err
}

// ReadStoreFile returns the whole body of a home file, resolving packed
// members (verified) transparently.
func ReadStoreFile(homePath, pathOrRel string) ([]byte, error) {
	f, err := OpenStoreFile(homePath, pathOrRel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// StatStoreFile reports whether a home file exists loose or packed and its size.
func StatStoreFile(homePath, pathOrRel string) (size int64, packed bool, err error) {
	f, err := OpenStoreFile(homePath, pathOrRel)
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	return f.Size, f.Packed, nil
}

// StoreDirEntry is one name directly under a store directory.
type StoreDirEntry struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Packed bool   `json:"packed"`
}

// ListStoreDir lists the regular files directly under a home directory,
// including packed members of a declared pack class. A name present both
// loose and packed with no commit in progress is a PackConflictError.
func ListStoreDir(homePath, pathOrRel string) ([]StoreDirEntry, error) {
	relDir, err := cleanStoreRel(homePath, pathOrRel)
	if err != nil {
		return nil, err
	}
	absDir := filepath.Join(homePath, filepath.FromSlash(relDir))
	byName := map[string]StoreDirEntry{}
	entries, err := os.ReadDir(absDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	looseMissing := err != nil
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		byName[entry.Name()] = StoreDirEntry{Name: entry.Name(), Size: info.Size()}
	}
	var class PackClass
	packable := false
	for _, c := range packClasses {
		if relDir == c.Root || (!c.Flat && strings.HasPrefix(relDir, c.Root+"/")) {
			class, packable = c, true
			break
		}
	}
	if packable {
		rows, err := loadAllPackShards(packClassDir(homePath, class))
		if err != nil {
			return nil, err
		}
		for rel, loc := range rows {
			if path.Dir(rel) != relDir {
				continue
			}
			name := path.Base(rel)
			if _, loose := byName[name]; loose && !packCommitInProgress(homePath, class, loc.Bundle) {
				return nil, &PackConflictError{Class: class.ID, Rel: rel, Bundle: loc.Bundle}
			} else if loose {
				continue
			}
			byName[name] = StoreDirEntry{Name: name, Size: loc.Size, Packed: true}
		}
	}
	if looseMissing && len(byName) == 0 {
		return nil, &fs.PathError{Op: "readdir", Path: absDir, Err: fs.ErrNotExist}
	}
	out := make([]StoreDirEntry, 0, len(byName))
	for _, entry := range byName {
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func loadAllPackShards(classDir string) (map[string]packLocation, error) {
	entries, err := os.ReadDir(filepath.Join(classDir, packLookupDir))
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]packLocation{}, nil
	}
	if err != nil {
		return nil, err
	}
	all := map[string]packLocation{}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".tsv") || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		rows, err := loadPackShard(filepath.Join(classDir, packLookupDir, entry.Name()))
		if err != nil {
			return nil, err
		}
		for k, v := range rows {
			all[k] = v
		}
	}
	return all, nil
}

// writeFileSynced writes data to a temp name in dir, fsyncs it and renames it
// over name, then fsyncs dir.
func writeFileSynced(dir, name string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(dir, "."+name+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	w := bufio.NewWriter(tmp)
	if _, err := w.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := w.Flush(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, filepath.Join(dir, name)); err != nil {
		return err
	}
	return syncDirectory(dir)
}

// storePackedLocation reports whether a home file (absolute or home-relative)
// is packed in a bundle, ignoring the loose copy.
func storePackedLocation(homePath, pathOrRel string) (packLocation, bool, error) {
	rel, err := cleanStoreRel(homePath, pathOrRel)
	if err != nil {
		return packLocation{}, false, err
	}
	class, ok := packClassForRel(rel)
	if !ok {
		return packLocation{}, false, nil
	}
	return lookupPacked(homePath, class, rel)
}

// CheckStoreConflict returns a PackConflictError when a loose home file is
// also packed with no commit in progress. Readers that open a loose file by
// their own rooted path call it so a duplicate fails loudly there too.
func CheckStoreConflict(homePath, pathOrRel string) error {
	rel, err := cleanStoreRel(homePath, pathOrRel)
	if err != nil {
		return err
	}
	class, ok := packClassForRel(rel)
	if !ok {
		return nil
	}
	loc, packed, err := lookupPacked(homePath, class, rel)
	if err != nil || !packed || packCommitInProgress(homePath, class, loc.Bundle) {
		return err
	}
	return &PackConflictError{Class: class.ID, Rel: rel, Bundle: loc.Bundle}
}

// dropLooseIfPacked removes a loose file a writer just published when a pack
// run packed the same path meanwhile (content-addressed stores only: equal
// names mean equal bytes, which the packed member verifies on read).
func dropLooseIfPacked(homePath, absPath string) error {
	_, packed, err := storePackedLocation(homePath, absPath)
	if err != nil || !packed {
		return err
	}
	if err := os.Remove(absPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return syncDirectory(filepath.Dir(absPath))
}
