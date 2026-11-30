// The brief's meaning index. Item vectors (notes, lessons, decisions,
// standing rules) are computed ahead of time by RefreshMeaningIndex and kept
// in one index file; it embeds only items whose text changed and rewrites
// the file only when something changed. At session start the brief spends at most one
// query vector, started early (StartMeaningQuery) and waited on for a fixed budget
// (MeaningQuery.Wait), so a slow or stopped embedder costs the brief no more than
// that budget and the brief falls back to word matching.
//
// The embedder is any OpenAI-compatible embeddings endpoint named in the
// `meaning:` section of config/memory-notes.yaml; with no section the
// feature is off.
package contract

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"compound/internal/breadth"
)

// MeaningIndexRelPath is the vector index file under COMPOUND_HOME.
const MeaningIndexRelPath = "indexes/brief-meaning.idx"

const (
	meaningIndexSchema      = "compound.brief-meaning.v1"
	meaningDefaultBudget    = 300 * time.Millisecond
	meaningMaxBudget        = 5 * time.Second
	meaningRefreshBatch     = 32
	meaningRefreshTimeout   = 120 * time.Second
	meaningQueryTimeout     = 60 * time.Second
	meaningMaxHeaderBytes   = 64 << 20
	meaningMaxIndexItems    = 200000
	meaningMaxKeyFileBytes  = 4096
	meaningMaxQueryRunes    = 2000
	meaningMaxItemTextRunes = 2000
)

// ErrMeaningSlow is returned by MeaningQuery.Wait when the query vector did not arrive
// within the budget.
var ErrMeaningSlow = errors.New("embedder did not answer within the time budget")

// MeaningConfig is the `meaning:` section of config/memory-notes.yaml.
type MeaningConfig struct {
	// Provider is "openai" (any OpenAI-compatible server) or "ollama".
	Provider string `yaml:"provider"`
	BaseURL  string `yaml:"base_url"`
	Model    string `yaml:"model"`
	// APIKeyFile, when set, is a file holding the bearer key. Absolute, or
	// relative to the home directory with a leading "~/".
	APIKeyFile string `yaml:"api_key_file"`
	// QueryPrefix and DocPrefix are the model's task prefixes (some
	// embedding models expect different text before a query and a document).
	QueryPrefix string `yaml:"query_prefix"`
	DocPrefix   string `yaml:"doc_prefix"`
	// BudgetMS is how long the brief waits for the query vector once the
	// rest of the brief is ready. Default 300; capped at 5000.
	BudgetMS int `yaml:"budget_ms"`
}

// Enabled reports whether an embedder is configured.
func (c MeaningConfig) Enabled() bool {
	return strings.TrimSpace(c.BaseURL) != "" && strings.TrimSpace(c.Model) != ""
}

// Budget is the wait budget for the query vector.
func (c MeaningConfig) Budget() time.Duration {
	if c.BudgetMS <= 0 {
		return meaningDefaultBudget
	}
	d := time.Duration(c.BudgetMS) * time.Millisecond
	if d > meaningMaxBudget {
		return meaningMaxBudget
	}
	return d
}

// Identity names the model and the document prefix: vectors made under a
// different identity are never compared with this one's. The server
// address is not part of it: the same model behind another address makes
// the same vectors.
func (c MeaningConfig) Identity() string {
	return strings.TrimSpace(c.Model) + "|" + c.DocPrefix
}

func (c MeaningConfig) embedder(timeout time.Duration) (breadth.EmbedderAdapter, error) {
	return c.embedderWith(timeout, nil)
}

