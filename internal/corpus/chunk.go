package corpus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"compound/internal/home"
	"compound/internal/sourceobs"
)

type Chunk struct {
	ID        string `json:"id"`
	ItemID    string `json:"item_id"`
	Ordinal   int    `json:"ordinal"`
	Section   string `json:"section,omitempty"`
	Prefix    string `json:"prefix"`
	Text      string `json:"text"`
	EmbedText string `json:"embed_text"`
	ChunkHash string `json:"chunk_hash"`
}

func ChunkItem(item sourceobs.SourceManifestItem, body string, cfg ChunkConfig) ([]Chunk, error) {
	return chunkItemContext(context.Background(), item, body, cfg)
}
func chunkItemContext(ctx context.Context, item sourceobs.SourceManifestItem, body string, cfg ChunkConfig) ([]Chunk, error) {
	cfg, err := cfg.withDefaults()
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(item.SourceKind, "_transcript_v1") {
		body, err = conversationTextContext(ctx, strings.TrimSuffix(item.SourceKind, "_transcript_v1"), body)
		if err != nil {
			return nil, err
		}
	}
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	units := splitStructureUnits(body)
	base := packUnits(units, cfg.Size)
	if len(base) == 0 && strings.TrimSpace(body) != "" {
		base = []chunkDraft{{text: trimToRuneBoundary(body), section: ""}}
	}
	var chunks []Chunk
	for i, draft := range base {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		text := draft.text
		if i > 0 && cfg.Overlap > 0 {
			overlap := tailRunes(base[i-1].text, cfg.Overlap)
			if overlap != "" {
				text = overlap + "\n\n" + text
				if runeLen(text) > cfg.Size {
					text = tailRunes(text, cfg.Size)
				}
			}
		}
		prefix := buildPrefix(item, draft.section)
		embedText := prefix + " " + text
		sum := sha256.Sum256([]byte(embedText))
		chunks = append(chunks, Chunk{
			ID:        fmt.Sprintf("%s#%d", item.ID, i),
			ItemID:    item.ID,
			Ordinal:   i,
			Section:   draft.section,
			Prefix:    prefix,
			Text:      text,
			EmbedText: embedText,
			ChunkHash: "sha256:" + hex.EncodeToString(sum[:]),
		})
	}
	return chunks, nil
}

type structureUnit struct {
	text    string
	section string
}

type chunkDraft struct {
	text    string
	section string
}

func splitStructureUnits(body string) []structureUnit {
	parts := strings.Split(body, "\n\n")
	var out []structureUnit
	headingPath := ""
	turn := 0
	for _, part := range parts {
		text := strings.TrimSpace(part)
		if text == "" {
			continue
		}
		section := headingPath
		if heading := markdownHeading(text); heading != "" {
			headingPath = heading
			section = headingPath
		}
		if isTurn(text) {
			section = fmt.Sprintf("turn:%d", turn)
			turn++
		}
		out = append(out, structureUnit{text: text, section: section})
	}
	return out
}

func markdownHeading(text string) string {
	first := strings.TrimSpace(strings.Split(text, "\n")[0])
	if !strings.HasPrefix(first, "#") {
		return ""
	}
	level := 0
	for _, r := range first {
		if r != '#' {
			break
		}
		level++
	}
	if level == 0 || level > 6 || len(first) <= level || first[level] != ' ' {
		return ""
	}
	return truncateRunes(strings.TrimSpace(first[level:]), 80)
}

func isTurn(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	return strings.HasPrefix(lower, "user:") ||
		strings.HasPrefix(lower, "assistant:") ||
		strings.HasPrefix(lower, "system:") ||
		strings.HasPrefix(lower, "turn ")
}

func packUnits(units []structureUnit, size int) []chunkDraft {
	var out []chunkDraft
	var current chunkDraft
	flush := func() {
		if strings.TrimSpace(current.text) == "" {
			return
		}
		out = append(out, current)
		current = chunkDraft{}
	}
	for _, unit := range units {
		pieces := hardSplit(unit.text, size)
		for _, piece := range pieces {
			if strings.TrimSpace(piece) == "" {
				continue
			}
			if current.text == "" {
				current = chunkDraft{text: piece, section: unit.section}
				continue
			}
			joined := current.text + "\n\n" + piece
			if runeLen(joined) <= size {
				current.text = joined
				if current.section == "" {
					current.section = unit.section
				}
				continue
			}
			flush()
			current = chunkDraft{text: piece, section: unit.section}
		}
	}
	flush()
	return out
}

