//go:build darwin

package schedule

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseLaunchctlPrintIgnoresNestedFields(t *testing.T) {
	text := "gui/501/com.example.job = {\n\tactive count = 0\n\tstate = not running\n\n\tprogram = /bin/sh\n\tinherited environment = {\n\t\tstate = nested\n\t}\n\truns = 10\n\tlast exit code = 78: EX_CONFIG\n\tspawn type = daemon (3)\n\tevent triggers = {\n\t\tx = {\n\t\t\tstate = active\n\t\t}\n\t}\n}\n"
	p := parseLaunchctlPrint(text)
	if p.State != "not running" || p.LastExit != "78: EX_CONFIG" {
		t.Fatalf("got %+v", p)
	}
}

func TestLaunchdFailureDetail(t *testing.T) {
	cases := []struct {
		name string
		in   launchdProcessState
		fail bool
	}{
		{"last run succeeded", launchdProcessState{State: "not running", LastExit: "0"}, false},
		{"never ran", launchdProcessState{State: "not running", LastExit: "(never exited)"}, false},
		{"running after an earlier crash proves nothing", launchdProcessState{State: "running", LastExit: "1"}, false},
		{"not loaded has no exit", launchdProcessState{}, false},
		{"plain failure", launchdProcessState{State: "not running", LastExit: "1"}, true},
		{"named failure", launchdProcessState{State: "spawn scheduled", LastExit: "78: EX_CONFIG"}, true},
		{"killed by signal", launchdProcessState{State: "not running", LastExit: "-9"}, true},
	}
	for _, c := range cases {
		if got := launchdFailureDetail(c.in) != ""; got != c.fail {
			t.Errorf("%s: failing=%v, want %v", c.name, got, c.fail)
		}
	}
}

func TestLaunchdLogFolderIssue(t *testing.T) {
	present := func(p string) bool { return p == "/logs/present" }
	e := ScheduleEntry{StdOutPath: "/logs/present/out.log", StdErrPath: "/logs/gone/err.log"}
	issue := launchdLogFolderIssue(e, present)
	if issue == nil || issue.Code != issueLogFolderMissing || !strings.Contains(issue.Detail, "/logs/gone") {
		t.Fatalf("got %+v", issue)
	}
	if got := launchdLogFolderIssue(ScheduleEntry{StdOutPath: "/logs/present/out.log"}, present); got != nil {
		t.Fatalf("present folder reported: %+v", got)
	}
	if got := launchdLogFolderIssue(ScheduleEntry{}, present); got != nil {
		t.Fatalf("job without logs reported: %+v", got)
	}
}

func TestHermesEntriesFromJSON(t *testing.T) {
	raw := []byte(`{"jobs":[
	 {"id":"a1","name":"healthy","enabled":true,"last_status":"ok","script":"a.sh"},
	 {"id":"b2","name":"broken","enabled":true,"last_status":"error","failure_streak":4,"last_error":"Script timed out\nsecond line"},
	 {"id":"c3","name":"paused","enabled":false,"last_status":"error"},
	 {"id":"d4","name":"undelivered","last_status":"delivery_failed","last_delivery_error":"flood control"}
	]}`)
	got, err := hermesEntriesFromJSON(raw, "/h/cron/jobs.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("got %d entries", len(got))
	}
	if len(got[0].ProgramArgs) != 1 || got[0].ProgramArgs[0] != "/h/scripts/a.sh" {
		t.Errorf("script must resolve under the Hermes scripts folder: %+v", got[0].ProgramArgs)
	}
	if len(got[0].Issues) != 0 || got[0].Disabled {
		t.Errorf("healthy job: %+v", got[0])
	}
	if len(got[1].Issues) != 1 || !strings.Contains(got[1].Issues[0].Detail, "4 in a row: Script timed out") || strings.Contains(got[1].Issues[0].Detail, "second line") {
		t.Errorf("broken job: %+v", got[1].Issues)
	}
	if !got[2].Disabled || len(got[2].Issues) != 0 {
		t.Errorf("paused job must not count as failing: %+v", got[2])
	}
	if got[3].Disabled || len(got[3].Issues) != 1 || !strings.Contains(got[3].Issues[0].Detail, "flood control") {
		t.Errorf("job without an enabled field defaults on: %+v", got[3])
	}
	if _, err := hermesEntriesFromJSON([]byte(`{`), "/jobs.json"); err == nil {
		t.Error("broken file must be an error, not an empty projection")
	}
}

