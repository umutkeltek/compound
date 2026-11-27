package awstream

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const DefaultBaseURL = "http://127.0.0.1:5600"

const DefaultTimeout = 5 * time.Second

type Client struct {
	BaseURL string
	HTTP    *http.Client
	Timeout time.Duration
}

func NewClient(baseURL string) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Timeout: DefaultTimeout,
	}
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: c.Timeout}
}

func (c *Client) get(ctx context.Context, path string, query url.Values, dst any) error {
	u := c.BaseURL + path
	if query != nil {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("awstream: build request %s: %w", u, err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("awstream: GET %s: %w", u, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("awstream: GET %s: status %d body %s", u, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if dst == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		return fmt.Errorf("awstream: decode %s: %w", u, err)
	}
	return nil
}

type Bucket struct {
	ID       string                 `json:"id"`
	Type     string                 `json:"type"`
	Client   string                 `json:"client"`
	Hostname string                 `json:"hostname"`
	Metadata map[string]interface{} `json:"data"`
}

func (b Bucket) DeviceID() string {
	if b.Metadata == nil {
		return ""
	}
	if v, ok := b.Metadata["device_id"].(string); ok {
		return v
	}
	return ""
}

func (b Bucket) BucketType() string {
	const prefix = "aw-watcher-"
	if !strings.HasPrefix(b.ID, prefix) {
		return ""
	}
	rest := strings.TrimPrefix(b.ID, prefix)
	i := strings.Index(rest, "_")
	if i < 0 {
		return ""
	}
	return rest[:i]
}

func (c *Client) ListBuckets(ctx context.Context) ([]Bucket, error) {
	var raw map[string]Bucket
	if err := c.get(ctx, "/api/0/buckets/", nil, &raw); err != nil {
		return nil, err
	}
	out := make([]Bucket, 0, len(raw))
	for id, b := range raw {
		b.ID = id
		out = append(out, b)
	}
	return out, nil
}

type Event struct {
	Timestamp string          `json:"timestamp"`
	Duration  float64         `json:"duration"`
	Data      json.RawMessage `json:"data"`
}

func (e *Event) UnmarshalJSON(data []byte) error {
	var aux struct {
		Timestamp json.RawMessage `json:"timestamp"`
		Duration  float64         `json:"duration"`
		Data      json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return fmt.Errorf("awstream: event unmarshal: %w", err)
	}
	e.Duration = aux.Duration
	e.Data = aux.Data
	if len(aux.Timestamp) == 0 || string(aux.Timestamp) == "null" {
		return fmt.Errorf("awstream: event missing timestamp")
	}
	var f float64
	if err := json.Unmarshal(aux.Timestamp, &f); err == nil {
		e.Timestamp = time.Unix(int64(f), int64((f-float64(int64(f)))*1e9)).UTC().Format(time.RFC3339Nano)
		return nil
	}
	var s string
	if err := json.Unmarshal(aux.Timestamp, &s); err == nil {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			t, err = time.Parse(time.RFC3339, s)
		}
		if err != nil {
			return fmt.Errorf("awstream: timestamp %q not parseable: %w", s, err)
		}
		e.Timestamp = t.UTC().Format(time.RFC3339Nano)
		return nil
	}
	return fmt.Errorf("awstream: timestamp %s is neither float nor string", string(aux.Timestamp))
}

func (c *Client) FetchEvents(ctx context.Context, bucketID string, start, end time.Time, limit int) ([]Event, int, error) {
	if bucketID == "" {
		return nil, 0, fmt.Errorf("awstream: FetchEvents: empty bucketID")
	}
	q := url.Values{}
	if !start.IsZero() {
		q.Set("start", start.UTC().Format(time.RFC3339Nano))
	}
	if !end.IsZero() {
		q.Set("end", end.UTC().Format(time.RFC3339Nano))
	}
	if limit > 0 {
		q.Set("limit", fmt.Sprintf("%d", limit))
	}
	var raw []json.RawMessage
	if err := c.get(ctx, fmt.Sprintf("/api/0/buckets/%s/events", url.PathEscape(bucketID)), q, &raw); err != nil {
		return nil, 0, err
	}
	if raw == nil {
		return nil, 0, fmt.Errorf("awstream: expected bucket event array")
	}
	events := make([]Event, 0, len(raw))
	skipped := 0
	for _, item := range raw {
		var event Event
		if err := json.Unmarshal(item, &event); err != nil {
			skipped++
			continue
		}
		events = append(events, event)
	}
	return events, skipped, nil
}
