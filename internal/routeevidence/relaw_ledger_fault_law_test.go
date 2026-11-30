package routeevidence

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type relawLedgerFault struct {
	name       string
	concurrent bool
}

var relawLedgerFaults = []relawLedgerFault{
	{name: "write-error-first-chunk"},
	{name: "write-error-new-row"},
	{name: "short-write"},
	{name: "sync-error"},
	{name: "close-error"},
	{name: "concurrent-append", concurrent: true},
	{name: "concurrent-remove", concurrent: true},
}

func relawInstallLedgerFault(t *testing.T, fault relawLedgerFault, ledgerPath string, concurrentRow []byte) func() {
	t.Helper()
	origWrite, origSync, origClose, origBefore := writeRouteEvidenceFile, syncRouteEvidenceFile, closeRouteEvidenceFile, routeEvidenceBeforeLedgerReplace
	restore := func() {
		writeRouteEvidenceFile, syncRouteEvidenceFile, closeRouteEvidenceFile, routeEvidenceBeforeLedgerReplace = origWrite, origSync, origClose, origBefore
	}
	injected := errors.New("relaw injected fault")
	switch fault.name {
	case "write-error-first-chunk":
		writeRouteEvidenceFile = func(file *os.File, data []byte) (int, error) { return 0, injected }
	case "write-error-new-row":
		writeRouteEvidenceFile = func(file *os.File, data []byte) (int, error) {
			if strings.Contains(string(data), "relaw-fault-target") {
				return 0, injected
			}
			return file.Write(data)
		}
	case "short-write":
		writeRouteEvidenceFile = func(file *os.File, data []byte) (int, error) {
			n, err := file.Write(data[:len(data)/2])
			return n, err
		}
	case "sync-error":
		syncRouteEvidenceFile = func(file *os.File) error { return injected }
	case "close-error":
		closeRouteEvidenceFile = func(file *os.File) error {
			_ = file.Close()
			return injected
		}
	case "concurrent-append":
		routeEvidenceBeforeLedgerReplace = func() {
			f, err := os.OpenFile(ledgerPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
			if err != nil {
				return
			}
			_, _ = f.Write(concurrentRow)
			_ = f.Close()
		}
	case "concurrent-remove":
		routeEvidenceBeforeLedgerReplace = func() {
			if _, err := os.Stat(ledgerPath); err == nil {
				_ = os.Remove(ledgerPath)
				return
			}
			_ = os.WriteFile(ledgerPath, concurrentRow, 0o644)
		}
	}
	return restore
}

func relawReadOptional(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestLaw_RouteEvidenceLedger_FailedPublicationAtEveryCutChangesNothing(t *testing.T) {
	c := relawStart(t)
	for i := 0; i < c.iterations(len(relawLedgerFaults)*2); i++ {
		fault := relawLedgerFaults[i%len(relawLedgerFaults)]
		home := relawHome(t)
		ledger := filepath.Join(home, "ledger", executionRouteEvidenceLedger)
		for k := c.rng.IntN(3); k > 0; k-- {
			if _, err := RecordJoined(home, relawLedgerEvidence(t, fmt.Sprintf("req-prior-%d", k), c.pick("fixture-model-a", "fixture-model-b"))); err != nil {
				t.Fatal(err)
			}
		}
		concurrentEv, _, err := JoinTransition(relawLedgerEvidence(t, "req-concurrent", "fixture-model-a"))
		if err != nil {
			t.Fatal(err)
		}
		concurrentRow, _ := json.Marshal(concurrentEv)
		concurrentRow = append(concurrentRow, '\n')
		target := relawLedgerEvidence(t, "relaw-fault-target", c.pick("fixture-model-a", "fixture-model-b"))
		pre := relawLedgerPresent(ledger)
		preBytes := relawReadOptional(t, ledger)
		before := relawTreeDigest(t, home)

		restore := relawInstallLedgerFault(t, fault, ledger, concurrentRow)
		_, faultErr := RecordJoined(home, target)
		restore()
		if faultErr == nil {
			c.fatalf("case %d (%s): a faulted publication reported success", i, fault.name)
		}

		wantBytes := preBytes
		switch {
		case fault.name == "concurrent-append":
			wantBytes = append(append([]byte(nil), preBytes...), concurrentRow...)
		case fault.name == "concurrent-remove" && pre:
			wantBytes = nil
		case fault.name == "concurrent-remove":
			wantBytes = concurrentRow
		}
		got := relawReadOptional(t, ledger)
		if !bytes.Equal(got, wantBytes) {
			c.fatalf("case %d (%s): ledger after the failed publication\n got  %q\n want %q", i, fault.name, got, wantBytes)
		}
		entries, err := os.ReadDir(filepath.Dir(ledger))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.Name() != executionRouteEvidenceLedger {
				c.fatalf("case %d (%s): the failed publication left %s behind", i, fault.name, entry.Name())
			}
		}
		if !fault.concurrent {
			var diff []string
			for _, change := range relawTreeDiff(before, relawTreeDigest(t, home)) {
				if !strings.HasPrefix(change, "added ") || !strings.HasSuffix(change, "/") {
					diff = append(diff, change)
				}
			}
			if !relawOnlyLockChanged(diff) {
				c.fatalf("case %d (%s): the failed publication changed the home: %v", i, fault.name, diff)
			}
		}
		if _, found, err := LookupRequestID(home, "relaw-fault-target"); err != nil || found {
			c.fatalf("case %d (%s): the failed row is visible: found=%t err=%v", i, fault.name, found, err)
		}

		if _, err := RecordJoined(home, target); err != nil {
			c.fatalf("case %d (%s): retry after the fault: %v", i, fault.name, err)
		}
		after := relawReadOptional(t, ledger)
		if !bytes.HasPrefix(after, wantBytes) || bytes.Count(after[len(wantBytes):], []byte("\n")) != 1 {
			c.fatalf("case %d (%s): retry did not append exactly one row to the surviving ledger\n got %q", i, fault.name, after)
		}
		if _, found, err := LookupRequestID(home, "relaw-fault-target"); err != nil || !found {
			c.fatalf("case %d (%s): the retried row is not visible: found=%t err=%v", i, fault.name, found, err)
		}
	}
}

func relawLedgerPresent(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