const btmFixture = `========================
 Records for UID -2 : FFFFEEEE
========================
 #1:
                 Name: OtherUser
                 Type: app (0x2)
          Disposition: [enabled, allowed, notified] (0xb)
                  URL: file:///Applications/OtherUser.app/
========================
 Records for UID 501 : AAAA
========================
 #1:
                 Name: Present App
                 Type: app (0x2)
          Disposition: [enabled, allowed, notified] (0xb)
                  URL: file:///Applications/Present%20App.app/
 #2:
                 Name: Removed App
                 Type: app (0x2)
          Disposition: [enabled, allowed, notified] (0xb)
                  URL: file:///Users/someone/.Trash/Removed%20App.app/
 #3:
                 Name: Switched Off
                 Type: app (0x2)
          Disposition: [disabled, allowed, notified] (0xa)
                  URL: file:///Applications/Off.app/
 #4:
                 Name: bash
                 Type: legacy agent (0x8)
          Disposition: [enabled, allowed, notified] (0xb)
                  URL: (null)
`

func TestLoginItemEntriesFromBTM(t *testing.T) {
	exists := func(p string) bool { return p == "/Applications/Present App.app" }
	got := loginItemEntriesFromBTM(btmFixture, 501, exists)
	if len(got) != 2 {
		t.Fatalf("want only this user's enabled apps, got %+v", got)
	}
	if got[0].Label != "Present App" || len(got[0].Issues) != 0 || got[0].Path != "/Applications/Present App.app" {
		t.Errorf("present item: %+v", got[0])
	}
	if got[1].Label != "Removed App" || len(got[1].Issues) != 1 || got[1].Issues[0].Code != issueTargetMissing {
		t.Errorf("removed item: %+v", got[1])
	}
}

func TestDockerEntriesFromPS(t *testing.T) {
	raw := []byte(`{"Names":"open","State":"running","Ports":"0.0.0.0:5432->5432/tcp, [::]:5432->5432/tcp","Image":"pg"}
{"Names":"local","State":"running","Ports":"127.0.0.1:9000->9000/tcp","Image":"app"}
{"Names":"stopped","State":"exited","Ports":"","Image":"old"}
`)
	got, err := dockerEntriesFromPS(raw)
	if err != nil || len(got) != 3 {
		t.Fatalf("got %+v err %v", got, err)
	}
	if len(got[0].Issues) != 1 || got[0].Issues[0].Code != issueNetworkExposed {
		t.Errorf("exposed container: %+v", got[0])
	}
	if len(got[1].Issues) != 0 || got[1].Disabled {
		t.Errorf("loopback container: %+v", got[1])
	}
	if !got[2].Disabled {
		t.Errorf("stopped container must not be active: %+v", got[2])
	}
}

func TestRosterFindings(t *testing.T) {
	roster := &backgroundRoster{Schema: backgroundRosterSchema, Items: []backgroundRosterItem{
		{Source: "user", Label: "owned", Owner: "a", Expected: "on"},
		{Source: "user", Label: "gone", Owner: "a", Expected: "on"},
		{Source: "user", Label: "rare-loaded", Owner: "a", Expected: "on-demand"},
		{Source: "user", Label: "rare-running", Owner: "a", Expected: "on-demand"},
		{Source: "hermes", Label: "retired", Owner: "a", Expected: "off"},
		{Source: "docker", Label: "dev-db", Owner: "a", Expected: "any"},
		{Source: "docker", Label: "dev-db-stopped", Owner: "a", Expected: "any"},
	}}
	loaded := func(process string) *ScheduleRuntimeState {
		return &ScheduleRuntimeState{EffectiveEnablement: "enabled", LoadedState: "loaded", ProcessState: process}
	}
	entries := []ScheduleEntry{
		{Source: scheduleSourceUser, Label: "owned", Runtime: loaded("running")},
		{Source: scheduleSourceUser, Label: "rare-loaded", Runtime: loaded("not running")},
		{Source: scheduleSourceUser, Label: "rare-running", Runtime: loaded("running")},
		{Source: scheduleSourceUser, Label: "stranger", Runtime: loaded("running")},
		{Source: scheduleSourceUser, Label: "stranger-off", Runtime: &ScheduleRuntimeState{EffectiveEnablement: "disabled", LoadedState: "absent"}},
		{Source: scheduleSourceHermes, Label: "retired"},
		{Source: scheduleSourceDocker, Label: "dev-db"},
		{Source: scheduleSourceDocker, Label: "dev-db-stopped", Disabled: true},
	}
	codes := map[string]string{}
	for _, f := range rosterFindings(entries, roster, nil) {
		codes[f.Label] = f.Code
	}
	want := map[string]string{"gone": issueMissing, "rare-running": issueUnexpectedActive, "stranger": issueUnknown, "retired": issueUnexpectedActive}
	if len(codes) != len(want) {
		t.Fatalf("got %v, want %v", codes, want)
	}
	for k, v := range want {
		if codes[k] != v {
			t.Errorf("%s: got %q, want %q", k, codes[k], v)
		}
	}
	if got := rosterFindings(entries, nil, nil); got != nil {
		t.Errorf("no roster must mean no roster findings: %+v", got)
	}
	for _, f := range rosterFindings(entries, roster, map[string]bool{"user": true}) {
		if f.Code == issueMissing {
			t.Errorf("a source not read cannot report missing: %+v", f)
		}
	}
}

