package product

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	pdlawPostMarkers   = []string{"schedule", "scheduled", "queued"}
	pdlawPostNegatives = []string{"failed", "error", "rejected", "denied", "cancelled"}
	pdlawPostPositives = []string{"ok", "published", "succeeded"}
	pdlawPostWords     = []string{"ok", "OK", " ok ", "published", "succeeded", "Published", "SUCCEEDED", "failed", "error", "rejected", "denied", "cancelled", "schedule", "scheduled", "queued", "SCHEDULED", "processing", "sent", "complete", "success", "done", "delivered", "pending", "published\n", "o k", "ok ", "okayed", "200", "0", "-", "publish", "FAILED", "Rejected", " error ", "Queued"}
)

type pdlawPostValue struct {
	text string
	str  string
	kind string
}

func pdlawJSONString(s string) string {
	data, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func pdlawPostString(s string) pdlawPostValue {
	return pdlawPostValue{text: pdlawJSONString(s), str: strings.TrimSpace(s), kind: "string"}
}

func pdlawPostInt(digits string) pdlawPostValue {
	return pdlawPostValue{text: digits, str: digits, kind: "int"}
}

func pdlawPostRaw(text string) pdlawPostValue {
	return pdlawPostValue{text: text, kind: "other"}
}

type pdlawPostPair struct {
	key   string
	value pdlawPostValue
}

type pdlawPostSpec struct {
	oneObject bool
	pairs     []pdlawPostPair
	wrap      string
}

func (s pdlawPostSpec) bytes() []byte {
	parts := make([]string, 0, len(s.pairs))
	for _, p := range s.pairs {
		parts = append(parts, pdlawJSONString(p.key)+":"+p.value.text)
	}
	body := "{" + strings.Join(parts, ",") + "}"
	switch s.wrap {
	case "space":
		body = " \n\t" + body + "  \n"
	case "trailing-object":
		body += " {}"
	case "trailing-junk":
		body += " garbage"
	case "trailing-bracket":
		body += "}"
	case "trailing-null":
		body += "\nnull"
	case "bom":
		body = "\ufeff" + body
	case "cut":
		body = body[:len(body)-1]
	}
	return []byte(body)
}

func (s pdlawPostSpec) field(keys ...string) (pdlawPostValue, bool) {
	for _, key := range keys {
		for i := len(s.pairs) - 1; i >= 0; i-- {
			p := s.pairs[i]
			if p.key != key {
				continue
			}
			if p.value.kind != "other" && p.value.str != "" {
				return p.value, true
			}
			break
		}
	}
	return pdlawPostValue{}, false
}

func (s pdlawPostSpec) markedScheduled(now time.Time) (marked, negative, positive bool) {
	for _, key := range []string{"type", "status"} {
		v, ok := s.field(key)
		if !ok {
			continue
		}
		word := strings.ToLower(v.str)
		marked = marked || slices.Contains(pdlawPostMarkers, word)
		negative = negative || slices.Contains(pdlawPostNegatives, word)
		positive = positive || slices.Contains(pdlawPostPositives, word)
	}
	if v, ok := s.field("date", "scheduled_at"); ok {
		if at, err := time.Parse(time.RFC3339, v.str); err == nil && at.After(now.Add(2*time.Minute)) {
			marked = true
		}
	}
	return marked, negative, positive
}

func (s pdlawPostSpec) verdict(now time.Time) string {
	if !s.oneObject {
		return "refused"
	}
	_, hasID := s.field("remote_id", "post_id", "postId", "id")
	_, hasScheduleID := s.field("schedule_id", "scheduled_id", "job_id")
	marked, negative, positive := s.markedScheduled(now)
	switch {
	case negative:
		return "refused"
	case hasID && marked:
		return "refused"
	case hasID && positive:
		return "publication"
	case !hasID && marked && hasScheduleID:
		return "schedule"
	}
	return "refused"
}

func pdlawCheckPostImage(c *pdlawCase, s pdlawPostSpec, now time.Time) {
	image := s.bytes()
	out, err := parseContentPostImage(image, now)
	id, _ := s.field("remote_id", "post_id", "postId", "id")
	url, _ := s.field("url", "permalink", "releaseURL", "postUrl")
	scheduleID, _ := s.field("schedule_id", "scheduled_id", "job_id")
	switch s.verdict(now) {
	case "publication":
		if err != nil || out.Kind != postImageKindPublication {
			c.fatalf("answer %s proves a publication (an id, a positive status, no schedule marker, one object) but was refused: %v", image, err)
		}
		if out.RemoteID != id.str || out.URL != url.str {
			c.fatalf("answer %s recorded remote id %q url %q; want the answer's own %q %q, every digit kept", image, out.RemoteID, out.URL, id.str, url.str)
		}
	case "schedule":
		if err != nil || out.Kind != postImageKindScheduleAck || out.ScheduleID != scheduleID.str {
			c.fatalf("answer %s is a scheduler's acceptance and must open only the scheduled door with reservation %q; got kind %q id %q err=%v", image, scheduleID.str, out.Kind, out.ScheduleID, err)
		}
	default:
		if err == nil {
			c.fatalf("answer %s was accepted as kind %q id %q; only an id with a positive status inside exactly one JSON object, carrying no schedule marker and no failure, proves anything", image, out.Kind, out.RemoteID)
		}
	}
}

func pdlawPostValueFor(c *pdlawCase, key string, now time.Time) pdlawPostValue {
	big := "17" + strings.Repeat("0", 16)
	switch key {
	case "remote_id", "post_id", "postId", "id", "ID", "Remote_id", "post_id ":
		return pdlawPickOf(c,
			pdlawPostString(""), pdlawPostString(" "), pdlawPostString("post_1"), pdlawPostString(" post_2 "), pdlawPostInt(big),
			pdlawPostInt("-5"), pdlawPostRaw("1.5"), pdlawPostRaw("true"), pdlawPostRaw("null"), pdlawPostRaw("[1,2]"), pdlawPostRaw(`{"id":"nested"}`))
	case "type", "status", "Status", " status":
		return pdlawPickOf(c, pdlawPostString(c.pick(pdlawPostWords...)), pdlawPostRaw("200"), pdlawPostRaw("2.5"), pdlawPostRaw("true"), pdlawPostRaw("null"))
	case "date", "scheduled_at":
		return pdlawPickOf(c,
			pdlawPostString(now.Add(-time.Hour).Format(time.RFC3339)), pdlawPostString(now.Format(time.RFC3339)),
			pdlawPostString(now.Add(time.Minute).Format(time.RFC3339)), pdlawPostString(now.Add(2*time.Minute).Format(time.RFC3339)),
			pdlawPostString(now.Add(2*time.Minute+time.Second).Format(time.RFC3339)), pdlawPostString(now.AddDate(0, 0, 1).Format(time.RFC3339)),
			pdlawPostString("tomorrow"), pdlawPostString(""), pdlawPostRaw("null"))
	}
	return pdlawPickOf(c, pdlawPostString(""), pdlawPostString(" "), pdlawPostString("job-9"), pdlawPostInt("7"), pdlawPostString("https://example.invalid/p/1"), pdlawPostRaw("null"))
}

func pdlawPostSpecOf(c *pdlawCase, now time.Time) pdlawPostSpec {
	s := pdlawPostSpec{wrap: c.pick("plain", "plain", "plain", "plain", "space", "trailing-object", "trailing-junk", "trailing-bracket", "trailing-null", "bom", "cut")}
	s.oneObject = s.wrap == "plain" || s.wrap == "space"
	pool := []string{"remote_id", "post_id", "postId", "id", "url", "permalink", "type", "status", "date", "scheduled_at", "schedule_id", "job_id", "ID", "Remote_id", "post_id ", " status", "Status", "error"}
	for _, key := range pool {
		if c.coin() {
			s.pairs = append(s.pairs, pdlawPostPair{key, pdlawPostValueFor(c, key, now)})
		}
	}
	if c.intN(6) == 0 && len(s.pairs) > 0 {
		s.pairs = append(s.pairs, pdlawPostPair{c.pick(pool...), pdlawPostValueFor(c, c.pick(pool...), now)})
	}
	c.shuffle(len(s.pairs), func(i, j int) { s.pairs[i], s.pairs[j] = s.pairs[j], s.pairs[i] })
	return s
}

func TestLaw_ContentPostImage_PublicationNeedsPositiveProofAndOneObject(t *testing.T) {
	c := pdlawStart(t)
	now := time.Date(2026, time.October, 20, 12, 0, 0, 0, time.UTC)
	big := "17" + strings.Repeat("0", 16)
	for _, image := range [][]byte{nil, []byte(""), []byte(" \n\t "), []byte("[]"), []byte(`"post_1"`), []byte("12"), []byte("null"), []byte("true"), []byte("{"), []byte(`{"remote_id":`), []byte(`{"remote_id":"post_1","status":"ok"}{"remote_id":"post_2"}`), []byte(`{"remote_id":"post_1","status":"ok"}]`), []byte(`{"remote_id":"post_1","status":"ok"} log line`)} {
		if out, err := parseContentPostImage(image, now); err == nil {
			t.Fatalf("answer %q was accepted as kind %q; it is not exactly one JSON object", image, out.Kind)
		}
	}
	for _, id := range []pdlawPostValue{pdlawPostString("post_1"), pdlawPostInt(big), pdlawPostInt("-5")} {
		for _, word := range pdlawPostWords {
			for _, key := range []string{"type", "status"} {
				pdlawCheckPostImage(c, pdlawPostSpec{oneObject: true, pairs: []pdlawPostPair{{"remote_id", id}, {key, pdlawPostString(word)}}}, now)
			}
		}
		for _, wrap := range []string{"plain", "space", "trailing-object", "trailing-junk", "trailing-bracket", "trailing-null", "bom", "cut"} {
			pdlawCheckPostImage(c, pdlawPostSpec{wrap: wrap, oneObject: wrap == "plain" || wrap == "space", pairs: []pdlawPostPair{{"id", id}, {"status", pdlawPostString("published")}}}, now)
		}
		for _, date := range []string{now.Add(-time.Second).Format(time.RFC3339), now.Add(2 * time.Minute).Format(time.RFC3339), now.Add(2*time.Minute + time.Second).Format(time.RFC3339)} {
			pdlawCheckPostImage(c, pdlawPostSpec{wrap: "plain", oneObject: true, pairs: []pdlawPostPair{{"id", id}, {"status", pdlawPostString("ok")}, {"date", pdlawPostString(date)}}}, now)
		}
		pdlawCheckPostImage(c, pdlawPostSpec{wrap: "plain", oneObject: true, pairs: []pdlawPostPair{{"id", id}}}, now)
		pdlawCheckPostImage(c, pdlawPostSpec{wrap: "plain", oneObject: true, pairs: []pdlawPostPair{{"id", id}, {"type", pdlawPostString("processing")}}}, now)
		pdlawCheckPostImage(c, pdlawPostSpec{wrap: "plain", oneObject: true, pairs: []pdlawPostPair{{"id", id}, {"status", pdlawPostString("ok")}, {"type", pdlawPostString("failed")}}}, now)
		pdlawCheckPostImage(c, pdlawPostSpec{wrap: "plain", oneObject: true, pairs: []pdlawPostPair{{"id", id}, {"status", pdlawPostString("ok")}, {"type", pdlawPostString("processing")}}}, now)
		for _, failure := range []string{"FAILED", "Cancelled", " denied "} {
			pdlawCheckPostImage(c, pdlawPostSpec{wrap: "plain", oneObject: true, pairs: []pdlawPostPair{{"id", id}, {"status", pdlawPostString("ok")}, {"type", pdlawPostString(failure)}}}, now)
		}
		pdlawCheckPostImage(c, pdlawPostSpec{wrap: "plain", oneObject: true, pairs: []pdlawPostPair{{"id", id}, {"status", pdlawPostString("queued")}}}, now)
	}
	pdlawCheckPostImage(c, pdlawPostSpec{wrap: "plain", oneObject: true, pairs: []pdlawPostPair{{"status", pdlawPostString("scheduled")}, {"schedule_id", pdlawPostString("job-9")}}}, now)
	pdlawCheckPostImage(c, pdlawPostSpec{wrap: "plain", oneObject: true, pairs: []pdlawPostPair{{"status", pdlawPostString("scheduled")}}}, now)
	pdlawCheckPostImage(c, pdlawPostSpec{wrap: "plain", oneObject: true, pairs: []pdlawPostPair{{"postId", pdlawPostInt(big)}, {"permalink", pdlawPostString("https://example.invalid/p/1")}, {"status", pdlawPostString(" ok ")}}}, now)
	for i := 0; i < c.iterations(2000); i++ {
		pdlawCheckPostImage(c, pdlawPostSpecOf(c, now), now)
	}
}
