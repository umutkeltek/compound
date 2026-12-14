package corpus

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"compound/internal/mem"
	"compound/internal/sourceobs"
)

type QueryReport struct {
	SchemaVersion    string     `json:"schema_version"`
	Lane             string     `json:"lane"`
	Query            string     `json:"query"`
	EmbedderIdentity string     `json:"embedder_identity"`
	Hits             []QueryHit `json:"hits"`
	Cards            []string   `json:"cards"`
}

type QueryHit struct {
	ItemID     string          `json:"item_id"`
	ChunkID    string          `json:"chunk_id"`
	SourceKind string          `json:"source_kind,omitempty"`
	Title      string          `json:"title,omitempty"`
	Score      float64         `json:"score"`
	Text       string          `json:"text,omitempty"`
	TextStatus string          `json:"text_status"`
	Neighbors  []QueryNeighbor `json:"neighbors,omitempty"`
}

type QueryNeighbor struct {
	ChunkID    string `json:"chunk_id"`
	Ordinal    int    `json:"ordinal"`
	Text       string `json:"text,omitempty"`
	TextStatus string `json:"text_status"`
}

const MaxNeighborRadius = 5

type QueryOptions struct {
	IncludeText    bool
	IncludeHistory bool
	NeighborRadius int
}

func (opts QueryOptions) validate() error {
	if opts.NeighborRadius < 0 {
		return fmt.Errorf("corpus query: neighbor radius %d is negative", opts.NeighborRadius)
	}
	if opts.NeighborRadius > MaxNeighborRadius {
		return fmt.Errorf("corpus query: neighbor radius %d exceeds max %d", opts.NeighborRadius, MaxNeighborRadius)
	}
	return nil
}

var runCorpusEngineQuery = func(engine *mem.ProtocolEngine, text string, k int) ([]mem.Hit, error) {
	return engine.Query(text, mem.GateAll, nil, k)
}

func Query(ctx context.Context, homePath string, lane LaneConfig, embedder Embedder, text string, k int) (QueryReport, error) {
	return QueryWithOptions(ctx, homePath, lane, embedder, text, k, QueryOptions{})
}

func QueryWithOptions(ctx context.Context, homePath string, lane LaneConfig, embedder Embedder, text string, k int, opts QueryOptions) (QueryReport, error) {
	return queryWithOptions(ctx, homePath, lane, embedder, text, k, opts, true)
}

func queryWithOptions(ctx context.Context, homePath string, lane LaneConfig, embedder Embedder, text string, k int, opts QueryOptions, resolveText bool) (QueryReport, error) {
	if err := ctx.Err(); err != nil {
		return QueryReport{}, err
	}
	lane, err := ValidateLaneConfig(lane)
	if err != nil {
		return QueryReport{}, err
	}
	if err := validateEmbedder(lane, embedder); err != nil {
		return QueryReport{}, err
	}
	if err := opts.validate(); err != nil {
		return QueryReport{}, err
	}
	manifest, err := validateQueryItemAccess(homePath, lane)
	if err != nil {
		return QueryReport{}, err
	}
	if err := checkIndexModelDigest(IndexDir(homePath, lane), lane, manifest, false, true); err != nil {
		return QueryReport{}, err
	}
	transport := NewIndexTransport(homePath, lane, embedder)
	transport.ctx = ctx
	transport.manifest = &manifest
	transport.includeHistory = opts.IncludeHistory
	engine := mem.NewProtocolEngine(transport, lane.Embedder.Identity())
	defer engine.Close()
	hits, err := runCorpusEngineQuery(engine, text, k)
	if err != nil && transport.modelErr != nil {
		err = transport.modelErr
	}
	if cancelErr := ctx.Err(); cancelErr != nil {
		return QueryReport{}, cancelErr
	}
	if err != nil {
		return QueryReport{}, err
	}
	meta := metaFromManifest(manifest)
	report := QueryReport{
		SchemaVersion:    ManifestSchemaVersion,
		Lane:             lane.Lane,
		Query:            text,
		EmbedderIdentity: lane.Embedder.Identity(),
		Cards:            []string{},
	}
	for _, hit := range hits {
		info := meta[hit.ClaimID]
		qh := QueryHit{
			ItemID:     info.itemID,
			ChunkID:    hit.ClaimID,
			SourceKind: info.sourceKind,
			Title:      info.title,
			Score:      hit.Score,
		}
		if resolveText {
			qh, err = resolveQueryHitText(ctx, homePath, manifest, lane, opts, qh)
			if err != nil {
				return QueryReport{}, err
			}
		}
		report.Hits = append(report.Hits, qh)
	}
	return report, nil
}