func TestPlainAllNeverAsksForTheAdminPassword(t *testing.T) {
	for _, filter := range []string{"all", ""} {
		if scheduleSourceWanted(filter, scheduleSourceLoginItem) {
			t.Errorf("filter %q reads login items, which shows a password dialog", filter)
		}
		for _, s := range []scheduleSource{scheduleSourceUser, scheduleSourceSystem, scheduleSourceCrontab, scheduleSourceHermes, scheduleSourceDocker} {
			if !scheduleSourceWanted(filter, s) {
				t.Errorf("filter %q dropped source %q", filter, s)
			}
		}
	}
	if !scheduleSourceWanted("login-item", scheduleSourceLoginItem) || !scheduleSourceWanted(scheduleSourcesWithLoginItems, scheduleSourceLoginItem) {
		t.Error("an explicit request must read login items")
	}
	if err := validateScheduleSource(scheduleSourcesWithLoginItems); err == nil {
		t.Error("the doctor's internal filter must not be accepted by --source")
	}
}

func TestUnreadSources(t *testing.T) {
	failed := fmt.Errorf("wrapped: %w", sourceReadError{scheduleSourceHermes, errors.New("broken file")})
	got := unreadSources([]error{failed, errors.New("no source named")}, true)
	if !got["hermes"] || len(got) != 1 {
		t.Errorf("read failure: %v", got)
	}
	if got := unreadSources(nil, false); !got["login-item"] || len(got) != 1 {
		t.Errorf("login items not asked for: %v", got)
	}
	if got := unreadSources(nil, true); len(got) != 0 {
		t.Errorf("login items asked for and read: %v", got)
	}
}

