package policy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/eventstore"
	homepkg "compound/internal/home"
)

// seedCompressHome writes receipt events for today and renames each day's
// segment back in time, giving sealed segments 40..1 days old plus today.
func seedCompressHome(t *testing.T) (string, time.Time) {
	t.Helper()
	homePath := filepath.Join(t.TempDir(), ".compound")
	now := time.Now().UTC()
	if err := homepkg.Init(homePath, "local", now); err != nil {
		t.Fatal(err)
	}
	store, err := eventstore.Open(homePath)
	if err != nil {
		t.Fatal(err)
	}
	today := now.Format("2006-01-02")
	dir := filepath.Join(homePath, eventstore.SegmentsRelativeDir(), "receipt")
	for _, back := range []int{40, 35, 31, 10, 0} {
		day := now.AddDate(0, 0, -back).Format("2006-01-02")
		for i := 0; i < 5; i++ {
			id := fmt.Sprintf("rec_cmp_%d_%d", back, i)
			if _, err := store.PutJSON(id, map[string]any{"id": id, "schema_version": "compound.test.v0.1", "body": strings.Repeat("x", 300)}, ""); err != nil {
				t.Fatal(err)
			}
		}
		if day != today {
			if err := os.Rename(filepath.Join(dir, today+".jsonl"), filepath.Join(dir, day+".jsonl")); err != nil {
				t.Fatal(err)
			}
		}
	}
	return homePath, now
}

func TestRetentionCompressDryRunByDefaultThenReceiptedApply(t *testing.T) {
	homePath, _ := seedCompressHome(t)
	segDir := filepath.Join(homePath, eventstore.SegmentsRelativeDir(), "receipt")
	before, _ := os.ReadDir(segDir)

	var out, errOut bytes.Buffer
	if code := RetentionCLI([]string{"compress", "--class", "events-segments", "--home", homePath}, &out, &errOut); code != 0 {
		t.Fatalf("dry run exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "dry-run: true") || !strings.Contains(out.String(), "eligible: 3 sealed segments") {
		t.Fatalf("dry-run output:\n%s", out.String())
	}
	after, _ := os.ReadDir(segDir)
	if len(after) != len(before) {
		t.Fatal("dry run changed the segment directory")
	}
	if _, err := os.Stat(filepath.Join(homePath, ReceiptDirRel, CompressReceiptFile)); !os.IsNotExist(err) {
		t.Fatalf("dry run wrote a receipt: %v", err)
	}

	out.Reset()
	if code := RetentionCLI([]string{"compress", "--class", "events-segments", "--home", homePath, "--yes", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("apply exit %d: %s", code, errOut.String())
	}
	var report CompressReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("json: %v\n%s", err, out.String())
	}
	if report.Compaction.Compressed != 3 || report.Compaction.BytesAfter >= report.Compaction.BytesBefore {
		t.Fatalf("apply report = %+v", report.Compaction)
	}
	receipt, err := os.Open(report.ReceiptPath)
	if err != nil {
		t.Fatal(err)
	}
	defer receipt.Close()
	var intents, commits, summaries int
	scanner := bufio.NewScanner(receipt)
	for scanner.Scan() {
		var rec compressReceipt
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
		switch {
		case rec.Action == "run":
			summaries++
		case rec.Phase == "intent":
			intents++
		case rec.Phase == "committed":
			commits++
			if len(rec.SHA256) != 64 {
				t.Fatalf("committed receipt lacks content hash: %+v", rec)
			}
		}
	}
	if intents != 3 || commits != 3 || summaries != 1 {
		t.Fatalf("receipt intents=%d commits=%d summaries=%d", intents, commits, summaries)
	}
	store, err := eventstore.Open(homePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, back := range []int{40, 35, 31} {
		if _, err := store.Read(fmt.Sprintf("rec_cmp_%d_2", back)); err != nil {
			t.Fatalf("read from compressed day -%d: %v", back, err)
		}
	}
}

func TestRetentionCompressRefusesBelowFloorAndOtherClasses(t *testing.T) {
	homePath, _ := seedCompressHome(t)
	var out, errOut bytes.Buffer
	if code := RetentionCLI([]string{"compress", "--class", "events-segments", "--home", homePath, "--older-than", "7d", "--yes"}, &out, &errOut); code == 0 {
		t.Fatal("older-than below the class floor was accepted")
	}
	errOut.Reset()
	if code := RetentionCLI([]string{"compress", "--class", "context-packs", "--home", homePath, "--yes"}, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "no in-place compressor") {
		t.Fatalf("non-compressible class: code=%d stderr=%s", code, errOut.String())
	}
	entries, _ := os.ReadDir(filepath.Join(homePath, eventstore.SegmentsRelativeDir(), "receipt"))
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".gz") {
			t.Fatalf("refused run compressed %s", entry.Name())
		}
	}
}
