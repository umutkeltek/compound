package hook

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"compound/internal/home"
)

const (
	RecordsSettingSchemaVersion = "compound.records_setting.v0.1"
	RecordsSettingRel           = "config/records.json"
	RecordsLight                = "light"
	RecordsFull                 = "full"
	RecordsDefaultKeepDays      = 30
	RecordsCommandMaxBytes      = 120
	RecordsNameMaxBytes         = 400
	RecordsListMax              = 50
	RecordsKeyMaxBytes          = 64
	RecordsHashMinBytes         = 32
	recordsKeepDaysMax          = 36500
)

type RecordsSetting struct {
	SchemaVersion string `json:"schema_version"`
	Mode          string `json:"mode"`
	KeepDays      int    `json:"keep_days"`
	ChangedAt     string `json:"changed_at,omitempty"`
}

type SpoolRecords struct {
	Records string                      `json:"records,omitempty"`
	Omitted map[string]SpoolFingerprint `json:"omitted_fields,omitempty"`
}

type SpoolFingerprint struct {
	SHA256 string            `json:"sha256,omitempty"`
	Bytes  int               `json:"bytes"`
	Name   *SpoolFingerprint `json:"name,omitempty"`
}

var recordsTopLevelNames = map[string]bool{
	"session_id": true, "agent_id": true, "agent_type": true, "cwd": true, "hook_event_name": true,
	"tool_name": true, "tool_use_id": true, "transcript_path": true, "permission_mode": true,
}

var recordsToolInputNames = map[string]bool{
	"file_path": true, "filePath": true, "path": true, "paths": true, "notebook_path": true,
	"pattern": true, "glob": true, "url": true, "cwd": true, "workdir": true, "directory": true,
}

func RecordsSettingPath(homePath string) string {
	return filepath.Join(homePath, filepath.FromSlash(RecordsSettingRel))
}

func damagedRecordsSetting() RecordsSetting {
	return RecordsSetting{SchemaVersion: RecordsSettingSchemaVersion, Mode: RecordsLight, KeepDays: 0}
}

func LoadRecordsSetting(homePath string) (RecordsSetting, bool, error) {
	path := RecordsSettingPath(homePath)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return RecordsSetting{SchemaVersion: RecordsSettingSchemaVersion, Mode: RecordsFull}, false, nil
	}
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("it is not a regular file (%s)", info.Mode().Type())
	}
	var data []byte
	if err == nil {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return damagedRecordsSetting(), true, fmt.Errorf("the records setting %s cannot be read: %v", path, err)
	}
	setting, err := parseRecordsSetting(data)
	if err != nil {
		return damagedRecordsSetting(), true, fmt.Errorf("the records setting %s is damaged: %v", path, err)
	}
	return setting, true, nil
}

func parseRecordsSetting(data []byte) (RecordsSetting, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return RecordsSetting{}, errors.New("it is not a JSON object")
	}
	setting := RecordsSetting{KeepDays: RecordsDefaultKeepDays}
	if json.Unmarshal(fields["schema_version"], &setting.SchemaVersion) != nil || setting.SchemaVersion != RecordsSettingSchemaVersion {
		return RecordsSetting{}, fmt.Errorf("unknown schema_version (want %s)", RecordsSettingSchemaVersion)
	}
	if json.Unmarshal(fields["mode"], &setting.Mode) != nil || (setting.Mode != RecordsLight && setting.Mode != RecordsFull) {
		return RecordsSetting{}, errors.New("mode must be light or full")
	}
	if raw, ok := fields["keep_days"]; ok {
		var days float64
		if json.Unmarshal(raw, &days) != nil || days < 0 || days != math.Trunc(days) || days > recordsKeepDaysMax {
			return RecordsSetting{}, errors.New("keep_days must be a whole number of days, 0 or more")
		}
		setting.KeepDays = int(days)
	}
	if raw, ok := fields["changed_at"]; ok {
		_ = json.Unmarshal(raw, &setting.ChangedAt)
	}
	return setting, nil
}

func WriteRecordsSetting(homePath string, setting RecordsSetting) error {
	setting.SchemaVersion = RecordsSettingSchemaVersion
	data, err := json.MarshalIndent(setting, "", "  ")
	if err != nil {
		return err
	}
	path := RecordsSettingPath(homePath)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".records-*.json")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func applyRecordsSetting(homePath string, line SpoolLine, now time.Time) SpoolLine {
	setting, exists, err := LoadRecordsSetting(homePath)
	if !exists {
		return line
	}
	if err != nil {
		return LightSpoolLine(line)
	}
	if setting.KeepDays > 0 {
		_, _ = PruneStepRecords(homePath, now, setting.KeepDays)
	}
	if setting.Mode != RecordsLight {
		return line
	}
	return LightSpoolLine(line)
}

