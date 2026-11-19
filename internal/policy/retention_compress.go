package policy

// `compound retention compress` — compress sealed event segments in place.
//
// It reuses the apply class table (the operator names a class with --class and
// the class's hard age floor applies), the dry-run-by-default contract
// (--yes mutates), and the write-ahead receipt journal shared by apply and
// empty-trash. Unlike apply it reclaims space without moving history out of
// the store: every compressed segment stays readable through the event store.
// The seal rule, lock discipline, verification and crash recovery are owned by
// internal/eventstore (segment_compact.go); this file only gates and receipts.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"compound/internal/eventstore"
	homepkg "compound/internal/home"
)

// compressibleClasses names the apply classes whose files have an in-place
// compressor. Only the event store can compress its own segments safely.
var compressibleClasses = map[string]bool{"events-segments": true}

// CompressReceiptFile is the receipt journal under ReceiptDirRel.
const CompressReceiptFile = "compress.jsonl"

type compressReceipt struct {
	TS              string `json:"ts"`
	Authority       string `json:"authority"`
	ClassID         string `json:"class_id"`
	Codec           string `json:"codec"`
	Family          string `json:"family,omitempty"`
	Segment         string `json:"segment,omitempty"`
	Action          string `json:"action"`
	Phase           string `json:"phase"`
	PlainBytes      int64  `json:"plain_bytes,omitempty"`
	CompressedBytes int64  `json:"compressed_bytes,omitempty"`
	SHA256          string `json:"sha256,omitempty"`
	Reason          string `json:"reason,omitempty"`
	// Run-summary fields (action "run").
	Compressed  int   `json:"compressed,omitempty"`
	BytesBefore int64 `json:"bytes_before,omitempty"`
	BytesAfter  int64 `json:"bytes_after,omitempty"`
}

// CompressReport is the CLI-facing result of one compress run.
type CompressReport struct {
	ClassID     string                             `json:"class_id"`
	ReceiptPath string                             `json:"receipt_path,omitempty"`
	Note        string                             `json:"note"`
	Compaction  eventstore.SegmentCompactionReport `json:"compaction"`
}

// RunCompress gates, runs and receipts one compaction. DryRun writes nothing.
func RunCompress(homePath, classID string, olderThan time.Duration, dryRun bool, now time.Time) (CompressReport, error) {
	class, ok := ApplyClassByID(classID)
	if !ok {
		return CompressReport{}, &UnknownApplyClassError{ClassID: classID}
	}
	if !compressibleClasses[class.ID] {
		return CompressReport{}, fmt.Errorf("class %q has no in-place compressor (compressible: events-segments)", class.ID)
	}
	if olderThan < class.AgeFloor {
		return CompressReport{}, fmt.Errorf("--older-than %s below age floor of class %q (%s); refusing", olderThan, class.ID, class.AgeFloor)
	}
	store, err := eventstore.Open(homePath)
	if err != nil {
		return CompressReport{}, err
	}
	report := CompressReport{ClassID: class.ID}
	opts := eventstore.SegmentCompactionOptions{OlderThan: olderThan, Now: now, DryRun: dryRun}
	var journal *receiptJournal
	if !dryRun {
		receiptPath := filepath.Join(homePath, ReceiptDirRel, CompressReceiptFile)
		if err := os.MkdirAll(filepath.Dir(receiptPath), 0o755); err != nil {
			return report, fmt.Errorf("mkdir %s: %w", filepath.Dir(receiptPath), err)
		}
		journal, err = openReceiptJournal(receiptPath)
		if err != nil {
			return report, fmt.Errorf("open receipt %s: %w", receiptPath, err)
		}
		defer journal.Close()
		report.ReceiptPath = receiptPath
		opts.Journal = func(step eventstore.SegmentCompactionStep) error {
			return writeCompressReceipt(journal, compressReceipt{
				TS: time.Now().UTC().Format(time.RFC3339Nano), Authority: ApplyAuthorityRef,
				ClassID: class.ID, Codec: eventstore.SegmentCompactionCodec,
				Family: step.Family, Segment: step.Segment, Action: step.Action, Phase: step.Phase,
				PlainBytes: step.PlainBytes, CompressedBytes: step.CompressedBytes, SHA256: step.SHA256, Reason: step.Reason,
			})
		}
	}
	compaction, runErr := store.CompactSegments(opts)
	report.Compaction = compaction
	if journal != nil {
		phase := "committed"
		reason := ""
		if runErr != nil {
			phase, reason = "failed", runErr.Error()
		}
		summaryErr := writeCompressReceipt(journal, compressReceipt{
			TS: time.Now().UTC().Format(time.RFC3339Nano), Authority: ApplyAuthorityRef,
			ClassID: class.ID, Codec: eventstore.SegmentCompactionCodec, Action: "run", Phase: phase, Reason: reason,
			Compressed: compaction.Compressed, BytesBefore: compaction.BytesBefore, BytesAfter: compaction.BytesAfter,
		})
		if runErr == nil && summaryErr != nil {
			runErr = fmt.Errorf("run summary receipt: %w", summaryErr)
		}
	}
	switch {
	case runErr != nil:
		report.Note = "stopped: " + runErr.Error()
	case dryRun:
		report.Note = fmt.Sprintf("dry run: %d segments would compress (%s -> %s); rerun with --yes to apply",
			compaction.Eligible, humanBytes(compaction.BytesBefore), humanBytes(compaction.BytesAfter))
	default:
		report.Note = fmt.Sprintf("compressed %d segments (%s -> %s, saved %s)",
			compaction.Compressed, humanBytes(compaction.BytesBefore), humanBytes(compaction.BytesAfter), humanBytes(compaction.BytesBefore-compaction.BytesAfter))
	}
	return report, runErr
}