func TestLoadBackgroundRoster(t *testing.T) {
	dir := t.TempDir()
	if r, err := loadBackgroundRoster(filepath.Join(dir, "absent.json")); r != nil || err != nil {
		t.Fatalf("absent roster: %+v %v", r, err)
	}
	write := func(body string) string {
		p := filepath.Join(dir, "r.json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := loadBackgroundRoster(write(`{"schema":"other","items":[]}`)); err == nil {
		t.Error("wrong schema must fail")
	}
	if _, err := loadBackgroundRoster(write(`{"schema":"` + backgroundRosterSchema + `","items":[{"source":"user","label":"x","expected":"maybe"}]}`)); err == nil {
		t.Error("unknown expected state must fail")
	}
	r, err := loadBackgroundRoster(write(`{"schema":"` + backgroundRosterSchema + `","items":[{"source":"user","label":"x","owner":"o","purpose":"p","expected":"on"}]}`))
	if err != nil || r == nil || len(r.Items) != 1 {
		t.Fatalf("valid roster: %+v %v", r, err)
	}
}

func TestProgramExists(t *testing.T) {
	if err := programExists("sh"); err != nil {
		t.Errorf("bare sh: %v", err)
	}
	if err := programExists("no-such-command-here"); err == nil {
		t.Error("unknown bare command must fail")
	}
	if err := programExists(filepath.Join(t.TempDir(), "gone")); err == nil {
		t.Error("missing path must fail")
	}
}

func TestFindingLocation(t *testing.T) {
	if got := findingLocation(scheduleDoctorFinding{Source: scheduleSourceHermes, Label: "job", Path: "/jobs.json#1"}); got != "hermes:job" {
		t.Errorf("hermes: %q", got)
	}
	if got := findingLocation(scheduleDoctorFinding{Source: scheduleSourceUser, Label: "l", Path: "/p.plist"}); got != "user:/p.plist" {
		t.Errorf("launchd: %q", got)
	}
}

func TestApplyNormalExits(t *testing.T) {
	roster := &backgroundRoster{Schema: backgroundRosterSchema, Items: []backgroundRosterItem{
		{Source: "user", Label: "listed", Expected: "on", OkExits: []int{0, 1}},
		{Source: "user", Label: "unlisted", Expected: "on"},
	}}
	entry := func(label, lastExit string) ScheduleEntry {
		p := launchdProcessState{State: "not running", LastExit: lastExit}
		e := ScheduleEntry{Label: label, Source: scheduleSourceUser, Runtime: &ScheduleRuntimeState{LastExit: lastExit}}
		if d := launchdFailureDetail(p); d != "" {
			e.Issues = []scheduleIssue{{Code: issueFailing, Detail: d}}
		}
		return e
	}
	cases := []struct {
		name  string
		entry ScheduleEntry
		want  string
	}{
		{"listed normal exit is not failing", entry("listed", "1"), issueNormalExit},
		{"listed job with another exit still fails", entry("listed", "3"), issueFailing},
		{"listed job killed by a signal still fails", entry("listed", "-9"), issueFailing},
		{"named exit code matches by number", entry("listed", "1: Operation not permitted"), issueNormalExit},
		{"job without a list fails on exit 1", entry("unlisted", "1"), issueFailing},
		{"job without a list fails on exit 2", entry("unlisted", "2"), issueFailing},
		{"job not in the roster fails", entry("other", "1"), issueFailing},
	}
	for _, c := range cases {
		entries := []ScheduleEntry{c.entry}
		applyNormalExits(entries, roster)
		if len(entries[0].Issues) != 1 || entries[0].Issues[0].Code != c.want {
			t.Errorf("%s: got %+v, want %s", c.name, entries[0].Issues, c.want)
		}
		if scheduleProblemCodes[issueNormalExit] {
			t.Errorf("normal-exit must not count as a problem")
		}
	}
	hermes := []ScheduleEntry{{Label: "listed", Source: scheduleSourceUser, Issues: []scheduleIssue{{Code: issueFailing, Detail: "last status error"}}}}
	applyNormalExits(hermes, roster)
	if hermes[0].Issues[0].Code != issueFailing {
		t.Errorf("an entry with no exit code must stay failing: %+v", hermes[0].Issues)
	}
	unchanged := []ScheduleEntry{entry("listed", "1")}
	applyNormalExits(unchanged, nil)
	if unchanged[0].Issues[0].Code != issueFailing {
		t.Errorf("no roster must keep today's behaviour: %+v", unchanged[0].Issues)
	}
}

func TestLoadBackgroundRosterOkExits(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, "roster.json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	r, err := loadBackgroundRoster(write(`{"schema":"` + backgroundRosterSchema + `","items":[{"source":"user","label":"x","expected":"on","ok_exits":[0,2]}]}`))
	if err != nil || len(r.Items) != 1 || len(r.Items[0].OkExits) != 2 || r.Items[0].OkExits[1] != 2 {
		t.Fatalf("ok_exits not read: %+v %v", r, err)
	}
	if _, err := loadBackgroundRoster(write(`{"schema":"` + backgroundRosterSchema + `","items":[{"source":"user","label":"x","expected":"on","ok_exits":[-9]}]}`)); err == nil {
		t.Fatal("a negative ok_exits code must be refused")
	}
}

func readLaunchctlFixture(t *testing.T, name string) launchdProcessState {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return parseLaunchctlPrint(string(raw))
}

func TestLaunchctlPrintFixtures(t *testing.T) {
	cases := []struct {
		file        string
		state       string
		lastExit    string
		lastSignal  string
		wantFailing bool
		wantNever   bool
	}{
		{"launchctl-print-signal-running.txt", "running", "", "Terminated: 15", false, false},
		{"launchctl-print-signal-stopped.txt", "not running", "", "Terminated: 15", true, false},
		{"launchctl-print-never-ran.txt", "not running", "(never exited)", "", false, true},
	}
	for _, c := range cases {
		p := readLaunchctlFixture(t, c.file)
		if p.State != c.state || p.LastExit != c.lastExit || p.LastSignal != c.lastSignal {
			t.Errorf("%s: parsed %+v", c.file, p)
		}
		if got := launchdFailureDetail(p) != ""; got != c.wantFailing {
			t.Errorf("%s: failing = %v, want %v (%q)", c.file, got, c.wantFailing, launchdFailureDetail(p))
		}
		if got := launchdNeverRanDetail(p) != ""; got != c.wantNever {
			t.Errorf("%s: never-ran = %v, want %v", c.file, got, c.wantNever)
		}
	}
}

func fixtureEntry(t *testing.T, file, label string) ScheduleEntry {
	t.Helper()
	p := readLaunchctlFixture(t, file)
	e := ScheduleEntry{Label: label, Source: scheduleSourceUser, Runtime: &ScheduleRuntimeState{ProcessState: p.State, LastExit: p.LastExit, LastSignal: p.LastSignal}}
	if d := launchdFailureDetail(p); d != "" {
		e.Issues = append(e.Issues, scheduleIssue{Code: issueFailing, Detail: d})
	}
	if d := launchdNeverRanDetail(p); d != "" {
		e.Issues = append(e.Issues, scheduleIssue{Code: issueNeverRan, Detail: d})
	}
	return e
}

func TestNeverRanIsAProblemOnlyForJobsThatStartOnLoad(t *testing.T) {
	p := readLaunchctlFixture(t, "launchctl-print-never-ran.txt")
	cases := []struct {
		plist, want string
		problem     bool
	}{
		{"plist-runatload-keepalive.plist", issueNeverRan, true},
		{"plist-calendar.plist", issueWaitingFirstRun, false},
		{"plist-interval.plist", issueWaitingFirstRun, false},
	}
	for _, c := range cases {
		e, err := readPlistEntry(filepath.Join("testdata", c.plist))
		if err != nil {
			t.Fatal(err)
		}
		issue := launchdNeverRanIssue(e, p)
		if issue == nil || issue.Code != c.want {
			t.Errorf("%s: got %+v, want %s", c.plist, issue, c.want)
			continue
		}
		if scheduleProblemCodes[issue.Code] != c.problem {
			t.Errorf("%s: problem = %v, want %v", c.plist, scheduleProblemCodes[issue.Code], c.problem)
		}
		if ran := launchdNeverRanIssue(e, readLaunchctlFixture(t, "launchctl-print-signal-stopped.txt")); ran != nil {
			t.Errorf("%s: a job that has run must not read as never run: %+v", c.plist, ran)
		}
	}
	onlyLoad := ScheduleEntry{RunAtLoad: true}
	if issue := launchdNeverRanIssue(onlyLoad, p); issue == nil || issue.Code != issueNeverRan {
		t.Errorf("RunAtLoad alone must count: %+v", issue)
	}
	onlyAlive := ScheduleEntry{KeepAlive: true}
	if issue := launchdNeverRanIssue(onlyAlive, p); issue == nil || issue.Code != issueNeverRan {
		t.Errorf("KeepAlive alone must count: %+v", issue)
	}
}

func TestSignalIsNeverANormalExit(t *testing.T) {
	roster := &backgroundRoster{Schema: backgroundRosterSchema, Items: []backgroundRosterItem{
		{Source: "user", Label: "killed", Expected: "on", OkExits: []int{0, 15}},
	}}
	entries := []ScheduleEntry{fixtureEntry(t, "launchctl-print-signal-stopped.txt", "killed")}
	applyNormalExits(entries, roster)
	if len(entries[0].Issues) != 1 || entries[0].Issues[0].Code != issueFailing {
		t.Fatalf("a job ended by a signal must stay failing even when its number is listed: %+v", entries[0].Issues)
	}
	if !strings.Contains(entries[0].Issues[0].Detail, "Terminated: 15") {
		t.Errorf("detail should name the signal: %q", entries[0].Issues[0].Detail)
	}
}

func TestNeverRanDependsOnRoster(t *testing.T) {
	roster := &backgroundRoster{Schema: backgroundRosterSchema, Items: []backgroundRosterItem{
		{Source: "user", Label: "daily", Expected: "on", OkExits: []int{0}},
		{Source: "user", Label: "manual", Expected: "on-demand"},
		{Source: "user", Label: "whatever", Expected: "any"},
	}}
	cases := []struct {
		label, want string
		problem     bool
	}{
		{"daily", issueNeverRan, true},
		{"manual", issueOnDemandNotRun, false},
		{"whatever", issueOnDemandNotRun, false},
		{"unrostered", issueNeverRan, true},
	}
	for _, c := range cases {
		entries := []ScheduleEntry{fixtureEntry(t, "launchctl-print-never-ran.txt", c.label)}
		applyNormalExits(entries, roster)
		if len(entries[0].Issues) != 1 || entries[0].Issues[0].Code != c.want {
			t.Errorf("%s: got %+v, want %s", c.label, entries[0].Issues, c.want)
			continue
		}
		if scheduleProblemCodes[entries[0].Issues[0].Code] != c.problem {
			t.Errorf("%s: problem = %v, want %v", c.label, !c.problem, c.problem)
		}
	}
	none := []ScheduleEntry{fixtureEntry(t, "launchctl-print-never-ran.txt", "daily")}
	applyNormalExits(none, nil)
	if none[0].Issues[0].Code != issueNeverRan {
		t.Errorf("without a roster a never-run job stays never-ran: %+v", none[0].Issues)
	}
}
