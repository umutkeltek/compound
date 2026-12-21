package projection

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUsageDistinguishesMissingExpiredAndZero(t *testing.T) {
	h := t.TempDir()
	path := filepath.Join(h, "observed", "inventory", "usage.json")
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	row := `{"provider":"demo","account":"primary","observed_at":"2026-06-01T00:00:00Z","state":"fresh","source":"billing","balance_usd":0,"tokens":123,"unpriced_tokens":123}`
	doc := `{"schema":"compound.usage.v1","observed_at":"2026-06-01T00:00:00Z","from":"2026-05-01T00:00:00Z","until":"2026-06-01T00:00:00Z","accounts":[%s]}`
	for _, tc := range []struct {
		row  string
		age  time.Duration
		want string
	}{
		{strings.Replace(row, `"tokens"`, `"remaining_pct":50,"resets_at":"`+now.Format(time.RFC3339)+`","tokens"`, 1), 0, "refresh required"},
		{row, 0, "$0.00 left"}, {row, time.Hour * 2, "stale"}, {strings.Replace(row, `"balance_usd":0`, `"balance_usd":null`, 1), 0, "unverified"},
		{strings.Replace(row, `"tokens"`, `"expires_at":"`+now.Format(time.RFC3339)+`","tokens"`, 1), 0, "ended"},
	} {
		writeProjectionTestFile(t, path, fmt.Sprintf(doc, tc.row))
		v, err := ReadUsageView(h, now.Add(tc.age))
		if err != nil || !strings.Contains(v.Text(), tc.want) || !strings.Contains(v.Text(), "123 unpriced") || (tc.want != "$0.00 left" && v.Accounts[0].Balance != nil) {
			t.Fatal(tc.want, v, err)
		}
	}
	writeProjectionTestFile(t, path, fmt.Sprintf(doc, row+","+row))
	if _, err := ReadUsageView(h, now); err == nil {
		t.Fatal("duplicate account")
	}
}

func TestScreenHistoryKeepsRepeatedImageAndMissingStates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.jsonl")
	rev := strings.Repeat("a", 40)
	row := `{"app":"demo","event":"filed","job":"screens","sha256":"` + strings.Repeat("b", 64) + `","nas":"a.png","flow":"save","state":"retry","revision":"` + rev + `"}`
	writeProjectionTestFile(t, path, row+"\n"+strings.Replace(row, rev, strings.Repeat("c", 40), 1)+"\n"+strings.Replace(row, rev, "", 1)+"\n")
	v, err := ReadScreens([]string{"--index", path, "--flow", "save"})
	if err != nil || len(v.Captures) != 3 || !strings.Contains(v.Text(), "unverified revision") {
		t.Fatal(v, err)
	}
	v, err = ReadScreens([]string{"--index", path, "--revision", rev, "--expect", "retry,saved"})
	if err != nil || len(v.Captures) != 1 || strings.Join(v.Missing, ",") != "saved" {
		t.Fatal(v, err)
	}
}

func TestScreenScopeAndReferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.jsonl")
	rev := strings.Repeat("a", 40)
	row := `{"event":"filed","job":"screens","sha256":"` + strings.Repeat("c", 64) + `","nas":"v.png","flow":"save","device":"phone","state":"retry","revision":"` + rev + `"}`
	writeProjectionTestFile(t, path, row+"\n"+strings.Replace(row, "phone", "tablet", 1)+"\n"+strings.Replace(row, "revision", "reference_revision", 1)+"\n")
	if _, err := ReadScreens([]string{"--index", path, "--expect", "retry"}); err == nil {
		t.Fatal("mixed devices")
	}
	v, err := ReadScreens([]string{"--index", path, "--reference", rev, "--expect", "retry"})
	if err != nil || len(v.Captures) != 1 || len(v.Missing) != 1 || !strings.Contains(v.Text(), "reference only") {
		t.Fatal(v, err)
	}
}