func resolveQueryHitText(ctx context.Context, homePath string, manifest Manifest, lane LaneConfig, opts QueryOptions, hit QueryHit) (QueryHit, error) {
	if err := ctx.Err(); err != nil {
		return QueryHit{}, err
	}
	resolved, err := ResolveChunkText(homePath, manifest, hit.ChunkID, opts.IncludeText, lane)
	if err != nil {
		return QueryHit{}, fmt.Errorf("resolve chunk text for %s: %w", hit.ChunkID, err)
	}
	hit.Text, hit.TextStatus = resolved.Text, string(resolved.Status)
	if opts.NeighborRadius > 0 {
		hit.Neighbors, err = expandNeighbors(homePath, manifest, lane, opts.IncludeText, hit.ChunkID, opts.NeighborRadius)
		if err != nil {
			return QueryHit{}, fmt.Errorf("resolve neighbors for %s: %w", hit.ChunkID, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return QueryHit{}, err
	}
	return hit, nil
}

func expandNeighbors(homePath string, manifest Manifest, lane LaneConfig, includeText bool, anchorChunkID string, radius int) ([]QueryNeighbor, error) {
	itemID, ordinals, err := neighborOrdinalsFor(manifest, anchorChunkID, radius)
	if err != nil || len(ordinals) == 0 {
		return nil, err
	}
	out := make([]QueryNeighbor, 0, len(ordinals))
	for _, ordinal := range ordinals {
		candidate := buildChunkID(itemID, ordinal)
		resolved, err := ResolveChunkText(homePath, manifest, candidate, includeText, lane)
		if err != nil {
			return nil, err
		}
		if resolved.Status != ChunkTextOK {
			continue
		}
		out = append(out, QueryNeighbor{
			ChunkID:    candidate,
			Ordinal:    ordinal,
			Text:       resolved.Text,
			TextStatus: string(resolved.Status),
		})
	}
	return out, nil
}

func neighborOrdinalsFor(manifest Manifest, anchorChunkID string, radius int) (itemID string, ordinals []int, err error) {
	itemID, anchorOrdinal, err := splitChunkID(anchorChunkID)
	if err != nil {
		return "", nil, err
	}
	item, ok := findManifestItem(manifest, itemID)
	if !ok {
		return itemID, nil, nil
	}
	chunkCount := len(item.Chunks)
	if chunkCount == 0 {
		return itemID, nil, nil
	}
	if radius < 0 {
		radius = 0
	}
	low := anchorOrdinal - radius
	if low < 0 {
		low = 0
	}
	high := anchorOrdinal + radius + 1
	if high > chunkCount {
		high = chunkCount
	}
	for ordinal := low; ordinal < high; ordinal++ {
		if ordinal == anchorOrdinal {
			continue
		}
		ordinals = append(ordinals, ordinal)
	}
	return itemID, ordinals, nil
}

func buildChunkID(itemID string, ordinal int) string {
	return itemID + "#" + strconv.Itoa(ordinal)
}

func validateQueryItemAccess(homePath string, lane LaneConfig) (Manifest, error) {
	dir := IndexDir(homePath, lane)
	if err := checkIndexFolderReachable(dir); err != nil {
		return Manifest{}, err
	}
	indexed, err := readManifest(dir)
	if err != nil {
		return Manifest{}, err
	}
	for _, indexedItem := range indexed.Items {
		if !itemAccessIsGoverned(lane, indexedItem) {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(indexedItem.Privacy)) {
		case "public", "private":
		default:
			return Manifest{}, fmt.Errorf("%s item %q has malformed privacy field (must be public or private, got %q)", indexedItem.BodyPolicy, indexedItem.ID, strings.TrimSpace(indexedItem.Privacy))
		}
	}
	needsCurrent := false
	for _, indexedItem := range indexed.Items {
		if itemAccessIsGoverned(lane, indexedItem) {
			needsCurrent = true
			break
		}
	}
	if !needsCurrent {
		return indexed, nil
	}
	current, err := sourceobs.LoadSourceManifest(homePath, lane.SourceFamily)
	if err != nil {
		return Manifest{}, fmt.Errorf("corpus query: load current source manifest: %w", err)
	}
	currentByID := make(map[string]sourceobs.SourceManifestItem, len(current.Items))
	for _, item := range current.Items {
		currentByID[item.ID] = item
	}
	for i, indexedItem := range indexed.Items {
		governed := itemAccessIsGoverned(lane, indexedItem)
		currentItem, ok := currentByID[indexedItem.ID]
		if !ok {
			if governed {
				return Manifest{}, fmt.Errorf("corpus query: governed item %q is absent from current source manifest; privacy cannot be validated", indexedItem.ID)
			}
			continue
		}
		if !governed {
			continue
		}
		accessItem := currentItem
		accessItem.BodyPolicy = indexedItem.BodyPolicy
		if err := validateCurrentItemAccess(lane, accessItem); err != nil {
			return Manifest{}, fmt.Errorf("corpus query: %w", err)
		}
		indexed.Items[i].Privacy = currentItem.Privacy
		indexed.Items[i].VersionState = currentItem.VersionState
		indexed.Items[i].SupersededBy = currentItem.SupersededBy
	}
	return indexed, nil
}

type IndexTransport struct {
	ctx            context.Context
	manifest       *Manifest
	includeHistory bool
	homePath       string
	lane           LaneConfig
	embedder       Embedder
	loaded         *loadedIndex
	modelErr       error
}

type loadedIndex struct {
	identity IdentityFile
	manifest Manifest
	vectors  VectorFile
}

func NewIndexTransport(homePath string, lane LaneConfig, embedder Embedder) *IndexTransport {
	return &IndexTransport{ctx: context.Background(), homePath: homePath, lane: lane, embedder: embedder}
}

func (t *IndexTransport) RoundTrip(req mem.Request) (mem.Response, error) {
	resp := mem.Response{SchemaVersion: mem.ProtocolVersion, RequestID: req.RequestID}
	switch req.Op {
	case mem.OpCapabilities:
		loaded, err := t.load()
		if err != nil {
			resp.OK = false
			resp.Error = &mem.WireError{Code: mem.CodeEngineUnavailable, Message: err.Error()}
			return resp, nil
		}
		resp.OK = true
		resp.Name = "corpus-index"
		resp.Breadth = true
		resp.Ready = true
		resp.Embedder = loaded.identity.EmbedderIdentity
		return resp, nil
	case mem.OpQuery:
		loaded, err := t.load()
		if err != nil {
			resp.OK = false
			resp.Error = &mem.WireError{Code: mem.CodeEngineUnavailable, Message: err.Error()}
			return resp, nil
		}
		hits, err := t.query(loaded, req)
		if err != nil {
			resp.OK = false
			code := mem.CodeBadRequest
			if errors.Is(err, ErrModelChanged) || errors.Is(err, ErrModelMissing) {
				code = mem.CodeEmbedderMismatch
			}
			if errors.Is(err, mem.ErrEngineUnavailable) {
				code = mem.CodeEngineUnavailable
			}
			resp.Error = &mem.WireError{Code: code, Message: err.Error()}
			return resp, nil
		}
		resp.OK = true
		resp.Hits = hits
		return resp, nil
	default:
		resp.OK = false
		resp.Error = &mem.WireError{Code: mem.CodeBadRequest, Message: "unsupported corpus op " + req.Op}
		return resp, nil
	}
}

func (t *IndexTransport) Close() error { return nil }

func (t *IndexTransport) load() (*loadedIndex, error) {
	if t.loaded != nil {
		return t.loaded, nil
	}
	dir := IndexDir(t.homePath, t.lane)
	release, err := acquireShardRead(t.ctx, dir)
	if err != nil {
		return nil, err
	}
	defer release()
	identity, err := readIdentity(dir)
	if err != nil {
		return nil, err
	}
	manifest, err := readManifest(dir)
	if err != nil {
		return nil, err
	}
	if err := validateIndexModelDigest(t.lane, identity, manifest, true); err != nil {
		t.modelErr = err
		return nil, err
	}
	vectors, err := readVectorsSnapshot(dir, manifest)
	if err != nil {
		return nil, err
	}

	t.loaded = &loadedIndex{identity: identity, manifest: manifest, vectors: vectors}
	return t.loaded, nil
}

func (t *IndexTransport) query(index *loadedIndex, req mem.Request) ([]mem.Hit, error) {
	queryVectors, err := t.embedder.Embed(t.ctx, []string{req.Text})
	if err != nil {
		if errors.Is(err, ErrModelChanged) || errors.Is(err, ErrModelMissing) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", mem.ErrEngineUnavailable, err)
	}
	if len(queryVectors) != 1 {
		return nil, fmt.Errorf("query embedder returned %d vectors", len(queryVectors))
	}
	query, err := normalizeVector(queryVectors[0])
	if err != nil {
		return nil, err
	}
	allow := map[string]bool{}
	for _, id := range req.Allowlist {
		allow[id] = true
	}
	manifest := index.manifest
	if t.manifest != nil {
		manifest = *t.manifest
	}
	current := manifestChunkHashes(manifest)
	if !t.includeHistory {
		for _, item := range manifest.Items {
			if item.VersionState == "superseded" {
				for _, chunk := range item.Chunks {
					delete(current, buildChunkID(item.ID, chunk.Ordinal))
				}
			}
		}
	}
	var hits []mem.Hit
	for id, vec := range index.vectors.Vectors {
		if _, ok := current[id]; !ok {
			continue
		}
		if req.Gate != mem.GateAll && !allow[id] {
			continue
		}
		normalized, err := normalizeVector(vec)
		if err != nil {
			continue
		}
		if len(normalized) != len(query) {
			continue
		}
		hits = append(hits, mem.Hit{ClaimID: id, Score: cosine(query, normalized)})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score == hits[j].Score {
			return hits[i].ClaimID < hits[j].ClaimID
		}
		return hits[i].Score > hits[j].Score
	})
	if req.K > 0 && len(hits) > req.K {
		hits = hits[:req.K]
	}
	return hits, nil
}

func cosine(a, b []float32) float64 {
	sum := 0.0
	for i := range a {
		sum += float64(a[i] * b[i])
	}
	return sum
}

type chunkInfo struct {
	itemID     string
	sourceKind string
	title      string
	privacy    string
}

const (
	privateChunkTitle  = "(private source)"
	untitledChunkTitle = "(untitled source)"
)

func chunkTitle(pageSlug, sourceRef, privacy string) string {
	if title := strings.TrimSpace(pageSlug); title != "" {
		return title
	}
	if strings.EqualFold(strings.TrimSpace(privacy), "private") {
		return privateChunkTitle
	}
	base := filepath.Base(strings.TrimSpace(sourceRef))
	if base == "." || base == string(filepath.Separator) || strings.TrimSpace(base) == "" {
		return untitledChunkTitle
	}
	return base
}

func metaFromManifest(manifest Manifest) map[string]chunkInfo {
	out := map[string]chunkInfo{}
	for _, item := range manifest.Items {
		info := chunkInfo{
			itemID:     item.ID,
			sourceKind: item.SourceKind,
			privacy:    strings.ToLower(strings.TrimSpace(item.Privacy)),
		}
		info.title = chunkTitle(item.PageSlug, item.SourceRef, info.privacy)
		for _, chunk := range item.Chunks {
			out[fmt.Sprintf("%s#%d", item.ID, chunk.Ordinal)] = info
		}
	}
	return out
}