func LightSpoolLine(line SpoolLine) SpoolLine {
	line.Records = RecordsLight
	if !recordsSafeText(line.SessionID) {
		line.SessionID = ""
	}
	if !recordsSafeText(line.ToolName) {
		line.ToolName = ""
	}
	if len(line.Input) == 0 {
		return line
	}
	omitted := map[string]SpoolFingerprint{}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(line.Input, &fields); err != nil || fields == nil {
		omitted["input"] = recordsFingerprint(line.Input)
		line.Input, line.Omitted = nil, omitted
		return line
	}
	kept := map[string]json.RawMessage{}
	unnamed := 0
	for _, key := range sortedRecordKeys(fields) {
		raw := fields[key]
		switch {
		case !recordsSafeKey(key):
			unnamed++
			omitted[fmt.Sprintf("#%d", unnamed)] = namedFingerprint(key, raw)
		case key == "tool_input":
			if toolInput, ok := lightToolInput(raw, omitted); ok {
				kept[key] = toolInput
			}
		case recordsTopLevelNames[key] && recordsSafeString(raw):
			kept[key] = raw
		default:
			omitted[key] = recordsFingerprint(raw)
		}
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		omitted["input"] = recordsFingerprint(line.Input)
		encoded = nil
	}
	line.Input = encoded
	if len(omitted) > 0 {
		line.Omitted = omitted
	}
	return line
}

func lightToolInput(raw json.RawMessage, omitted map[string]SpoolFingerprint) (json.RawMessage, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		omitted["tool_input"] = recordsFingerprint(raw)
		return nil, false
	}
	kept := map[string]json.RawMessage{}
	unnamed := 0
	for _, key := range sortedRecordKeys(fields) {
		value := fields[key]
		if !recordsSafeKey(key) {
			unnamed++
			omitted[fmt.Sprintf("tool_input.#%d", unnamed)] = namedFingerprint(key, value)
			continue
		}
		name := "tool_input." + key
		if key == "command" {
			if text, ok := commandText(value); ok {
				prefix := CommandPrefix(text)
				encoded, _ := json.Marshal(prefix)
				kept[key] = encoded
				if prefix != text {
					omitted[name] = recordsFingerprint(value)
				}
				continue
			}
		}
		if recordsToolInputNames[key] && (recordsSafeString(value) || recordsSafeList(value)) {
			kept[key] = value
			continue
		}
		omitted[name] = recordsFingerprint(value)
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		omitted["tool_input"] = recordsFingerprint(raw)
		return nil, false
	}
	return encoded, true
}

func sortedRecordKeys(fields map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func CommandPrefix(text string) string {
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		text = text[:i]
	}
	if i := strings.IndexAny(text, "'\"`"); i >= 0 {
		text = text[:i]
	}
	if i := strings.Index(text, "<<"); i >= 0 {
		text = text[:i]
	}
	if len(text) > RecordsCommandMaxBytes {
		text = text[:RecordsCommandMaxBytes]
		for len(text) > 0 && !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	return text
}

func commandText(raw json.RawMessage) (string, bool) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text, true
	}
	var parts []string
	if json.Unmarshal(raw, &parts) == nil {
		return strings.Join(parts, " "), true
	}
	return "", false
}

func cutRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit])
}

func recordsSafeText(text string) bool {
	return len(text) <= RecordsNameMaxBytes && !strings.ContainsAny(text, "\n\r\v\f\u0085  ")
}