func hardSplit(text string, size int) []string {
	if runeLen(text) <= size {
		return []string{text}
	}
	runes := []rune(text)
	var out []string
	for start := 0; start < len(runes); start += size {
		end := start + size
		if end > len(runes) {
			end = len(runes)
		}
		out = append(out, strings.TrimSpace(string(runes[start:end])))
	}
	return out
}

func buildPrefix(item sourceobs.SourceManifestItem, section string) string {
	sourceKind := truncateRunes(strings.TrimSpace(item.SourceKind), 40)
	title := strings.TrimSpace(item.PageSlug)
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(item.SourceRef), filepath.Ext(item.SourceRef))
	}
	title = truncateRunes(title, 120)
	section = truncateRunes(strings.TrimSpace(section), 80)
	entities := prefixEntities(item.CompoundEntityRefs)
	fields := []string{sourceKind, title, section, entities}
	prefix := prefixFromFields(fields)
	if runeLen(prefix) <= 240 {
		return prefix
	}
	for _, idx := range []int{3, 2, 1} {
		if fields[idx] == "" {
			continue
		}
		fields[idx] = "…"
		prefix = prefixFromFields(fields)
		if runeLen(prefix) <= 240 {
			return prefix
		}
		fields[idx] = ""
		prefix = prefixFromFields(fields)
		if runeLen(prefix) <= 240 {
			return prefix
		}
	}
	return truncateRunes(prefix, 240)
}

func prefixEntities(values []string) string {
	seen := map[string]bool{}
	var entities []string
	for _, value := range values {
		value = truncateRunes(strings.TrimSpace(value), 40)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		entities = append(entities, value)
	}
	sort.Strings(entities)
	if len(entities) > 5 {
		entities = entities[:5]
	}
	return strings.Join(entities, ", ")
}

func prefixFromFields(fields []string) string {
	var parts []string
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field != "" {
			parts = append(parts, field)
		}
	}
	if len(parts) == 0 {
		return "[]"
	}
	return "[" + strings.Join(parts, " · ") + "]"
}

func truncateRunes(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 || runeLen(value) <= limit {
		return value
	}
	runes := []rune(value)
	if limit == 1 {
		return "…"
	}
	return string(runes[:limit-1]) + "…"
}

func tailRunes(value string, n int) string {
	if n <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= n {
		return value
	}
	return string(runes[len(runes)-n:])
}

func runeLen(value string) int {
	return utf8.RuneCountInString(value)
}

func trimToRuneBoundary(value string) string {
	if utf8.ValidString(value) {
		return value
	}
	return string([]rune(value))
}

type ChunkTextStatus string

const (
	ChunkTextOK                ChunkTextStatus = "ok"
	ChunkTextStaleSource       ChunkTextStatus = "stale_source"
	ChunkTextSuppressedPrivate ChunkTextStatus = "suppressed_private"
	ChunkTextSourceUnavailable ChunkTextStatus = "source_unavailable"
	ChunkTextStaleIndex        ChunkTextStatus = "stale_index"
)

type ResolvedChunkText struct {
	Status ChunkTextStatus
	Text   string
}

func ResolveChunkText(homePath string, manifest Manifest, chunkID string, includeText bool, lanes ...LaneConfig) (ResolvedChunkText, error) {
	itemID, ordinal, err := splitChunkID(chunkID)
	if err != nil {
		return ResolvedChunkText{}, err
	}
	item, ok := findManifestItem(manifest, itemID)
	if !ok {
		return ResolvedChunkText{}, fmt.Errorf("corpus chunk text: item %q not found in manifest", itemID)
	}
	if strings.TrimSpace(manifest.PrefixSchemaVersion) != PrefixSchemaVersion {
		return ResolvedChunkText{Status: ChunkTextStaleIndex}, nil
	}
	if len(lanes) > 1 {
		return ResolvedChunkText{}, fmt.Errorf("corpus chunk text: at most one lane config may be supplied")
	}
	governed := strings.EqualFold(strings.TrimSpace(item.BodyPolicy), "owned_snapshot")
	if len(lanes) == 1 {
		lane, err := ValidateLaneConfig(lanes[0])
		if err != nil {
			return ResolvedChunkText{}, err
		}
		if err := validateCurrentItemAccess(lane, item); err != nil {
			return ResolvedChunkText{}, fmt.Errorf("corpus chunk text: %w", err)
		}
		governed = itemAccessIsGoverned(lane, item)
	}
	if governed {
		switch strings.ToLower(strings.TrimSpace(item.Privacy)) {
		case "private":
			if !includeText {
				return ResolvedChunkText{Status: ChunkTextSuppressedPrivate}, nil
			}
		case "public":
		default:
			return ResolvedChunkText{}, fmt.Errorf("corpus chunk text: item %q has malformed privacy field (must be public or private, got %q)", itemID, strings.TrimSpace(item.Privacy))
		}
	}
	raw, status, err := readItemBodyBytes(homePath, item)
	if err != nil {
		return ResolvedChunkText{}, err
	}
	if status != ChunkTextOK {
		return ResolvedChunkText{Status: status}, nil
	}
	chunks, err := ChunkItem(item, string(raw), manifest.Chunk)
	if err != nil {
		return ResolvedChunkText{}, fmt.Errorf("corpus chunk text: rechunk item %q: %w", itemID, err)
	}
	if ordinal < 0 || ordinal >= len(chunks) {
		return ResolvedChunkText{}, fmt.Errorf("corpus chunk text: ordinal %d out of range for item %q (chunks=%d)", ordinal, itemID, len(chunks))
	}
	if strings.EqualFold(strings.TrimSpace(item.Privacy), "private") && !includeText {
		return ResolvedChunkText{Status: ChunkTextSuppressedPrivate}, nil
	}
	return ResolvedChunkText{Status: ChunkTextOK, Text: chunks[ordinal].Text}, nil
}

