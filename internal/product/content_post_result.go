package product

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

var contentPostRemoteIDKeys = []string{"remote_id", "post_id", "postId", "id"}

var contentScheduleAckKeys = []string{"schedule_id", "scheduled_id", "job_id"}

var (
	contentScheduleAckMarkerKeys   = []string{"type", "status"}
	contentScheduleAckMarkerValues = []string{"schedule", "scheduled", "queued"}
)

var contentPostURLKeys = []string{"url", "permalink", "releaseURL", "postUrl"}

type contentPostImageKind string

const (
	postImageKindPublication contentPostImageKind = "publication"
	postImageKindScheduleAck contentPostImageKind = "schedule_ack"
)

type contentPostImage struct {
	Kind        contentPostImageKind
	RemoteID    string
	URL         string
	ScheduleID  string
	ScheduledAt string
}

func RecordContentPostResult(homePath, draftID string, postImage []byte, receiptRef string, now time.Time) (ContentDraft, error) {
	parsed, err := parseContentPostImage(postImage, now)
	if err != nil {
		return ContentDraft{}, err
	}
	if parsed.Kind == postImageKindScheduleAck {
		return MarkContentDraftScheduled(homePath, draftID, ContentDraftScheduleInput{
			ScheduleID:  parsed.ScheduleID,
			ScheduledAt: parsed.ScheduledAt,
			ReceiptRef:  receiptRef,
		}, now)
	}
	return MarkContentDraftPosted(homePath, draftID, ContentDraftPostInput{
		RemoteID:   parsed.RemoteID,
		URL:        parsed.URL,
		ReceiptRef: receiptRef,
	}, now)
}

func parseContentPostImage(postImage []byte, now time.Time) (contentPostImage, error) {
	var out contentPostImage
	trimmed := strings.TrimSpace(string(postImage))
	if trimmed == "" {
		return out, fmt.Errorf("transport returned no post-image: a post cannot be recorded without the platform's answer")
	}
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	decoder.UseNumber()
	var payload map[string]any
	if err := decoder.Decode(&payload); err != nil {
		return out, fmt.Errorf("transport post-image is not a JSON object, so it carries no provable remote id: %w", err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		detail := "a second JSON value"
		if err != nil {
			detail = err.Error()
		}
		return out, fmt.Errorf("transport post-image does not end after one JSON object (%s): the transport contract is one object per post; refusing rather than silently dropping the trailing input", detail)
	}
	remoteID := firstStringField(payload, contentPostRemoteIDKeys)
	url := firstStringField(payload, contentPostURLKeys)
	markedScheduled := false
	for _, key := range contentScheduleAckMarkerKeys {
		if v := strings.ToLower(strings.TrimSpace(firstStringField(payload, []string{key}))); v != "" {
			for _, marker := range contentScheduleAckMarkerValues {
				if v == marker {
					markedScheduled = true
				}
			}
		}
	}
	if reason, negative := negativeContentPostImageStatus(payload); negative {
		return out, fmt.Errorf("transport post-image carries an explicit negative status (%s); the remote id names the failed attempt, not a post — refusing: %s", reason, payloadStatusSummary(payload))
	}
	if v := strings.TrimSpace(firstStringField(payload, []string{"date", "scheduled_at"})); v != "" {
		if at, err := time.Parse(time.RFC3339, v); err == nil && at.After(now.Add(2*time.Minute)) {
			markedScheduled = true
			out.ScheduledAt = at.UTC().Format(time.RFC3339)
		}
	}
	positiveStatus, unreadableStatus := contentPostImageOutcomeClaim(payload)
	switch {
	case remoteID != "" && markedScheduled:
		return out, fmt.Errorf("transport post-image is ambiguous: it carries an id-shaped field and a scheduling marker, so the id could name a publication or a reservation; refusing to guess (looked at %s and markers %v)", strings.Join(contentPostRemoteIDKeys, ","), contentScheduleAckMarkerKeys)
	case remoteID != "" && unreadableStatus != "" && !positiveStatus:
		return out, fmt.Errorf("transport post-image is ambiguous: it carries an id-shaped field and an outcome claim (%s) that is neither a publication (%s), a scheduling marker (%s), nor a failure (%s); the post may have gone out, but nothing proves it did — refusing rather than recording a post the platform never confirmed: %s",
			unreadableStatus,
			strings.Join(contentPostPositiveStatusValues, ", "),
			strings.Join(contentScheduleAckMarkerValues, ", "),
			strings.Join(contentPostNegativeStatusValues, ", "),
			payloadStatusSummary(payload))
	case remoteID != "":
		if !positiveStatus {
			return out, fmt.Errorf("untyped identity alone cannot prove publication; reconcile through a versioned request-bound transport")
		}
		out.Kind = postImageKindPublication
		out.RemoteID = remoteID
		out.URL = url
		return out, nil
	case markedScheduled:
		scheduleID := firstStringField(payload, contentScheduleAckKeys)
		if scheduleID == "" {
			return out, fmt.Errorf("transport scheduling acknowledgement carries no reservation id (looked for %s): an acceptance without one cannot be observed, cancelled, or de-duplicated", strings.Join(contentScheduleAckKeys, ", "))
		}
		out.Kind = postImageKindScheduleAck
		out.ScheduleID = scheduleID
		return out, nil
	default:
		return out, fmt.Errorf("transport post-image carries no remote id (looked for %s): the post may have gone out, but nothing proves it", strings.Join(contentPostRemoteIDKeys, ", "))
	}
}

var contentPostNegativeStatusValues = []string{"failed", "error", "rejected", "denied", "cancelled"}

func negativeContentPostImageStatus(payload map[string]any) (string, bool) {
	for _, key := range contentScheduleAckMarkerKeys {
		v := strings.ToLower(strings.TrimSpace(firstStringField(payload, []string{key})))
		if v == "" {
			continue
		}
		for _, neg := range contentPostNegativeStatusValues {
			if v == neg {
				return key + "=" + v, true
			}
		}
	}
	return "", false
}

var contentPostPositiveStatusValues = []string{"ok", "published", "succeeded"}

func contentPostImageOutcomeClaim(payload map[string]any) (positive bool, unreadable string) {
	for _, key := range contentScheduleAckMarkerKeys {
		v := strings.ToLower(strings.TrimSpace(firstStringField(payload, []string{key})))
		if v == "" {
			continue
		}
		switch {
		case containsString(contentPostPositiveStatusValues, v):
			positive = true
		case containsString(contentScheduleAckMarkerValues, v), containsString(contentPostNegativeStatusValues, v):
		case unreadable == "":
			unreadable = key + "=" + v
		}
	}
	return positive, unreadable
}

func payloadStatusSummary(payload map[string]any) string {
	parts := []string{}
	for _, key := range []string{"type", "status", "error", "message", "reason"} {
		if v := firstStringField(payload, []string{key}); v != "" {
			parts = append(parts, key+"="+v)
		}
	}
	if len(parts) == 0 {
		return "no status fields"
	}
	return strings.Join(parts, ", ")
}

func firstStringField(payload map[string]any, keys []string) string {
	for _, key := range keys {
		switch v := payload[key].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case json.Number:
			if s := strings.TrimSpace(v.String()); s != "" && !strings.Contains(s, ".") {
				return s
			}
		}
	}
	return ""
}