func writeCompressReceipt(journal *receiptJournal, rec compressReceipt) error {
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return journal.writeLine(line)
}

// retentionCompressBody: DRY-RUN IS THE DEFAULT; only --yes compresses.
func retentionCompressBody(stdout, stderr io.Writer, args []string, yes, asJSON bool) int {
	classIDs := valuesFlagLocal(args, "--class")
	if len(classIDs) != 1 {
		fmt.Fprintln(stderr, "retention compress: exactly one --class required (compressible: events-segments)")
		return 1
	}
	class, ok := ApplyClassByID(classIDs[0])
	if !ok {
		fmt.Fprintf(stderr, "retention compress: %v\n", &UnknownApplyClassError{ClassID: classIDs[0]})
		return 1
	}
	homePath, err := homepkg.Resolve(valueFlagLocal(args, "--home"))
	if err != nil {
		fmt.Fprintf(stderr, "retention compress: resolve COMPOUND_HOME: %v\n", err)
		return 1
	}
	if err := homepkg.RequireMutationCompatible(homePath); err != nil {
		fmt.Fprintf(stderr, "retention compress: refusing to mutate %s: %v\n", homePath, err)
		return 1
	}
	olderThan := class.DefaultOlderThan
	if raw := strings.TrimSpace(valueFlagLocal(args, "--older-than")); raw != "" {
		parsed, parseErr := ParseApplyDuration(raw)
		if parseErr != nil {
			fmt.Fprintf(stderr, "retention compress: --older-than: %v\n", parseErr)
			return 1
		}
		olderThan = parsed
	}
	report, runErr := RunCompress(homePath, class.ID, olderThan, !yes, time.Now().UTC())
	if asJSON {
		if code := writeRetentionJSON(stdout, report); code != 0 {
			return code
		}
	} else {
		writeCompressText(stdout, homePath, report)
	}
	if runErr != nil {
		fmt.Fprintf(stderr, "retention compress: %v\n", runErr)
		return 1
	}
	return 0
}

func writeCompressText(w io.Writer, homePath string, report CompressReport) {
	c := report.Compaction
	fmt.Fprintln(w, "# retention compress")
	fmt.Fprintf(w, "- home: %s\n", homePath)
	fmt.Fprintf(w, "- class: %s (codec %s)\n", report.ClassID, c.Codec)
	fmt.Fprintf(w, "- older-than: %s (segments from days before %s)\n", c.OlderThan, c.CutoffDay)
	fmt.Fprintf(w, "- dry-run: %v\n", c.DryRun)
	fmt.Fprintf(w, "- eligible: %d sealed segments across %d families\n", c.Eligible, c.Families)
	fmt.Fprintf(w, "- bytes before: %s (%d)\n", humanBytes(c.BytesBefore), c.BytesBefore)
	fmt.Fprintf(w, "- bytes after: %s (%d)\n", humanBytes(c.BytesAfter), c.BytesAfter)
	if !c.DryRun {
		fmt.Fprintf(w, "- compressed: %d\n", c.Compressed)
	}
	fmt.Fprintf(w, "- already compressed: %d (%s)\n", c.AlreadyCompressed, humanBytes(c.AlreadyCompressedBytes))
	fmt.Fprintf(w, "- kept plain: %d open (newest per family), %d recent\n", c.SkippedOpen, c.SkippedRecent)
	if c.Recovered > 0 || hasRecoveryStep(c.Steps) {
		fmt.Fprintf(w, "- interrupted-run recovery: %d resolved\n", c.Recovered)
	}
	if report.ReceiptPath != "" {
		fmt.Fprintf(w, "- receipt: %s\n", report.ReceiptPath)
	}
	const shown = 20
	for i, step := range c.Steps {
		if i == shown {
			fmt.Fprintf(w, "  ... %d more steps (use --json for all)\n", len(c.Steps)-shown)
			break
		}
		fmt.Fprintf(w, "  %d. %-20s %-9s %10s -> %-10s %s\n", i+1, step.Action, step.Phase, humanBytes(step.PlainBytes), humanBytes(step.CompressedBytes), step.Segment)
	}
	fmt.Fprintf(w, "- note: %s\n", report.Note)
}

func hasRecoveryStep(steps []eventstore.SegmentCompactionStep) bool {
	for _, step := range steps {
		if step.Action != eventstore.SegmentCompactionActionCompress {
			return true
		}
	}
	return false
}
