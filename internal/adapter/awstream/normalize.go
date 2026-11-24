package awstream

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"compound/internal/activity"
	"compound/internal/envelope"
)

type RawEvent struct {
	Bucket  Bucket
	AWEvent Event
}

type Normalized struct {
	Event activity.Event
	Host  envelope.HostBindings
}

type normalizeLogs struct {
	DuplicateTS int
	BannedMeta  int
	BadEvent    int
	Notes       []string
}

func (l *normalizeLogs) note(s string) {
	if len(l.Notes) >= 32 {
		return
	}
	l.Notes = append(l.Notes, s)
}

func Normalize(in []RawEvent) (events []activity.Event, hosts []envelope.HostBindings, logs normalizeLogs) {
	if len(in) == 0 {
		return nil, nil, normalizeLogs{}
	}

	sorted := make([]RawEvent, len(in))
	copy(sorted, in)
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		ta, tb := a.Bucket.BucketType(), b.Bucket.BucketType()
		if ta != tb {
			return ta < tb
		}
		if a.AWEvent.Timestamp != b.AWEvent.Timestamp {
			return a.AWEvent.Timestamp < b.AWEvent.Timestamp
		}
		return a.Bucket.Hostname < b.Bucket.Hostname
	})

	out := make([]Normalized, 0, len(sorted))
	for _, re := range sorted {
		ev, ok := mapEvent(re, &logs)
		if !ok {
			continue
		}
		out = append(out, ev)
	}

	events = make([]activity.Event, len(out))
	hosts = make([]envelope.HostBindings, len(out))
	for i, n := range out {
		events[i] = n.Event
		hosts[i] = n.Host
	}

	for i := 1; i < len(out); i++ {
		a, b := out[i-1], out[i]
		if a.Event.Kind == b.Event.Kind && a.Event.TS == b.Event.TS {
			logs.DuplicateTS++
			logs.note(fmt.Sprintf("duplicate %s at %s across hostnames: %q and %q",
				a.Event.Kind, a.Event.TS, hosts[i-1].Hostname, hosts[i].Hostname))
		}
	}

	return events, hosts, logs
}

const SchemaVersion = "compound.activity_observation.v0.2"

const EngineID = "compound-activity-awstream"

const EngineRevision = "v0.2.0"

func mapEvent(re RawEvent, logs *normalizeLogs) (Normalized, bool) {
	bucketType := re.Bucket.BucketType()
	switch bucketType {
	case "window":
		return mapWindowEvent(re, logs)
	case "afk":
		return mapAFKEvent(re, logs)
	case "vscode":
		return mapWindowEvent(re, logs)
	case "web-brave", "web-chrome", "web-firefox", "web-tab":
		return mapWindowEvent(re, logs)
	default:
		ev := activity.Event{
			SchemaVersion: SchemaVersion,
			TS:            re.AWEvent.Timestamp,
			Kind:          activity.KindCaptureGap,
			Engine:        activity.Engine{ID: EngineID, Revision: EngineRevision},
			Meta:          map[string]string{},
		}
		return Normalized{Event: ev, Host: hostBindingsFor(re)}, true
	}
}

var appNameToBundleID = map[string]string{
	"Google Chrome":      "com.google.Chrome",
	"Chrome":             "com.google.Chrome",
	"Safari":             "com.apple.Safari",
	"Firefox":            "org.mozilla.firefox",
	"Brave Browser":      "com.brave.Browser",
	"Brave":              "com.brave.Browser",
	"iTerm2":             "com.googlecode.iterm2",
	"Terminal":           "com.apple.Terminal",
	"Apple Terminal":     "com.apple.Terminal",
	"Warp":               "dev.warp.Warp",
	"Xcode":              "com.apple.dt.Xcode",
	"Visual Studio Code": "com.microsoft.VSCode",
	"VS Code":            "com.microsoft.VSCode",
	"Cursor":             "com.todesktop.230313mzl4w4u96",
	"Slack":              "com.tinyspeck.slackmacgap",
	"Discord":            "com.hnc.Discord",
	"Mail":               "com.apple.mail",
	"Finder":             "com.apple.finder",
	"Figma":              "com.figma.Desktop",
	"Notion":             "notion.id",
	"Obsidian":           "md.obsidian",
	"Zoom":               "us.zoom.xos",
	"Spotify":            "com.spotify.client",
	"Music":              "com.apple.Music",
	"Pages":              "com.apple.iWork.Pages",
	"Numbers":            "com.apple.iWork.Numbers",
	"Keynote":            "com.apple.iWork.Keynote",
	"Notes":              "com.apple.Notes",
	"Preview":            "com.apple.Preview",
}

