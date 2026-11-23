package contract

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeMeaningEmbedder answers OpenAI-style embedding requests with a vector that
// depends only on the text, and counts every text it embeds.
type fakeMeaningEmbedder struct {
	mu    sync.Mutex
	texts []string
	delay func(text string) time.Duration
}

func (f *fakeMeaningEmbedder) handler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input []string `json:"input"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	type row struct {
		MeaningIndex int       `json:"index"`
		Embedding    []float32 `json:"embedding"`
	}
	var data []row
	for i, text := range req.Input {
		if f.delay != nil {
			if d := f.delay(text); d > 0 {
				select {
				case <-time.After(d):
				case <-r.Context().Done():
					return
				}
			}
		}
		f.mu.Lock()
		f.texts = append(f.texts, text)
		f.mu.Unlock()
		vec := make([]float32, 4)
		for j, c := range text {
			vec[j%4] += float32(c%7) + 1
		}
		data = append(data, row{MeaningIndex: i, Embedding: vec})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

func (f *fakeMeaningEmbedder) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.texts)
}

func meaningTestConfig(url string) MeaningConfig {
	return MeaningConfig{Provider: "openai", BaseURL: url + "/v1", Model: "fake-embed", DocPrefix: "doc: ", QueryPrefix: "query: "}
}

func TestRefreshEmbedsOnlyNewOrChangedItemsAndRewritesOnlyOnChange(t *testing.T) {
	fake := &fakeMeaningEmbedder{}
	srv := httptest.NewServer(http.HandlerFunc(fake.handler))
	defer srv.Close()
	home := t.TempDir()
	cfg := meaningTestConfig(srv.URL)
	items := []MeaningItem{{Key: "note:a", Text: "alpha note"}, {Key: "note:b", Text: "beta note"}, {Key: "rule:c", Text: "gamma rule"}}

	stats, err := RefreshMeaningIndex(context.Background(), home, cfg, items)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Embedded != 3 || !stats.Written || fake.count() != 3 {
		t.Fatalf("first refresh: %+v, embedded texts %d", stats, fake.count())
	}
	info, err := os.Stat(MeaningIndexPath(home))
	if err != nil {
		t.Fatal(err)
	}
	firstMod := info.ModTime()

	// Nothing changed: no embedding call and no rewrite.
	stats, err = RefreshMeaningIndex(context.Background(), home, cfg, items)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Embedded != 0 || stats.Reused != 3 || stats.Written || fake.count() != 3 {
		t.Fatalf("unchanged refresh must embed and write nothing: %+v, embedded texts %d", stats, fake.count())
	}
	if info, _ := os.Stat(MeaningIndexPath(home)); !info.ModTime().Equal(firstMod) {
		t.Fatal("unchanged refresh rewrote the index file")
	}

	// One text changed, one item removed: exactly one embedding.
	changed := []MeaningItem{{Key: "note:a", Text: "alpha note, edited"}, {Key: "rule:c", Text: "gamma rule"}}
	stats, err = RefreshMeaningIndex(context.Background(), home, cfg, changed)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Embedded != 1 || stats.Reused != 1 || stats.Dropped != 1 || !stats.Written || fake.count() != 4 {
		t.Fatalf("changed refresh: %+v, embedded texts %d", stats, fake.count())
	}
	ix, err := LoadMeaningIndex(home)
	if err != nil {
		t.Fatal(err)
	}
	if ix.Len() != 2 || ix.Vector("note:b") != nil || ix.Vector("note:a") == nil {
		t.Fatalf("index after change: len %d", ix.Len())
	}
	if got := fake.texts[3]; got != "doc: alpha note, edited" {
		t.Fatalf("documents carry the doc prefix: %q", got)
	}

	// Another model: everything is embedded again under the new identity.
	other := cfg
	other.Model = "fake-embed-2"
	stats, err = RefreshMeaningIndex(context.Background(), home, other, changed)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Embedded != 2 || stats.Reused != 0 {
		t.Fatalf("identity change must re-embed all: %+v", stats)
	}
	if ix, _ := LoadMeaningIndex(home); ix.Identity != other.Identity() {
		t.Fatalf("index identity %q", ix.Identity)
	}
}

func TestQueryWaitIsBoundedByTheBudget(t *testing.T) {
	fake := &fakeMeaningEmbedder{delay: func(text string) time.Duration {
		if strings.HasPrefix(text, "query: ") {
			return 3 * time.Second
		}
		return 0
	}}
	srv := httptest.NewServer(http.HandlerFunc(fake.handler))
	defer srv.Close()
	p := StartMeaningQuery(meaningTestConfig(srv.URL), "prepare the release")
	started := time.Now()
	vec, err := p.Wait(150 * time.Millisecond)
	elapsed := time.Since(started)
	if !errors.Is(err, ErrMeaningSlow) || vec != nil {
		t.Fatalf("slow embedder: vec %v err %v", vec, err)
	}
	if elapsed > time.Second {
		t.Fatalf("wait took %s, budget 150ms", elapsed)
	}
}

func TestQueryOnADeadPortFailsFastWithoutAVector(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	p := StartMeaningQuery(meaningTestConfig("http://"+addr), "prepare the release")
	vec, err := p.Wait(2 * time.Second)
	if err == nil || errors.Is(err, ErrMeaningSlow) || vec != nil {
		t.Fatalf("dead port must fail at once, not time out: vec %v err %v", vec, err)
	}
}

func TestQueryReturnsAVectorWithTheQueryPrefix(t *testing.T) {
	fake := &fakeMeaningEmbedder{}
	srv := httptest.NewServer(http.HandlerFunc(fake.handler))
	defer srv.Close()
	vec, err := StartMeaningQuery(meaningTestConfig(srv.URL), "prepare the release").Wait(5 * time.Second)
	if err != nil || len(vec) != 4 {
		t.Fatalf("vec %v err %v", vec, err)
	}
	if fake.texts[0] != "query: prepare the release" {
		t.Fatalf("query text %q", fake.texts[0])
	}
}

func TestNoConfigMeansOff(t *testing.T) {
	if (MeaningConfig{}).Enabled() {
		t.Fatal("empty config must be off")
	}
	if _, err := StartMeaningQuery(MeaningConfig{}, "x").Wait(time.Second); err == nil {
		t.Fatal("no embedder must give an error")
	}
	if _, err := RefreshMeaningIndex(context.Background(), t.TempDir(), MeaningConfig{}, nil); err == nil {
		t.Fatal("refresh without embedder must fail")
	}
	if (MeaningConfig{BudgetMS: 60000}).Budget() != meaningMaxBudget || (MeaningConfig{}).Budget() != meaningDefaultBudget {
		t.Fatal("budget bounds")
	}
}
