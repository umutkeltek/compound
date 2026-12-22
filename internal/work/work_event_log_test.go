package work

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func decodeWorkEventLogLineByLine(raw []byte, workID string) ([]Event, error) {
	var out []Event
	for number, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var event Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			return nil, fmt.Errorf("work event log malformed at line %d: %w", number+1, err)
		}
		if strings.TrimSpace(event.WorkID) == "" {
			return nil, fmt.Errorf("work event log malformed at line %d: work_id required", number+1)
		}
		if workID == "" || event.WorkID == workID {
			out = append(out, event)
		}
	}
	return out, nil
}

func workEventLogFixture(t *testing.T, events int) []byte {
	t.Helper()
	var log bytes.Buffer
	for i := range events {
		line, err := json.Marshal(Event{TS: fmt.Sprint(i), WorkID: fmt.Sprintf("work_%d", i%7), To: "ready", Note: strings.Repeat("é", i%90), Attached: []string{fmt.Sprint(i)}})
		if err != nil {
			t.Fatal(err)
		}
		log.Write(line)
		log.WriteString("\n")
		if i%11 == 0 {
			log.WriteString("  \n")
		}
	}
	return log.Bytes()
}

func TestWorkEventLogInPiecesReadsWhatALineByLineReaderReads(t *testing.T) {
	for _, events := range []int{0, 1, 3, 20000} {
		raw := workEventLogFixture(t, events)
		for _, workID := range []string{"", "work_3", "work_absent"} {
			want, wantErr := decodeWorkEventLogLineByLine(raw, workID)
			got, err := decodeAdmissionEvents(raw, workID)
			if wantErr != nil || err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("%d events for %q: %d events, err %v, want %d events, err %v", events, workID, len(got), err, len(want), wantErr)
			}
		}
	}
}

func TestWorkEventLogNamesTheFirstBrokenLineAcrossPieces(t *testing.T) {
	raw := workEventLogFixture(t, 20000)
	lines := bytes.SplitAfter(raw, []byte("\n"))
	for _, broken := range []string{"{\n", "[]\n", `{"ts":"1","work_id":" "}` + "\n"} {
		for _, at := range []int{0, 9000, len(lines) - 2} {
			damaged := bytes.Join(append(append(append([][]byte{}, lines[:at]...), []byte(broken)), append(lines[at:len(lines):len(lines)], []byte(broken))...), nil)
			_, want := decodeWorkEventLogLineByLine(damaged, "work_3")
			_, got := decodeAdmissionEvents(damaged, "work_3")
			if want == nil || got == nil || got.Error() != want.Error() {
				t.Fatalf("broken line %d: got %v, want %v", at+1, got, want)
			}
		}
	}
}

func TestWorkEventLogReadAgainStillChecksEveryChangedByte(t *testing.T) {
	raw := workEventLogFixture(t, 20000)
	var log verifiedWorkEventLog
	read := func(name string, raw []byte) {
		t.Helper()
		want, wantErr := decodeWorkEventLogLineByLine(raw, "work_3")
		got, err := log.eventsFor(raw, "work_3")
		if fmt.Sprint(err) != fmt.Sprint(wantErr) || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: %d events, err %v, want %d events, err %v", name, len(got), err, len(want), wantErr)
		}
		if verifyErr := log.verify(raw); fmt.Sprint(verifyErr) != fmt.Sprint(wantErr) {
			t.Fatalf("%s: verify says %v, want %v", name, verifyErr, wantErr)
		}
	}
	added := []byte(`{"ts":"new","work_id":"work_3","from":"","to":"done"}` + "\n")
	grown := append(bytes.Clone(raw), added...)
	read("first", raw)
	read("same", bytes.Clone(raw))
	read("grown", grown)
	read("broken tail", append(bytes.Clone(grown), "{\n"...))
	read("grown after a broken tail", append(bytes.Clone(grown), added...))
	damaged := bytes.Clone(raw)
	damaged[0] = '['
	read("old line damaged", damaged)
	edited := bytes.Replace(raw, []byte(`"to":"ready"`), []byte(`"to":"taken"`), 5)
	read("old line edited", edited)
	read("shorter", raw[:bytes.IndexByte(raw, '\n')+1])
	read("empty", nil)
	if _, err := log.eventsFor(raw[:len(raw)-1], "work_3"); err == nil || !strings.Contains(err.Error(), "incomplete trailing record") {
		t.Fatalf("torn tail: %v", err)
	}
}