func isBundleIDPattern(s string) bool {
	if s == "" || !strings.Contains(s, ".") {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '-':
		default:
			return false
		}
	}
	return true
}

func resolveBundleID(data map[string]json.RawMessage) (bundleID string, ok bool) {
	if raw, ok := data["bundle_id"]; ok {
		_ = json.Unmarshal(raw, &bundleID)
		if bundleID != "" {
			return bundleID, true
		}
	}
	var app string
	if raw, ok := data["app"]; ok {
		_ = json.Unmarshal(raw, &app)
	}
	if app == "" {
		return "", false
	}
	if isBundleIDPattern(app) {
		return app, true
	}
	if mapped, ok := appNameToBundleID[app]; ok {
		return mapped, true
	}
	return "aw-app:" + slugifyUnknownApp(app), true
}

func slugifyUnknownApp(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
		if b.Len() >= 32 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "unknown"
	}
	return out
}

func mapWindowEvent(re RawEvent, logs *normalizeLogs) (Normalized, bool) {
	if len(re.AWEvent.Data) == 0 || string(re.AWEvent.Data) == "null" {
		logs.BadEvent++
		return Normalized{}, false
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(re.AWEvent.Data, &data); err != nil {
		logs.BadEvent++
		logs.note(fmt.Sprintf("window event data not parseable: %v", err))
		return Normalized{}, false
	}
	bundle, ok := resolveBundleID(data)
	if !ok {
		logs.BadEvent++
		logs.note(fmt.Sprintf("window event refused: data.app/bundle_id missing or empty"))
		return Normalized{}, false
	}
	var appName string
	if raw, ok := data["app_name"]; ok {
		_ = json.Unmarshal(raw, &appName)
	}
	if appName == "" {
		if raw, ok := data["app"]; ok {
			_ = json.Unmarshal(raw, &appName)
		}
	}
	if appName == "" {
		appName = bundle
	}
	ev := activity.Event{
		SchemaVersion: SchemaVersion,
		TS:            re.AWEvent.Timestamp,
		Kind:          activity.KindAppActivated,
		BundleID:      bundle,
		AppName:       appName,
		Engine:        activity.Engine{ID: EngineID, Revision: EngineRevision},
		Meta:          map[string]string{},
	}
	return Normalized{Event: ev, Host: hostBindingsFor(re)}, true
}

func mapAFKEvent(re RawEvent, logs *normalizeLogs) (Normalized, bool) {
	var data map[string]json.RawMessage
	if err := json.Unmarshal(re.AWEvent.Data, &data); err != nil {
		logs.BadEvent++
		logs.note(fmt.Sprintf("afk event data not parseable: %v", err))
		return Normalized{}, false
	}
	var status string
	if raw, ok := data["status"]; ok {
		_ = json.Unmarshal(raw, &status)
	}
	kind := activity.KindIdleEnded
	switch status {
	case "afk":
		kind = activity.KindIdleStarted
	case "not-afk":
		kind = activity.KindIdleEnded
	default:
		logs.BadEvent++
		logs.note(fmt.Sprintf("afk event refused: data.status = %q (want afk|not-afk)", status))
		return Normalized{}, false
	}
	ev := activity.Event{
		SchemaVersion: SchemaVersion,
		TS:            re.AWEvent.Timestamp,
		Kind:          kind,
		Engine:        activity.Engine{ID: EngineID, Revision: EngineRevision},
		Meta:          map[string]string{},
	}
	return Normalized{Event: ev, Host: hostBindingsFor(re)}, true
}

func hostBindingsFor(re RawEvent) envelope.HostBindings {
	return envelope.HostBindings{
		HostID:   re.Bucket.DeviceID(),
		Hostname: re.Bucket.Hostname,
		DeviceID: re.Bucket.Client,
	}
}

func AssignSeq(events []activity.Event) {
	for i := range events {
		events[i].Seq = int64(i + 1)
	}
}