func (c MeaningConfig) embedderWith(timeout time.Duration, client *http.Client) (breadth.EmbedderAdapter, error) {
	key := ""
	if path := strings.TrimSpace(c.APIKeyFile); path != "" {
		if strings.HasPrefix(path, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			path = filepath.Join(home, path[2:])
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("meaning api key file: %w", err)
		}
		data, err := io.ReadAll(io.LimitReader(f, meaningMaxKeyFileBytes))
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("meaning api key file: %w", err)
		}
		key = strings.TrimSpace(string(data))
	}
	provider := strings.TrimSpace(c.Provider)
	if provider == "" {
		provider = "openai"
	}
	return breadth.NewOpenAICompatEmbedder(breadth.OpenAICompatEmbedderConfig{
		Provider:   provider,
		Model:      strings.TrimSpace(c.Model),
		BaseURL:    strings.TrimSpace(c.BaseURL),
		APIKey:     key,
		Batch:      meaningRefreshBatch,
		Timeout:    timeout,
		HTTPClient: client,
	})
}

// MeaningItem is one thing the brief can serve: a stable key and the text whose
// meaning is embedded.
type MeaningItem struct {
	Key  string
	Text string
}

// MeaningItemHash fingerprints an item's text under the config identity. A changed
// text or model gives a new hash, so RefreshMeaningIndex re-embeds exactly those items.
func MeaningItemHash(c MeaningConfig, text string) string {
	h := sha256.New()
	_, _ = io.WriteString(h, c.Identity())
	_, _ = h.Write([]byte{0})
	_, _ = io.WriteString(h, clipMeaningRunes(text, meaningMaxItemTextRunes))
	return hex.EncodeToString(h.Sum(nil))[:24]
}

type meaningIndexHeader struct {
	Schema    string             `json:"schema"`
	Identity  string             `json:"identity"`
	Dims      int                `json:"dims"`
	UpdatedAt string             `json:"updated_at"`
	Items     []meaningIndexItem `json:"items"`
}

type meaningIndexItem struct {
	Key  string `json:"key"`
	Hash string `json:"hash"`
}

// MeaningIndex is the loaded vector index. Vectors are unit length, so a dot
// product is the cosine similarity.
type MeaningIndex struct {
	Identity  string
	Dims      int
	UpdatedAt time.Time
	pos       map[string]int
	hashes    []string
	vecs      []float32
}

// Len is the number of vectors.
func (ix *MeaningIndex) Len() int {
	if ix == nil {
		return 0
	}
	return len(ix.hashes)
}

// Vector returns the item's vector, or nil when the index has none.
func (ix *MeaningIndex) Vector(key string) []float32 {
	if ix == nil {
		return nil
	}
	i, ok := ix.pos[key]
	if !ok {
		return nil
	}
	return ix.vecs[i*ix.Dims : (i+1)*ix.Dims]
}

// Similarity is the cosine similarity of the item with the query, and false
// when the index has no vector for the item or the sizes differ.
func (ix *MeaningIndex) Similarity(key string, query []float32) (float64, bool) {
	v := ix.Vector(key)
	if v == nil || len(v) != len(query) {
		return 0, false
	}
	return meaningDot(v, query), true
}