var readSourceInPlaceBody = os.ReadFile

func readItemBodyBytes(homePath string, item sourceobs.SourceManifestItem) ([]byte, ChunkTextStatus, error) {
	switch strings.TrimSpace(item.BodyPolicy) {
	case "source_in_place":
		if strings.TrimSpace(item.SourceRef) == "" {
			return nil, ChunkTextSourceUnavailable, nil
		}
		raw, err := readSourceInPlaceBody(item.SourceRef)
		if err != nil {
			return nil, ChunkTextSourceUnavailable, nil
		}
		if status := matchRecordedBodyHash(item, raw); status != ChunkTextOK {
			return nil, status, nil
		}
		return raw, ChunkTextOK, nil
	case "owned_snapshot":
		if strings.TrimSpace(item.BodyRef) == "" {
			return nil, ChunkTextSourceUnavailable, fmt.Errorf("corpus owned body: item %s missing body_ref", item.ID)
		}
		if strings.TrimSpace(homePath) == "" {
			return nil, ChunkTextSourceUnavailable, fmt.Errorf("corpus owned body: item %s requires COMPOUND_HOME", item.ID)
		}
		store, err := home.NewArtifactStore(homePath)
		if err != nil {
			return nil, ChunkTextSourceUnavailable, fmt.Errorf("corpus owned body: item %s artifact store: %w", item.ID, err)
		}
		raw, err := store.Get(item.BodyRef)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || os.IsNotExist(err) {
				return nil, ChunkTextSourceUnavailable, nil
			}
			return nil, ChunkTextStaleSource, nil
		}
		if item.BodyBytes > 0 && int64(len(raw)) != item.BodyBytes {
			return nil, ChunkTextStaleSource, nil
		}
		if status := matchRecordedBodyHash(item, raw); status != ChunkTextOK {
			return nil, status, nil
		}
		return raw, ChunkTextOK, nil
	default:
		return nil, ChunkTextSourceUnavailable, fmt.Errorf("corpus body: item %s unknown body_policy %q", item.ID, item.BodyPolicy)
	}
}

func matchRecordedBodyHash(item sourceobs.SourceManifestItem, raw []byte) ChunkTextStatus {
	expected := strings.TrimSpace(item.FileHash)
	if expected == "" {
		return ChunkTextStaleSource
	}
	sum := sha256.Sum256(raw)
	live := "sha256:" + hex.EncodeToString(sum[:])
	if live != expected {
		return ChunkTextStaleSource
	}
	return ChunkTextOK
}

func splitChunkID(chunkID string) (string, int, error) {
	idx := strings.LastIndex(chunkID, "#")
	if idx <= 0 || idx == len(chunkID)-1 {
		return "", 0, fmt.Errorf("corpus chunk text: malformed chunk id %q", chunkID)
	}
	ordinal, err := strconv.Atoi(chunkID[idx+1:])
	if err != nil || ordinal < 0 {
		return "", 0, fmt.Errorf("corpus chunk text: malformed chunk ordinal in %q", chunkID)
	}
	return chunkID[:idx], ordinal, nil
}

func findManifestItem(manifest Manifest, itemID string) (sourceobs.SourceManifestItem, bool) {
	for _, item := range manifest.Items {
		if item.ID == itemID {
			return item, true
		}
	}
	return sourceobs.SourceManifestItem{}, false
}
