package contract

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"compound/internal/home"
)

const (
	PickerFlagsRelPath     = "indexes/brief-picker-flags.json"
	pickerFlagsSchema      = "compound.brief-picker-flags.v1"
	pickerFlagsMaxBytes    = 4 << 20
	pickerFlagsMaxFiles    = 20000
	pickerFlagsMissingSize = -1
)

type pickerFlagStat struct {
	Size    int64 `json:"size"`
	ModNano int64 `json:"mod_ns"`
}

type pickerFlagIndex struct {
	Schema string                    `json:"schema"`
	Key    string                    `json:"key"`
	Digest string                    `json:"digest"`
	Files  map[string]pickerFlagStat `json:"files"`
	Flags  map[string]string         `json:"flags"`
}

func pickerFlagFileStat(path string) pickerFlagStat {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return pickerFlagStat{Size: pickerFlagsMissingSize}
	}
	return pickerFlagStat{Size: info.Size(), ModNano: info.ModTime().UnixNano()}
}

func pickerLedgerKey(dir string, now time.Time) (string, map[string]pickerFlagStat, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, false
	}
	stats := map[string]pickerFlagStat{}
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00", pickerFlagsSchema, filepath.Clean(dir), now.UTC().Format(noteValidityDateLayout))
	found := false
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".ndjson") {
			continue
		}
		file := filepath.Join(filepath.Clean(dir), e.Name())
		st := pickerFlagFileStat(file)
		stats[file] = st
		fmt.Fprintf(h, "%s\x00%d\x00%d\x00", e.Name(), st.Size, st.ModNano)
		found = true
	}
	return hex.EncodeToString(h.Sum(nil)), stats, found
}

func (idx pickerFlagIndex) digest() string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00", idx.Schema, idx.Key)
	files := make([]string, 0, len(idx.Files))
	for f := range idx.Files {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		st := idx.Files[f]
		fmt.Fprintf(h, "f\x00%s\x00%d\x00%d\x00", f, st.Size, st.ModNano)
	}
	notes := make([]string, 0, len(idx.Flags))
	for n := range idx.Flags {
		notes = append(notes, n)
	}
	sort.Strings(notes)
	for _, n := range notes {
		fmt.Fprintf(h, "g\x00%s\x00%s\x00", n, idx.Flags[n])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (idx pickerFlagIndex) complete(key string, ledgerFiles map[string]pickerFlagStat) bool {
	if idx.Schema != pickerFlagsSchema || idx.Key != key || idx.Files == nil || idx.Flags == nil || idx.Digest != idx.digest() {
		return false
	}
	for file, want := range ledgerFiles {
		if got, ok := idx.Files[file]; !ok || got != want {
			return false
		}
	}
	for note := range idx.Flags {
		if _, ok := idx.Files[note]; !ok {
			return false
		}
	}
	return true
}

func pickerFlagsPath(homePath string) string {
	if strings.TrimSpace(homePath) == "" {
		return ""
	}
	return filepath.Join(homePath, filepath.FromSlash(PickerFlagsRelPath))
}

func loadPickerFlagIndex(path, key string, ledgerFiles map[string]pickerFlagStat) (map[string]string, bool) {
	if path == "" {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, pickerFlagsMaxBytes+1))
	if err != nil || len(raw) > pickerFlagsMaxBytes {
		return nil, false
	}
	var idx pickerFlagIndex
	if json.Unmarshal(raw, &idx) != nil || !idx.complete(key, ledgerFiles) {
		return nil, false
	}
	for file, want := range idx.Files {
		if pickerFlagFileStat(file) != want {
			return nil, false
		}
	}
	return idx.Flags, true
}

func pickerFlagsFromLedger(ledger *NoteValidityLedger, now time.Time) (map[string]string, map[string]pickerFlagStat) {
	watched := map[string]bool{}
	for _, note := range ledger.Notes() {
		watched[filepath.Clean(note)] = true
	}
	for _, rec := range ledger.Records {
		for _, target := range rec.ReplacedBy {
			if strings.TrimSpace(target) != "" {
				watched[filepath.Clean(target)] = true
			}
		}
	}
	paths := make([]string, 0, len(watched))
	for p := range watched {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	files := make(map[string]pickerFlagStat, len(paths))
	for _, p := range paths {
		files[p] = pickerFlagFileStat(p)
	}
	view := newNoteValidityView(ledger)
	flags := map[string]string{}
	for _, note := range ledger.Notes() {
		key := filepath.Clean(note)
		if flag := pickerFlag(noteValidityMarker(view.resolve(key), now)); flag != "" {
			flags[key] = flag
		}
	}
	return flags, files
}

func pickerFlag(marker string) string {
	if strings.HasPrefix(marker, "[ENDS ") {
		return ""
	}
	return sanitizeBriefText(marker)
}

func pickerValidityFlags(homePath string, cfg *ValidityConfig, now time.Time) map[string]string {
	if cfg == nil {
		return nil
	}
	dir, err := NoteValidityLedgerDir(homePath, cfg, "")
	if err != nil {
		return nil
	}
	key, ledgerFiles, ok := pickerLedgerKey(dir, now)
	if !ok {
		return nil
	}
	path := pickerFlagsPath(homePath)
	if flags, ok := loadPickerFlagIndex(path, key, ledgerFiles); ok {
		return flags
	}
	ledger, err := LoadNoteValidityLedger(dir)
	if err != nil || len(ledger.Records) == 0 {
		return nil
	}
	flags, files := pickerFlagsFromLedger(ledger, now)
	for file, st := range ledgerFiles {
		files[file] = st
	}
	if again, _, ok := pickerLedgerKey(dir, now); path != "" && ok && again == key && len(files) <= pickerFlagsMaxFiles {
		idx := pickerFlagIndex{Schema: pickerFlagsSchema, Key: key, Files: files, Flags: flags}
		idx.Digest = idx.digest()
		if raw, err := json.Marshal(idx); err == nil && len(raw) <= pickerFlagsMaxBytes {
			_ = home.WriteFileAtomic(path, raw, 0o600)
		}
	}
	return flags
}

func withPickerValidityFlags(index []pickerEntry, flags map[string]string) []pickerEntry {
	if len(flags) == 0 {
		return index
	}
	for i, e := range index {
		index[i].flag = flags[filepath.Clean(e.key)]
	}
	return index
}
