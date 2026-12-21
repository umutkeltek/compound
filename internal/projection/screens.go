package projection

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type ScreenCapture struct {
	App        string `json:"app"`
	At         string `json:"at"`
	SHA        string `json:"sha256"`
	Build      string `json:"build,omitempty"`
	Reference  string `json:"reference_revision,omitempty"`
	Revision   string `json:"revision,omitempty"`
	Flow       string `json:"flow,omitempty"`
	State      string `json:"state,omitempty"`
	Device     string `json:"device,omitempty"`
	Locale     string `json:"locale,omitempty"`
	Appearance string `json:"appearance,omitempty"`
	Fixture    string `json:"fixture,omitempty"`
	Action     string `json:"action,omitempty"`
	From       string `json:"from_state,omitempty"`
	Set        string `json:"set,omitempty"`
	Path       string `json:"nas"`
	Work       string `json:"work_id,omitempty"`
}

type ScreenView struct {
	Captures []ScreenCapture `json:"captures"`
	Missing  []string        `json:"missing_states,omitempty"`
}

var captureRevision = regexp.MustCompile("^[a-f0-9]{40}([a-f0-9]{24})?$")
var captureHash = regexp.MustCompile("^[a-f0-9]{64}$")

func ReadScreens(args []string) (ScreenView, error) {
	var v ScreenView
	fs := flag.NewFlagSet("screens", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("index", "", "")
	flow := fs.String("flow", "", "")
	state := fs.String("state", "", "")
	reference := fs.String("reference", "", "")
	revision := fs.String("revision", "", "")
	build := fs.String("build", "", "")
	device := fs.String("device", "", "")
	locale := fs.String("locale", "", "")
	appearance := fs.String("appearance", "", "")
	fixture := fs.String("fixture", "", "")
	find := fs.String("find", "", "")
	expect := fs.String("expect", "", "")
	fs.Bool("json", false, "")
	if err := fs.Parse(args); err != nil {
		return v, err
	}
	if (*reference != "" && !captureRevision.MatchString(*reference)) || *path == "" || fs.NArg() != 0 || (*revision != "" && !captureRevision.MatchString(*revision)) {
		return v, fmt.Errorf("use system screens --index FILE [--flow NAME] [--state NAME] [--revision FULL_SHA] [--reference FULL_SHA] [--build ID] [--device NAME] [--locale NAME] [--appearance NAME] [--fixture NAME] [--find TEXT] [--expect STATE,STATE] [--json]")
	}
	f, err := os.Open(*path)
	if err != nil {
		return v, err
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(nil, 4<<20)
	paths := map[string]string{}
	states := map[string]bool{}
	var scope [8]string
	line := 0
	for scan.Scan() {
		line++
		var row struct {
			ScreenCapture
			Job   string `json:"job"`
			Event string `json:"event"`
		}
		if err := json.Unmarshal(scan.Bytes(), &row); err != nil {
			return v, fmt.Errorf("bad capture row %d: %w", line, err)
		}
		if !captureHash.MatchString(row.SHA) {
			continue
		}
		if row.Path != "" && row.Reference == "" {
			paths[row.SHA] = row.Path
		}
		if row.Job != "screens" || row.Event != "filed" {
			continue
		}
		if *reference != "" && row.Reference != *reference || *flow != "" && row.Flow != *flow || *state != "" && row.State != *state || *revision != "" && row.Revision != *revision || *build != "" && row.Build != *build || *device != "" && row.Device != *device {
			continue
		}
		if *locale != "" && row.Locale != *locale || *appearance != "" && row.Appearance != *appearance || *fixture != "" && row.Fixture != *fixture {
			continue
		}
		if *find != "" && !strings.Contains(strings.ToLower(strings.Join([]string{row.Set, filepath.Base(row.Path), row.Flow, row.State, row.Action}, " ")), strings.ToLower(*find)) {
			continue
		}
		v.Captures = append(v.Captures, row.ScreenCapture)
		if *expect != "" && row.State != "" && captureRevision.MatchString(row.Revision) && paths[row.SHA] != "" {
			group := [8]string{row.App, row.Revision, row.Build, row.Device, row.Locale, row.Appearance, row.Fixture, row.Flow}
			if len(states) > 0 && scope != group {
				return v, fmt.Errorf("multiple capture contexts. Narrow the flow, revision, build, device, locale, appearance and fixture before checking states")
			}
			scope = group
			states[row.State] = true
		}
	}
	if err := scan.Err(); err != nil {
		return v, err
	}
	for i, c := range v.Captures {
		if c.Reference == "" {
			v.Captures[i].Path = paths[c.SHA]
		}
	}
	for _, state := range strings.Split(*expect, ",") {
		state = strings.TrimSpace(state)
		if state != "" && !states[state] && !slices.Contains(v.Missing, state) {
			v.Missing = append(v.Missing, state)
		}
	}
	return v, nil
}

func (v ScreenView) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d capture records. A recorded revision identifies the capture, not a release verdict.\n", len(v.Captures))
	for _, c := range v.Captures {
		rev := c.Revision
		if !captureRevision.MatchString(rev) {
			rev = "unverified revision"
			if captureRevision.MatchString(c.Reference) {
				rev = "reference only " + c.Reference
			}
		}
		fmt.Fprintf(&b, "%s %s %s %s %s %s %s %s %s %s → %s\n  %s %s\n", c.At, c.App, rev, c.Build, c.Device, c.Locale, c.Appearance, c.Flow, c.From, c.Action, c.State, c.SHA, c.Path)
	}
	if len(v.Missing) > 0 {
		fmt.Fprintf(&b, "Missing states: %s\n", strings.Join(v.Missing, ", "))
	}
	return b.String()
}
