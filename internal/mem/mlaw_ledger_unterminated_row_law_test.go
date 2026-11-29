package mem

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLaw_Mem_LedgerAppend_NeverDropsACompleteRowTheFoldReturned(t *testing.T) {
	c := mlawStart(t)
	for i := 0; i < c.iterations(40); i++ {
		rows := mlawLedgerRows(c)
		if len(rows) == 0 {
			rows = []Claim{{ID: "claim_" + c.hex(12)}}
		}
		if i == 0 {
			rows = []Claim{{ID: "claim_a"}, {ID: "claim_b"}}
		}
		s := &Store{home: t.TempDir()}
		path := filepath.Join(s.home, "ledger", "claims.jsonl")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir ledger: %v", err)
		}
		cut := string(mlawLedgerBytes(mlawLines(c, rows)))
		if err := os.WriteFile(path, []byte(cut[:len(cut)-1]), 0o644); err != nil {
			t.Fatalf("write ledger cut before the final newline: %v", err)
		}
		before, err := s.loadClaimsRaw()
		if err != nil || !mlawSameRows(c, before, rows) {
			c.fatalf("a ledger whose final row is complete JSON without its newline folded %s (err=%v); the cut is before the last byte of %q", mlawJSON(t, before), err, cut)
		}
		next := Claim{ID: "claim_" + c.hex(12)}
		if err := appendJSONL(path, &next); err != nil {
			c.fatalf("append after a complete final row without its newline: %v", err)
		}
		after, err := s.loadClaimsRaw()
		if err != nil || !mlawSameRows(c, after, append(rows, next)) {
			c.fatalf("the append dropped complete rows that the fold had returned: %d rows folded before the append, %s fold after it (err=%v); ledger before the append was %q", len(rows), mlawJSON(t, after), err, cut)
		}
		if data := string(mlawReadFileBytes(t, path)); data != mlawLedgerBytes(mlawLines(c, append(rows, next))) {
			c.fatalf("after the append the ledger is %q; a complete row keeps its place and only the terminator is healed", data)
		}
	}
}