// meaningDot is the dot product of two vectors of equal length.
func meaningDot(a, b []float32) float64 {
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

// MeaningIndexPath is the index file for a home.
func MeaningIndexPath(home string) string {
	return filepath.Join(home, filepath.FromSlash(MeaningIndexRelPath))
}

// LoadMeaningIndex reads the index file. A missing file returns (nil, nil).
func LoadMeaningIndex(home string) (*MeaningIndex, error) {
	f, err := os.Open(MeaningIndexPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	line, err := readMeaningLine(r, meaningMaxHeaderBytes)
	if err != nil {
		return nil, fmt.Errorf("meaning index header: %w", err)
	}
	var head meaningIndexHeader
	if err := json.Unmarshal(line, &head); err != nil {
		return nil, fmt.Errorf("meaning index header: %w", err)
	}
	if head.Schema != meaningIndexSchema {
		return nil, fmt.Errorf("meaning index schema %q, want %q", head.Schema, meaningIndexSchema)
	}
	if head.Dims <= 0 || head.Dims > 65536 || len(head.Items) > meaningMaxIndexItems {
		return nil, fmt.Errorf("meaning index has %d items of %d dims", len(head.Items), head.Dims)
	}
	vecs := make([]float32, len(head.Items)*head.Dims)
	if err := binary.Read(r, binary.LittleEndian, vecs); err != nil {
		return nil, fmt.Errorf("meaning index vectors: %w", err)
	}
	ix := &MeaningIndex{Identity: head.Identity, Dims: head.Dims, pos: make(map[string]int, len(head.Items)), hashes: make([]string, len(head.Items)), vecs: vecs}
	if at, err := time.Parse(time.RFC3339, head.UpdatedAt); err == nil {
		ix.UpdatedAt = at
	}
	for i, it := range head.Items {
		ix.pos[it.Key] = i
		ix.hashes[i] = it.Hash
	}
	return ix, nil
}

func readMeaningLine(r *bufio.Reader, max int) ([]byte, error) {
	var out []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		out = append(out, chunk...)
		if len(out) > max {
			return nil, fmt.Errorf("line longer than %d bytes", max)
		}
		if !isPrefix {
			return out, nil
		}
	}
}

// MeaningRefreshStats says what one RefreshMeaningIndex did.
type MeaningRefreshStats struct {
	Items    int  `json:"items"`
	Reused   int  `json:"reused"`
	Embedded int  `json:"embedded"`
	Dropped  int  `json:"dropped"`
	Written  bool `json:"written"`
	Dims     int  `json:"dims"`
}

// RefreshMeaningIndex brings the index in line with items: it keeps the vector of every
// item whose hash is unchanged, embeds only new or changed items, drops
// items no longer present, and rewrites the file (atomically) only when
// something changed. An identity change (other model or prefix) re-embeds
// everything once.
func RefreshMeaningIndex(ctx context.Context, home string, c MeaningConfig, items []MeaningItem) (MeaningRefreshStats, error) {
	var stats MeaningRefreshStats
	if !c.Enabled() {
		return stats, errors.New("no meaning embedder configured (meaning: section of config/memory-notes.yaml)")
	}
	old, err := LoadMeaningIndex(home)
	if err != nil {
		// A broken index is rebuilt rather than trusted.
		old = nil
	}
	if old != nil && old.Identity != c.Identity() {
		old = nil
	}
	seen := map[string]bool{}
	var keep []MeaningItem
	for _, it := range items {
		if it.Key == "" || seen[it.Key] || strings.TrimSpace(it.Text) == "" {
			continue
		}
		seen[it.Key] = true
		keep = append(keep, it)
	}
	sort.Slice(keep, func(i, j int) bool { return keep[i].Key < keep[j].Key })
	stats.Items = len(keep)
	hashes := make([]string, len(keep))
	vectors := make([][]float32, len(keep))
	var todo []int
	for i, it := range keep {
		hashes[i] = MeaningItemHash(c, it.Text)
		if old != nil {
			if p, ok := old.pos[it.Key]; ok && old.hashes[p] == hashes[i] {
				vectors[i] = old.vecs[p*old.Dims : (p+1)*old.Dims]
				stats.Reused++
				continue
			}
		}
		todo = append(todo, i)
	}
	if old != nil {
		for key := range old.pos {
			if !seen[key] {
				stats.Dropped++
			}
		}
	}
	dims := 0
	if old != nil {
		dims = old.Dims
	}
	if len(todo) > 0 {
		var client *http.Client
		for _, i := range todo {
			if strings.HasPrefix(keep[i].Key, meaningKeyKnowledge) {
				client = loopbackOnlyClient(meaningRefreshTimeout)
				break
			}
		}
		emb, err := c.embedderWith(meaningRefreshTimeout, client)
		if err != nil {
			return stats, err
		}
		for start := 0; start < len(todo); start += meaningRefreshBatch {
			end := start + meaningRefreshBatch
			if end > len(todo) {
				end = len(todo)
			}
			texts := make([]string, 0, end-start)
			for _, i := range todo[start:end] {
				texts = append(texts, c.DocPrefix+clipMeaningRunes(keep[i].Text, meaningMaxItemTextRunes))
			}
			got, err := emb.Embed(ctx, texts)
			if err != nil {
				return stats, fmt.Errorf("embed %d items: %w", len(texts), err)
			}
			for k, i := range todo[start:end] {
				if dims == 0 {
					dims = len(got[k])
				}
				if len(got[k]) != dims {
					return stats, fmt.Errorf("embedding has %d dims, index has %d", len(got[k]), dims)
				}
				vectors[i] = got[k]
				stats.Embedded++
			}
		}
	}
	stats.Dims = dims
	if stats.Embedded == 0 && stats.Dropped == 0 && old != nil && old.Len() == len(keep) {
		return stats, nil
	}
	if dims == 0 {
		return stats, nil
	}
	head := meaningIndexHeader{Schema: meaningIndexSchema, Identity: c.Identity(), Dims: dims, UpdatedAt: time.Now().UTC().Format(time.RFC3339), Items: make([]meaningIndexItem, len(keep))}
	flat := make([]float32, 0, len(keep)*dims)
	for i, it := range keep {
		head.Items[i] = meaningIndexItem{Key: it.Key, Hash: hashes[i]}
		flat = append(flat, vectors[i]...)
	}
	if err := writeMeaningIndex(MeaningIndexPath(home), head, flat); err != nil {
		return stats, err
	}
	stats.Written = true
	return stats, nil
}

func writeMeaningIndex(path string, head meaningIndexHeader, flat []float32) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".brief-meaning-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			_ = os.Remove(tmpName)
		}
	}()
	w := bufio.NewWriterSize(tmp, 1<<20)
	raw, err := json.Marshal(head)
	if err != nil {
		tmp.Close()
		return err
	}
	if _, err := w.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, flat); err != nil {
		tmp.Close()
		return err
	}
	if err := w.Flush(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	tmpName = ""
	return nil
}