func recordsSafeKey(key string) bool {
	if key == "" || len(key) > RecordsKeyMaxBytes || !utf8.ValidString(key) {
		return false
	}
	for _, r := range key {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func recordsSafeString(raw json.RawMessage) bool {
	var text string
	return json.Unmarshal(raw, &text) == nil && recordsSafeText(text)
}

func recordsSafeList(raw json.RawMessage) bool {
	var list []string
	if json.Unmarshal(raw, &list) != nil || len(list) > RecordsListMax {
		return false
	}
	for _, text := range list {
		if !recordsSafeText(text) {
			return false
		}
	}
	return true
}

func recordsFingerprint(raw []byte) SpoolFingerprint {
	if len(raw) < RecordsHashMinBytes {
		return SpoolFingerprint{Bytes: len(raw)}
	}
	sum := sha256.Sum256(raw)
	return SpoolFingerprint{SHA256: hex.EncodeToString(sum[:]), Bytes: len(raw)}
}

func namedFingerprint(name string, raw []byte) SpoolFingerprint {
	value := recordsFingerprint(raw)
	nameFingerprint := recordsFingerprint([]byte(name))
	value.Name = &nameFingerprint
	return value
}

func spoolRemovalBlocked(homePath string) string {
	for _, rel := range []string{"observed", SpoolRelDir} {
		path := filepath.Join(homePath, filepath.FromSlash(rel))
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return ""
		}
		if err != nil {
			return fmt.Sprintf("%s cannot be checked (%v), so Compound removes nothing there", path, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Sprintf("%s is a link, so Compound removes nothing there", path)
		}
		if !info.IsDir() {
			return fmt.Sprintf("%s is not a folder, so Compound removes nothing there", path)
		}
	}
	return ""
}

func PruneStepRecords(homePath string, now time.Time, keepDays int) ([]string, error) {
	if keepDays <= 0 {
		return nil, nil
	}
	if reason := spoolRemovalBlocked(homePath); reason != "" {
		return nil, errors.New(reason)
	}
	dir := SpoolDir(homePath)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	today := now.UTC().Truncate(24 * time.Hour)
	cutoff := today.AddDate(0, 0, -keepDays).Format("2006-01-02")
	var removed []string
	var errs []error
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !spoolDayFile.MatchString(name) || strings.TrimSuffix(name, ".ndjson") >= cutoff {
			continue
		}
		path := filepath.Join(dir, name)
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		removed = append(removed, name)
	}
	return removed, errors.Join(errs...)
}

func initRecordsLine(stdout io.Writer, homePath string, created, missing bool) {
	if missing {
		return
	}
	setting, exists, err := LoadRecordsSetting(homePath)
	if err == nil && !exists && (created || !holdsStepRecords(homePath)) {
		setting = RecordsSetting{Mode: RecordsLight, KeepDays: RecordsDefaultKeepDays, ChangedAt: time.Now().UTC().Format(time.RFC3339)}
		if err = WriteRecordsSetting(homePath, setting); err != nil {
			fmt.Fprintf(stdout, "Records: could not save the light setting (%v); this home records in full. Retry: compound records light\n", err)
			return
		}
		exists = true
	}
	if err != nil {
		fmt.Fprintln(stdout, damagedRecordsLine(err))
		return
	}
	fmt.Fprintln(stdout, recordsSummaryLine(setting, exists))
}

func holdsStepRecords(homePath string) bool {
	entries, err := os.ReadDir(SpoolDir(homePath))
	return len(entries) > 0 || err != nil && !errors.Is(err, fs.ErrNotExist)
}

func damagedRecordsLine(err error) string {
	return fmt.Sprintf("Records: damaged setting: %v. Until it is repaired Compound records light and removes nothing. Repair: compound records light", err)
}

func recordsSummaryLine(setting RecordsSetting, exists bool) string {
	if setting.Mode == RecordsLight {
		return fmt.Sprintf("Records: light (no text of your documents; %s). See or change: compound records show", keepPhrase(setting.KeepDays))
	}
	return fmt.Sprintf("Records: full (each step's whole input, including text written to files; %s). To keep less: compound records light", keepPhrase(setting.KeepDays))
}

func keepPhrase(days int) string {
	if days <= 0 {
		return "step records are kept until you delete them"
	}
	return fmt.Sprintf("step records older than %d days are removed", days)
}

const RecordsUsage = "usage: compound records [show|light|full|steps] [--keep-days N] [--last N] [--json]  (one verb)\n" +
	"  show   what Compound keeps about each step of your assistant, where, and for how long\n" +
	"  light  keep names only: file paths, folder, tool, time, chat id, search pattern, web address,\n" +
	"         the beginning of each command up to the first quoted text; any other text only as a fingerprint\n" +
	"  full   keep each step's whole input, including the text written to files\n" +
	"  steps  print the newest recorded steps (default 20)\n" +
	"  --keep-days N  remove step records older than N days (0 keeps them; light default 30)"

type recordsFilesInfo struct {
	Dir    string `json:"dir"`
	Files  int    `json:"files"`
	Bytes  int64  `json:"bytes"`
	Oldest string `json:"oldest,omitempty"`
	Newest string `json:"newest,omitempty"`
}

func stepRecordFiles(homePath string) (recordsFilesInfo, []string) {
	info := recordsFilesInfo{Dir: SpoolDir(homePath)}
	entries, err := os.ReadDir(info.Dir)
	if err != nil {
		return info, nil
	}
	var names []string
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !spoolDayFile.MatchString(entry.Name()) {
			continue
		}
		names = append(names, entry.Name())
		if fi, err := entry.Info(); err == nil {
			info.Bytes += fi.Size()
		}
	}
	sort.Strings(names)
	info.Files = len(names)
	if len(names) > 0 {
		info.Oldest = strings.TrimSuffix(names[0], ".ndjson")
		info.Newest = strings.TrimSuffix(names[len(names)-1], ".ndjson")
	}
	return info, names
}

