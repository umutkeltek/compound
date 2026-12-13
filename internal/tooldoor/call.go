package tooldoor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"compound/internal/envelope"
	"compound/internal/policy"
)

const (
	maxImages        = 4
	maxImageBytes    = 4 << 20
	imagesDir        = "images"
	callRecordSchema = "compound.tool-door.call.v1"
)

var workIDPattern = regexp.MustCompile(`^work_[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

type PolicyEvaluator func(homePath string, intent envelope.ActionIntent, now time.Time) (envelope.PolicyDecision, error)

func EvaluateWithHomePolicy(homePath string, intent envelope.ActionIntent, now time.Time) (envelope.PolicyDecision, error) {
	cfg, _, err := policy.LoadConfig(homePath)
	if err != nil {
		return envelope.PolicyDecision{}, err
	}
	return policy.Evaluate(intent, cfg, now), nil
}

type CallOptions struct {
	Server string
	Tool   string
	Args   json.RawMessage
	WorkID string
	Caller string
}

type Image struct {
	Path     string `json:"path"`
	MimeType string `json:"mime_type"`
	Bytes    int    `json:"bytes"`
	Data     []byte `json:"-"`
}

type CallOutcome struct {
	CallID         string          `json:"call_id"`
	Kind           string          `json:"kind"`
	Result         json.RawMessage `json:"result,omitempty"`
	Images         []Image         `json:"images,omitempty"`
	PolicyOutcome  string          `json:"policy_outcome,omitempty"`
	PolicyDecision string          `json:"policy_decision,omitempty"`
	RecordPath     string          `json:"record_path,omitempty"`
}

type CallRunRecord struct {
	Schema          string `json:"schema"`
	CallID          string `json:"call_id"`
	Caller          string `json:"caller"`
	StartedAt       string `json:"started_at"`
	EndedAt         string `json:"ended_at"`
	Server          string `json:"server"`
	Tool            string `json:"tool"`
	Kind            string `json:"kind"`
	Decision        string `json:"decision"`
	Reason          string `json:"reason,omitempty"`
	WorkID          string `json:"work_id,omitempty"`
	Capability      string `json:"capability,omitempty"`
	MutationClass   string `json:"mutation_class,omitempty"`
	ActionIntentID  string `json:"action_intent_id,omitempty"`
	PolicyDecision  string `json:"policy_decision_id,omitempty"`
	PolicyOutcome   string `json:"policy_outcome,omitempty"`
	ArgsSHA256      string `json:"args_sha256"`
	ArgsBytes       int    `json:"args_bytes"`
	OK              bool   `json:"ok"`
	ErrorClass      string `json:"error_class,omitempty"`
	DurationMS      int64  `json:"duration_ms"`
	ResultBytes     int    `json:"result_bytes"`
	Images          int    `json:"images"`
	PolicyRevision  string `json:"policy_revision,omitempty"`
	CatalogRevision string `json:"catalog_revision,omitempty"`
}

func (d *Door) Call(ctx context.Context, opts CallOptions) (CallOutcome, error) {
	started := d.now()
	callID := strings.Replace(newRunID(started), "tdr_", "tdc_", 1)
	args := opts.Args
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	record := CallRunRecord{
		Schema:          callRecordSchema,
		CallID:          callID,
		Caller:          opts.Caller,
		StartedAt:       started.UTC().Format(time.RFC3339Nano),
		Server:          opts.Server,
		Tool:            opts.Tool,
		WorkID:          opts.WorkID,
		ArgsSHA256:      digest(args),
		ArgsBytes:       len(args),
		PolicyRevision:  d.Policy.Revision,
		CatalogRevision: d.Catalog.SourceRevision,
	}
	outcome := CallOutcome{CallID: callID}
	finish := func(refusal error) (CallOutcome, error) {
		record.EndedAt = d.now().UTC().Format(time.RFC3339Nano)
		if refusal != nil && record.Decision == "" {
			record.Decision = decisionRefused
		}
		if refusal != nil && record.Reason == "" {
			record.Reason = refusal.Error()
		}
		path, err := d.appendCallRecord(record)
		if err != nil {
			return outcome, fmt.Errorf("record tool door call: %w", err)
		}
		outcome.RecordPath = path
		return outcome, refusal
	}
	if !ValidName(opts.Server) || !ValidName(opts.Tool) {
		record.Server, record.Tool = "", ""
		record.Decision = decisionUnknown
		return finish(errors.New("invalid server or tool name"))
	}
	if opts.WorkID != "" && !workIDPattern.MatchString(opts.WorkID) {
		record.Decision = decisionBadInput
		return finish(errors.New("work must be a work_ id"))
	}
	if len(args) > maxRequestBytes || !isJSONObject(args) {
		record.Decision = decisionBadInput
		return finish(errors.New("args must be a JSON object under 256 KiB"))
	}
	if _, ok := d.Catalog.Lookup(opts.Server, opts.Tool); !ok {
		record.Decision = decisionUnknown
		return finish(fmt.Errorf("unknown tool %s.%s: use compound_tools_find", opts.Server, opts.Tool))
	}
	if !d.Policy.Present {
		return finish(errors.New("no tool door policy imported: every tool is refused until `compound tools policy-import <file>` runs"))
	}
	decision := d.Policy.Policy.DecideCall(opts.Server, opts.Tool)
	record.Kind = decision.Kind
	outcome.Kind = decision.Kind
	timeout := maxCallTimeout
	switch decision.Kind {
	case "read":
	case "act":
		act := decision.Act
		record.Capability, record.MutationClass = act.Capability, act.MutationClass
		intent := toolIntent(callID, opts, *act, started)
		record.ActionIntentID = intent.ID
		evaluate := d.Evaluate
		if evaluate == nil {
			evaluate = EvaluateWithHomePolicy
		}
		pd, err := evaluate(d.HomePath, intent, started)
		if err != nil {
			return finish(fmt.Errorf("policy unreadable, refusing to act: %w", err))
		}
		record.PolicyDecision, record.PolicyOutcome = pd.ID, pd.Outcome
		outcome.PolicyDecision, outcome.PolicyOutcome = pd.ID, pd.Outcome
		if !policy.Allowed(pd) {
			record.Decision = "held"
			record.Reason = strings.TrimSpace(pd.Outcome + ": " + strings.Join(pd.Reasons, "; "))
			return finish(fmt.Errorf("held by policy (%s, capability %s): %s", pd.Outcome, act.Capability, strings.Join(pd.Reasons, "; ")))
		}
		if checker, ok := d.Caller.(ShadowChecker); ok {
			if err := checker.CheckNotShadowed(ctx, opts.Server); err != nil {
				record.Decision = decisionRefused
				return finish(fmt.Errorf("refused %s.%s: %w", opts.Server, opts.Tool, err))
			}
		}
		if act.TimeoutSeconds > 0 {
			timeout = time.Duration(act.TimeoutSeconds) * time.Second
		}
	default:
		record.Reason = decision.Reason
		return finish(fmt.Errorf("refused %s.%s: %s", opts.Server, opts.Tool, decision.Reason))
	}
	record.Decision = decisionAllowed
	record.Reason = decision.Reason
	imageDir := filepath.Join(DoorDir(d.HomePath), imagesDir, callID)
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	callStarted := time.Now()
	result, err := callWithImages(callCtx, d.Caller, opts.Server, opts.Tool, args, imageDir)
	record.DurationMS = time.Since(callStarted).Milliseconds()
	images := collectImages(imageDir)
	record.Images = len(images)
	outcome.Images = images
	if err != nil {
		record.ErrorClass = errorClass(callCtx, err)
		return finish(err)
	}
	record.OK = true
	record.ResultBytes = len(result)
	outcome.Result = result
	return finish(nil)
}

type ImageCaller interface {
	CallWithImages(ctx context.Context, server, tool string, args json.RawMessage, imageDir string) (json.RawMessage, error)
}

func callWithImages(ctx context.Context, caller Caller, server, tool string, args json.RawMessage, imageDir string) (json.RawMessage, error) {
	if withImages, ok := caller.(ImageCaller); ok {
		return withImages.CallWithImages(ctx, server, tool, args, imageDir)
	}
	return caller.Call(ctx, server, tool, args)
}

type oneDestinationTool struct {
	radius, capability, arg, prefix string
}

var oneDestinationTools = map[string]oneDestinationTool{
	"google_search_console.submit_sitemap": {radius: "one_search_console_property", capability: "search_console.sitemap.write", arg: "site_url", prefix: "gsc-property:"},
}

func toolIntent(callID string, opts CallOptions, act ActEntry, now time.Time) envelope.ActionIntent {
	reversibility := act.Reversibility
	if reversibility == "" {
		reversibility = "easy"
	}
	target := opts.Server + "." + opts.Tool
	destination, exact := "", false
	if act.DestinationArg != "" {
		var fields map[string]json.RawMessage
		var value string
		if json.Unmarshal(opts.Args, &fields) == nil && json.Unmarshal(fields[act.DestinationArg], &value) == nil && strings.TrimSpace(value) != "" {
			destination, exact = act.DestinationPre+strings.TrimSpace(value), value == strings.TrimSpace(value)
		}
	}
	blast := "external"
	narrow, named := oneDestinationTools[target]
	switch {
	case act.MutationClass == "local_reversible":
		blast = "local"
	case named && exact && act.MutationClass == "external_side_effect" && act.Capability == narrow.capability && act.DestinationArg == narrow.arg && act.DestinationPre == narrow.prefix:
		blast = narrow.radius
	}
	return envelope.ActionIntent{
		Header: envelope.Header{
			SchemaVersion: envelope.SVActionIntent,
			ID:            "act_" + strings.TrimPrefix(callID, "tdc_"),
			CreatedAt:     now.UTC().Format(time.RFC3339),
			Producer:      envelope.Producer{Kind: "cli", Name: "compound-tool-door"},
			IDs:           envelope.IDs{WorkID: opts.WorkID},
			Authority:     envelope.Authority{SourceClass: "runtime", Status: "current"},
			Privacy:       "private",
			Risk:          "tier1",
			EvidenceRefs:  []string{},
			Uncertainty:   envelope.Uncertainty{Level: "known"},
		},
		Actor:         "agent:" + opts.Caller,
		Capability:    act.Capability,
		Action:        "call_tool",
		Target:        envelope.ActionTarget{Kind: "tool", ID: target},
		Destination:   destination,
		MutationClass: act.MutationClass,
		Reversibility: reversibility,
		BlastRadius:   blast,
		Preview:       "call " + target + " through the tool door",
		RollbackPlan:  "undo through " + opts.Server + " itself; the door keeps the call record",
	}
}

func collectImages(dir string) []Image {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var images []Image
	for _, entry := range entries {
		if entry.IsDir() || len(images) >= maxImages {
			continue
		}
		mime := imageMime(entry.Name())
		if mime == "" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil || info.Size() > maxImageBytes {
			images = append(images, Image{Path: path, MimeType: mime, Bytes: int(sizeOf(info))})
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		images = append(images, Image{Path: path, MimeType: mime, Bytes: len(data), Data: data})
	}
	return images
}

func sizeOf(info os.FileInfo) int64 {
	if info == nil {
		return 0
	}
	return info.Size()
}

func imageMime(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	}
	return ""
}

func (i Image) Base64() string {
	return base64.StdEncoding.EncodeToString(i.Data)
}

func (d *Door) appendCallRecord(record CallRunRecord) (string, error) {
	day := d.now().UTC().Format("2006-01-02")
	path := filepath.Join(DoorDir(d.HomePath), "calls", day+".ndjson")
	if err := appendJSONLine(path, record); err != nil {
		return "", err
	}
	return path, nil
}