// MeaningQuery is a query vector being computed.
type MeaningQuery struct {
	started time.Time
	done    chan struct{}
	vec     []float32
	err     error
}

// StartMeaningQuery starts embedding the query now, in the background, so the
// request overlaps the rest of the session-start work. It never blocks.
func StartMeaningQuery(c MeaningConfig, text string) *MeaningQuery {
	p := &MeaningQuery{started: time.Now(), done: make(chan struct{})}
	if !c.Enabled() || strings.TrimSpace(text) == "" {
		p.err = errors.New("no meaning embedder configured")
		close(p.done)
		return p
	}
	go func() {
		defer close(p.done)
		emb, err := c.embedder(meaningQueryTimeout)
		if err != nil {
			p.err = err
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), meaningQueryTimeout)
		defer cancel()
		got, err := emb.Embed(ctx, []string{c.QueryPrefix + clipMeaningRunes(text, meaningMaxQueryRunes)})
		if err != nil {
			p.err = err
			return
		}
		if len(got) != 1 || len(got[0]) == 0 {
			p.err = errors.New("embedder returned no vector")
			return
		}
		p.vec = got[0]
	}()
	return p
}

// Wait returns the query vector, waiting at most budget from now. It returns
// ErrMeaningSlow when the vector has not arrived by then.
func (p *MeaningQuery) Wait(budget time.Duration) ([]float32, error) {
	if p == nil {
		return nil, errors.New("no meaning query started")
	}
	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case <-p.done:
		return p.vec, p.err
	case <-timer.C:
		return nil, ErrMeaningSlow
	}
}

// meaningStats summarizes cosine similarities: mean and standard deviation.
func meaningStats(values []float64) (mean, sd float64) {
	if len(values) == 0 {
		return 0, 0
	}
	for _, v := range values {
		mean += v
	}
	mean /= float64(len(values))
	for _, v := range values {
		sd += (v - mean) * (v - mean)
	}
	sd = math.Sqrt(sd / float64(len(values)))
	return mean, sd
}

func clipMeaningRunes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	n := 0
	for i := range s {
		if n == max {
			return s[:i]
		}
		n++
	}
	return s
}