func RunRecordsCommand(args []string, stdout, stderr io.Writer) int {
	verb := ""
	keepDays, last := -1, 20
	jsonOut := false
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; arg {
		case "show", "light", "full", "steps":
			if verb != "" {
				fmt.Fprintf(stderr, "error: compound records takes one verb, got %s and %s\n%s\n", verb, arg, RecordsUsage)
				return 2
			}
			verb = arg
		case "--json":
			jsonOut = true
		case "--keep-days", "--last":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, RecordsUsage)
				return 2
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 0 || n > recordsKeepDaysMax || (arg == "--last" && n == 0) {
				fmt.Fprintln(stderr, RecordsUsage)
				return 2
			}
			if arg == "--keep-days" {
				keepDays = n
			} else {
				last = n
			}
		case "-h", "--help", "help":
			fmt.Fprintln(stdout, RecordsUsage)
			return 0
		default:
			fmt.Fprintln(stderr, RecordsUsage)
			return 2
		}
	}
	if verb == "" {
		verb = "show"
	}
	if keepDays >= 0 && verb != "light" && verb != "full" {
		fmt.Fprintln(stderr, "error: --keep-days goes with light or full")
		return 2
	}
	homePath, err := home.Resolve("")
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if _, err := home.LoadManifest(homePath); err != nil {
		fmt.Fprintf(stderr, "error: no Compound home at %s (run `compound init`): %v\n", homePath, err)
		return 1
	}
	switch verb {
	case "light", "full":
		return switchRecords(homePath, verb, keepDays, stdout, stderr)
	case "steps":
		return printSteps(homePath, last, jsonOut, stdout, stderr)
	}
	setting, exists, err := LoadRecordsSetting(homePath)
	files, _ := stepRecordFiles(homePath)
	removalOff := ""
	if exists && err == nil && setting.KeepDays > 0 {
		removalOff = spoolRemovalBlocked(homePath)
	}
	if jsonOut {
		damaged := ""
		if err != nil {
			damaged = err.Error()
		}
		encoded, _ := json.MarshalIndent(map[string]any{
			"mode": setting.Mode, "keep_days": setting.KeepDays, "setting_saved": exists, "damaged": damaged,
			"removal_off": removalOff, "setting_path": RecordsSettingPath(homePath), "step_records": files,
			"command_max_bytes": RecordsCommandMaxBytes,
		}, "", "  ")
		fmt.Fprintln(stdout, string(encoded))
		return 0
	}
	if err != nil {
		fmt.Fprintln(stdout, damagedRecordsLine(err))
	} else {
		fmt.Fprintln(stdout, recordsSummaryLine(setting, exists))
	}
	if setting.Mode == RecordsLight {
		fmt.Fprintln(stdout, "For each step Compound keeps: the tool name, the time, the chat id, the folder, file paths,")
		fmt.Fprintln(stdout, "a search pattern, a web address, and the beginning of each command up to the first quoted text")
		fmt.Fprintf(stdout, "(at most %d bytes of its first line). Any other text (what was written to a file, what it replaced,\n", RecordsCommandMaxBytes)
		fmt.Fprintln(stdout, "a message, a long or multi-line value) is kept only as its size, and as a fingerprint when it is 32 bytes or longer.")
	} else {
		fmt.Fprintln(stdout, "For each step Compound keeps the whole input, including the text written to files.")
	}
	if removalOff != "" {
		fmt.Fprintf(stdout, "Removal is off: %s.\n", removalOff)
	}
	fmt.Fprintf(stdout, "Step records: %s (%s, %d bytes", files.Dir, dayFiles(files.Files), files.Bytes)
	if files.Files > 0 {
		fmt.Fprintf(stdout, ", %s to %s", files.Oldest, files.Newest)
	}
	fmt.Fprintln(stdout, ")")
	fmt.Fprintln(stdout, "Compound's own small log of sessions (no document text) stays until you remove the home folder.")
	fmt.Fprintln(stdout, "Receipts, notes, decisions, lessons and rules are never removed by this setting.")
	fmt.Fprintln(stdout, "See the newest steps: compound records steps   Change: compound records light | compound records full [--keep-days N]")
	return 0
}

