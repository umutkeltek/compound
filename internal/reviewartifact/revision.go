package reviewartifact

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

const reviewResolutionRevisionPrefix = "review-resolution-v2:sha256:"

func ReviewResolutionRevision(area string, item QueueItem) string {
	item.ReviewResolutionRevision = ""
	preimage := struct {
		Area string    `json:"area"`
		Item QueueItem `json:"item"`
	}{
		Area: area,
		Item: item,
	}
	body, err := json.Marshal(preimage)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(body)
	return reviewResolutionRevisionPrefix + hex.EncodeToString(sum[:])
}

func stampReviewResolutionRevisions(report *QueueReport) {
	if report == nil {
		return
	}
	revisions := make(map[string]string, len(report.Items))
	for i := range report.Items {
		item := &report.Items[i]
		item.ReviewResolutionRevision = ReviewResolutionRevision(item.Area, *item)
		revisions[item.Area+"\x00"+item.ID] = item.ReviewResolutionRevision
	}
	for i := range report.Groups {
		sample := report.Groups[i].Sample
		if sample == nil {
			continue
		}
		if revision := revisions[sample.Area+"\x00"+sample.ID]; revision != "" {
			sample.ReviewResolutionRevision = revision
			continue
		}
		sample.ReviewResolutionRevision = ReviewResolutionRevision(sample.Area, *sample)
	}
}