func switchRecords(homePath, mode string, keepDays int, stdout, stderr io.Writer) int {
	if err := home.RequireMutationCompatible(homePath); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if keepDays < 0 {
		keepDays = 0
		if mode == RecordsLight {
			keepDays = RecordsDefaultKeepDays
		}
	}
	setting := RecordsSetting{Mode: mode, KeepDays: keepDays, ChangedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := WriteRecordsSetting(homePath, setting); err != nil {
		fmt.Fprintln(stderr, "error: save the records setting:", err)
		return 1
	}
	fmt.Fprintln(stdout, recordsSummaryLine(setting, true))
	files, _ := stepRecordFiles(homePath)
	if files.Files > 0 {
		fmt.Fprintf(stdout, "Steps recorded before now were not rewritten: %s in %s (%s to %s).\n", dayFiles(files.Files), files.Dir, files.Oldest, files.Newest)
		if keepDays > 0 {
			fmt.Fprintf(stdout, "They are removed once they are older than %d days. To remove them now, delete the day files (YYYY-MM-DD.ndjson) in that folder.\n", keepDays)
		} else {
			fmt.Fprintln(stdout, "They stay until you delete them. To remove them, delete the day files (YYYY-MM-DD.ndjson) in that folder.")
		}
	}
	return 0
}

func dayFiles(n int) string {
	if n == 1 {
		return "1 day file"
	}
	return fmt.Sprintf("%d day files", n)
}

type stepView struct {
	Time    string            `json:"time"`
	Harness string            `json:"harness"`
	Session string            `json:"session_id,omitempty"`
	Tool    string            `json:"tool,omitempty"`
	Names   map[string]string `json:"names,omitempty"`
	Hidden  []string          `json:"fingerprinted,omitempty"`
}

func printSteps(homePath string, last int, jsonOut bool, stdout, stderr io.Writer) int {
	files, names := stepRecordFiles(homePath)
	var steps []stepView
	for i := len(names) - 1; i >= 0 && len(steps) < last; i-- {
		day, err := readStepDay(filepath.Join(files.Dir, names[i]))
		if err != nil {
			fmt.Fprintln(stderr, "warning:", err)
		}
		for j := len(day) - 1; j >= 0 && len(steps) < last; j-- {
			steps = append(steps, day[j])
		}
	}
	for i, j := 0, len(steps)-1; i < j; i, j = i+1, j-1 {
		steps[i], steps[j] = steps[j], steps[i]
	}
	if jsonOut {
		encoded, _ := json.MarshalIndent(steps, "", "  ")
		fmt.Fprintln(stdout, string(encoded))
		return 0
	}
	if len(steps) == 0 {
		fmt.Fprintf(stdout, "No steps recorded in %s.\n", files.Dir)
		return 0
	}
	for _, step := range steps {
		keys := make([]string, 0, len(step.Names))
		for key := range step.Names {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := []string{step.Time, step.Harness, step.Tool}
		for _, key := range keys {
			parts = append(parts, key+"="+step.Names[key])
		}
		if len(step.Hidden) > 0 {
			parts = append(parts, "fingerprint only: "+strings.Join(step.Hidden, ","))
		}
		fmt.Fprintln(stdout, strings.Join(parts, "  "))
	}
	return 0
}

func readStepDay(path string) ([]stepView, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var steps []stepView
	reader := bufio.NewReaderSize(file, 64<<10)
	for {
		raw, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(raw)) > 0 {
			var line SpoolLine
			if json.Unmarshal(raw, &line) == nil {
				steps = append(steps, viewStep(line))
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return steps, nil
			}
			return steps, err
		}
	}
}

func viewStep(line SpoolLine) stepView {
	step := stepView{Time: line.SpooledAt, Harness: line.Harness, Session: line.SessionID, Tool: line.ToolName, Names: map[string]string{}}
	var fields struct {
		ToolInput map[string]json.RawMessage `json:"tool_input"`
	}
	_ = json.Unmarshal(line.Input, &fields)
	for key, raw := range fields.ToolInput {
		if key != "command" && !recordsToolInputNames[key] {
			continue
		}
		var text string
		if json.Unmarshal(raw, &text) != nil {
			continue
		}
		if key == "command" {
			text = CommandPrefix(text)
		}
		if recordsSafeText(text) {
			step.Names[key] = cutRunes(text, 120)
		}
	}
	for key := range line.Omitted {
		name := strings.TrimPrefix(key, "tool_input.")
		if _, shown := step.Names[name]; shown {
			step.Names[name] += " [cut]"
			continue
		}
		step.Hidden = append(step.Hidden, name)
	}
	sort.Strings(step.Hidden)
	return step
}
