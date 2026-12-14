package corpus

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/sourceobs"
)

func seedOwnedSnapshotLane(t *testing.T, homePath, body string) ownedCorpusFixture {
	t.Helper()
	sourceDir := t.TempDir()
	sourcePath := filepath.Join(sourceDir, "owned-source.md")
	if err := os.WriteFile(sourcePath, []byte(body), 0o644); err != nil {
		t.Fatalf("write owned source: %v", err)
	}
	family := "owned_snapshot_fixture"
	now := time.Date(2026, 7, 25, 12, 0, 0, 0, time.UTC)
	manifest, err := sourceobs.BuildOwnedSourceManifest(homePath, family, []string{sourcePath}, now)
	if err != nil {
		t.Fatalf("build owned source manifest: %v", err)
	}
	if len(manifest.Items) != 1 {
		t.Fatalf("expected one owned manifest item, got %d", len(manifest.Items))
	}
	manifest.Items[0].ID = "item_owned"
	manifest.Items[0].SourceKind = "synthetic_dialogue"
	manifest.Items[0].PageSlug = "Owned Snapshot Fixture"
	manifest.Items[0].CorpusGeneration = "owned-gen"
	manifest.Items[0].Privacy = "public"
	if _, err := sourceobs.RecordSourceManifest(homePath, manifest); err != nil {
		t.Fatalf("record owned source manifest: %v", err)
	}
	lane := LaneConfig{
		Lane:         "owned-fixture",
		SourceFamily: family,
		Generation:   "owned-gen",
		Privacy:      "public",
		Embedder: EmbedderConfig{
			Provider: "local",
			Model:    "synthetic-embedder",
			Dims:     3,
			Bits:     "f32",
		},
		Chunk: ChunkConfig{Unit: "runes", Size: 256, Overlap: 16, Boundary: "structure"},
	}
	embedder := &fakeEmbedder{identity: lane.Embedder.Identity(), dim: lane.Embedder.Dims}
	if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("index owned lane: %v", err)
	}
	return ownedCorpusFixture{
		homePath:   homePath,
		sourcePath: sourcePath,
		body:       body,
		lane:       lane,
		embedder:   embedder,
		manifest:   manifest,
	}
}

func removeOwnedSource(t *testing.T, fixture ownedCorpusFixture) {
	t.Helper()
	if err := os.Remove(fixture.sourcePath); err != nil {
		t.Fatalf("remove owned source: %v", err)
	}
}

type ownedCorpusFixture struct {
	homePath   string
	sourcePath string
	body       string
	lane       LaneConfig
	embedder   *fakeEmbedder
	manifest   sourceobs.SourceManifest
}

func TestIndexOwnedSnapshotAfterOriginalDeleted(t *testing.T) {
	homePath := t.TempDir()
	body := "User: owned-body chunk alpha\n\nAssistant: owned-body chunk beta"
	fixture := seedOwnedSnapshotLane(t, homePath, body)
	removeOwnedSource(t, fixture)

	embedder := &fakeEmbedder{identity: fixture.lane.Embedder.Identity(), dim: fixture.lane.Embedder.Dims}
	report, err := Index(context.Background(), homePath, fixture.lane, embedder, IndexOptions{Rebuild: true})
	if err != nil {
		t.Fatalf("rebuild index after source deletion: %v", err)
	}
	if report.Items != 1 {
		t.Fatalf("report items = %d, want 1", report.Items)
	}
	if report.TotalChunks == 0 {
		t.Fatalf("report total chunks = 0, want >= 1")
	}
	if embedder.embedded == 0 {
		t.Fatalf("embedder received zero texts — owned bytes were not served")
	}

	dir := IndexDir(homePath, fixture.lane)
	manifest, err := readManifest(dir)
	if err != nil {
		t.Fatalf("read corpus manifest: %v", err)
	}
	wantRef := fixture.manifest.AuthorityRef
	if manifest.SourceManifestRef != wantRef {
		t.Fatalf("corpus manifest source_manifest_ref = %q, want %q", manifest.SourceManifestRef, wantRef)
	}
	identity, err := readIdentity(dir)
	if err != nil {
		t.Fatalf("read corpus identity: %v", err)
	}
	if identity.EmbedderIdentity != fixture.lane.Embedder.Identity() {
		t.Fatalf("corpus identity embedder = %q, want %q", identity.EmbedderIdentity, fixture.lane.Embedder.Identity())
	}

	sourceChunks, err := ChunkItem(fixture.manifest.Items[0], body, fixture.lane.Chunk)
	if err != nil {
		t.Fatalf("re-chunk owned body: %v", err)
	}
	if len(sourceChunks) != report.TotalChunks {
		t.Fatalf("chunks = %d, want %d (owned bytes must equal original body)", report.TotalChunks, len(sourceChunks))
	}
	if len(embedder.texts) != len(sourceChunks) {
		t.Fatalf("embedder texts = %d, want %d exact owned chunks", len(embedder.texts), len(sourceChunks))
	}
	hashes := manifestChunkHashes(manifest)
	for i, chunk := range sourceChunks {
		if embedder.texts[i] != chunk.EmbedText {
			t.Fatalf("embedder text[%d] = %q, want exact owned embed text %q", i, embedder.texts[i], chunk.EmbedText)
		}
		want := hashes[chunk.ID]
		if want == "" {
			t.Fatalf("corpus manifest missing chunk %s", chunk.ID)
		}
		if want != chunk.ChunkHash {
			t.Fatalf("chunk[%d] %s hash %s != direct-chunk hash %s (owned bytes diverged)", i, chunk.ID, want, chunk.ChunkHash)
		}
	}
}

func TestOwnedSnapshotIndexRefusesBodyBytesMismatch(t *testing.T) {
	homePath := t.TempDir()
	fixture := seedOwnedSnapshotLane(t, homePath, "User: owned-body chunk alpha")
	removeOwnedSource(t, fixture)

	fixture.manifest.Items[0].BodyBytes++
	if _, err := sourceobs.RecordSourceManifest(homePath, fixture.manifest); err != nil {
		t.Fatalf("re-record size-mismatched manifest: %v", err)
	}
	embedder := &fakeEmbedder{identity: fixture.lane.Embedder.Identity(), dim: fixture.lane.Embedder.Dims}
	if _, err := Index(context.Background(), homePath, fixture.lane, embedder, IndexOptions{Rebuild: true}); err == nil {
		t.Fatalf("indexing accepted positive BodyBytes mismatch")
	}
	if embedder.embedded != 0 {
		t.Fatalf("BodyBytes-mismatch index embedded %d texts, want 0", embedder.embedded)
	}
}

func TestOwnedSnapshotNonPositiveBodyBytesStaysCompatible(t *testing.T) {
	homePath := t.TempDir()
	fixture := seedOwnedSnapshotLane(t, homePath, "User: owned-body chunk alpha")
	removeOwnedSource(t, fixture)

	fixture.manifest.Items[0].BodyBytes = 0
	if _, err := sourceobs.RecordSourceManifest(homePath, fixture.manifest); err != nil {
		t.Fatalf("re-record zero-size-compatible manifest: %v", err)
	}
	embedder := &fakeEmbedder{identity: fixture.lane.Embedder.Identity(), dim: fixture.lane.Embedder.Dims}
	if _, err := Index(context.Background(), homePath, fixture.lane, embedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("index non-positive BodyBytes manifest: %v", err)
	}
	if embedder.embedded == 0 {
		t.Fatalf("non-positive BodyBytes compatibility path embedded zero texts")
	}
}

func TestOwnedSnapshotQueryRehydratesAfterOriginalDeleted(t *testing.T) {
	homePath := t.TempDir()
	body := "User: owned query chunk alpha"
	fixture := seedOwnedSnapshotLane(t, homePath, body)
	removeOwnedSource(t, fixture)

	report, err := Query(context.Background(), homePath, fixture.lane, fixture.embedder, "owned", 1)
	if err != nil {
		t.Fatalf("query after source deletion: %v", err)
	}
	if len(report.Hits) != 1 {
		t.Fatalf("query hits = %d, want 1", len(report.Hits))
	}
	hit := report.Hits[0]
	if hit.TextStatus != string(ChunkTextOK) {
		t.Fatalf("hit text status = %q, want %q", hit.TextStatus, ChunkTextOK)
	}
	if !strings.Contains(hit.Text, "owned query chunk alpha") {
		t.Fatalf("hit text = %q, want body fragment", hit.Text)
	}
}

func TestOwnedSnapshotMissingOrCorruptArtifactFailsClosed(t *testing.T) {
	const fallbackCanary = "FALLBACK-CANARY-do-not-emit"
	cases := []struct {
		name      string
		mutate    func(t *testing.T, artifactPath, sourcePath string)
		wantIndex bool
		wantQuery string
	}{
		{
			name: "missing",
			mutate: func(t *testing.T, artifactPath, sourcePath string) {
				t.Helper()
				if err := os.Remove(artifactPath); err != nil {
					t.Fatalf("remove artifact: %v", err)
				}
			},
			wantIndex: true,
			wantQuery: string(ChunkTextSourceUnavailable),
		},
		{
			name: "corrupt",
			mutate: func(t *testing.T, artifactPath, sourcePath string) {
				t.Helper()
				if err := os.WriteFile(artifactPath, []byte("corrupt"), 0o644); err != nil {
					t.Fatalf("rewrite artifact: %v", err)
				}
			},
			wantIndex: true,
			wantQuery: string(ChunkTextStaleSource),
		},
		{
			name: "source_still_readable",
			mutate: func(t *testing.T, artifactPath, sourcePath string) {
				t.Helper()
				if err := os.Remove(artifactPath); err != nil {
					t.Fatalf("remove artifact: %v", err)
				}
			},
			wantIndex: true,
			wantQuery: string(ChunkTextSourceUnavailable),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			homePath := t.TempDir()
			body := "User: owned chunk alpha\n\nAssistant: " + fallbackCanary + " should never leak."
			fixture := seedOwnedSnapshotLane(t, homePath, body)
			item := fixture.manifest.Items[0]
			hexDigest := strings.TrimPrefix(item.BodyRef, "artifact:sha256:")
			artifactPath := filepath.Join(homePath, "artifacts", "sha256", hexDigest)
			tc.mutate(t, artifactPath, fixture.sourcePath)

			embedder := &fakeEmbedder{identity: fixture.lane.Embedder.Identity(), dim: fixture.lane.Embedder.Dims}
			if _, indexErr := Index(context.Background(), homePath, fixture.lane, embedder, IndexOptions{Rebuild: true}); indexErr == nil {
				t.Fatalf("expected index error for %s artifact, got nil", tc.name)
			}

			report, err := Query(context.Background(), homePath, fixture.lane, fixture.embedder, "owned", 1)
			if err != nil {
				t.Fatalf("query after %s artifact: %v", tc.name, err)
			}
			if len(report.Hits) != 1 {
				t.Fatalf("query hits = %d, want 1", len(report.Hits))
			}
			hit := report.Hits[0]
			if hit.Text != "" {
				t.Fatalf("hit leaked text on %s artifact: %q", tc.name, hit.Text)
			}
			if hit.TextStatus != tc.wantQuery {
				t.Fatalf("hit text status = %q, want %q", hit.TextStatus, tc.wantQuery)
			}
		})
	}
}

func TestOwnedSnapshotBodyHashAndSizeMismatchFailClosed(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, item *sourceobs.SourceManifestItem, fixture ownedCorpusFixture)
		want   string
	}{
		{
			name: "wrong_size",
			mutate: func(t *testing.T, item *sourceobs.SourceManifestItem, fixture ownedCorpusFixture) {
				t.Helper()
				item.BodyBytes = item.BodyBytes + 1
			},
			want: string(ChunkTextStaleSource),
		},
		{
			name: "wrong_hash",
			mutate: func(t *testing.T, item *sourceobs.SourceManifestItem, fixture ownedCorpusFixture) {
				t.Helper()
				item.FileHash = "sha256:" + strings.Repeat("0", 64)
			},
			want: string(ChunkTextStaleSource),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			homePath := t.TempDir()
			body := "User: owned chunk alpha"
			fixture := seedOwnedSnapshotLane(t, homePath, body)
			removeOwnedSource(t, fixture)

			tc.mutate(t, &fixture.manifest.Items[0], fixture)
			dir := IndexDir(homePath, fixture.lane)
			corpusManifest, err := readManifest(dir)
			if err != nil {
				t.Fatalf("read corpus manifest: %v", err)
			}
			tc.mutate(t, &corpusManifest.Items[0], fixture)
			writeJSON(t, filepath.Join(dir, "manifest.json"), corpusManifest)

			report, err := Query(context.Background(), homePath, fixture.lane, fixture.embedder, "owned", 1)
			if err != nil {
				t.Fatalf("query after %s mutation: %v", tc.name, err)
			}
			if len(report.Hits) != 1 {
				t.Fatalf("query hits = %d, want 1", len(report.Hits))
			}
			hit := report.Hits[0]
			if hit.Text != "" {
				t.Fatalf("hit leaked text on %s manifest: %q", tc.name, hit.Text)
			}
			if hit.TextStatus != tc.want {
				t.Fatalf("hit text status = %q, want %q", hit.TextStatus, tc.want)
			}
		})
	}
}

func TestOwnedSnapshotIndexRefusesFileHashMismatch(t *testing.T) {
	homePath := t.TempDir()
	body := "User: owned-body chunk alpha\n\nAssistant: owned-body chunk beta"
	fixture := seedOwnedSnapshotLane(t, homePath, body)
	removeOwnedSource(t, fixture)

	preDir := IndexDir(homePath, fixture.lane)
	preEmbedder := &fakeEmbedder{identity: fixture.lane.Embedder.Identity(), dim: fixture.lane.Embedder.Dims}
	if _, err := Index(context.Background(), homePath, fixture.lane, preEmbedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("baseline reindex should succeed: %v", err)
	}
	preVectorCount := len(readVectorFile(t, filepath.Join(preDir, "vectors.json")).Vectors)

	fixture.manifest.Items[0].FileHash = "sha256:" + strings.Repeat("0", 64)
	if _, err := sourceobs.RecordSourceManifest(homePath, fixture.manifest); err != nil {
		t.Fatalf("re-record manifest: %v", err)
	}

	embedder := &fakeEmbedder{identity: fixture.lane.Embedder.Identity(), dim: fixture.lane.Embedder.Dims}
	_, err := Index(context.Background(), homePath, fixture.lane, embedder, IndexOptions{Rebuild: true})
	if err == nil {
		t.Fatalf("indexing accepted BodyRef-valid / FileHash-mismatched owned body — chunk hashes would carry no FileHash provenance")
	}
	if !strings.Contains(err.Error(), "owned") && !strings.Contains(err.Error(), "stale_source") {
		t.Fatalf("expected an owned-body / stale_source error, got %v", err)
	}
	if embedder.embedded != 0 {
		t.Fatalf("failed FileHash-mismatch index embedded %d texts, want 0", embedder.embedded)
	}
	postVectorCount := len(readVectorFile(t, filepath.Join(preDir, "vectors.json")).Vectors)
	if postVectorCount != preVectorCount {
		t.Fatalf("vector file grew across failed index: pre=%d post=%d", preVectorCount, postVectorCount)
	}
}

func TestOwnedSnapshotIndexRefusesEmptyFileHash(t *testing.T) {
	homePath := t.TempDir()
	body := "User: owned chunk alpha"
	fixture := seedOwnedSnapshotLane(t, homePath, body)
	removeOwnedSource(t, fixture)

	fixture.manifest.Items[0].FileHash = ""
	if _, err := sourceobs.RecordSourceManifest(homePath, fixture.manifest); err != nil {
		t.Fatalf("re-record manifest: %v", err)
	}

	embedder := &fakeEmbedder{identity: fixture.lane.Embedder.Identity(), dim: fixture.lane.Embedder.Dims}
	if _, err := Index(context.Background(), homePath, fixture.lane, embedder, IndexOptions{Rebuild: true}); err == nil {
		t.Fatalf("indexing accepted empty-FileHash owned body — three-way invariant broken")
	}
}

func TestBlankOrUnknownBodyPolicyRefusesSourceRefRead(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"blank_policy", ""},
		{"unknown_policy", "garbage_policy_value"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			homePath := t.TempDir()
			body := "User: chunk alpha"
			sourcePath := filepath.Join(t.TempDir(), "in-place-source.md")
			if err := os.WriteFile(sourcePath, []byte(body), 0o644); err != nil {
				t.Fatalf("write source: %v", err)
			}
			family := "blank_policy_fixture_" + tc.name
			manifest, err := sourceobs.BuildSourceManifest(family, []string{sourcePath}, time.Date(2026, 7, 25, 12, 0, 0, 0, time.UTC))
			if err != nil {
				t.Fatalf("build manifest: %v", err)
			}
			manifest.Items[0].ID = "item_blank"
			manifest.Items[0].SourceKind = "synthetic_dialogue"
			manifest.Items[0].PageSlug = "Blank Policy Fixture"
			manifest.Items[0].CorpusGeneration = "blank-gen"
			manifest.Items[0].BodyPolicy = tc.body
			if _, err := sourceobs.RecordSourceManifest(homePath, manifest); err != nil {
				t.Fatalf("record manifest: %v", err)
			}
			lane := LaneConfig{
				Lane:         "blank-policy-" + tc.name,
				SourceFamily: family,
				Generation:   "blank-gen",
				Privacy:      "public",
				Embedder: EmbedderConfig{
					Provider: "local",
					Model:    "synthetic-embedder",
					Dims:     3,
					Bits:     "f32",
				},
				Chunk: ChunkConfig{Unit: "runes", Size: 256, Overlap: 16, Boundary: "structure"},
			}
			embedder := &fakeEmbedder{identity: lane.Embedder.Identity(), dim: lane.Embedder.Dims}
			if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err == nil {
				t.Fatalf("indexing accepted body_policy=%q — blank/unknown policy widened to source_in_place", tc.body)
			}
		})
	}
}

func TestOwnedSnapshotPrivateTextSuppressedByDefault(t *testing.T) {
	homePath := t.TempDir()
	body := "User: owned private chunk alpha"
	fixture := seedOwnedSnapshotLane(t, homePath, body)
	fixture.manifest.Items[0].Privacy = "private"
	if _, err := sourceobs.RecordSourceManifest(homePath, fixture.manifest); err != nil {
		t.Fatalf("re-record private manifest: %v", err)
	}
	privateLane := fixture.lane
	privateLane.Privacy = "private"
	embedder := &fakeEmbedder{identity: privateLane.Embedder.Identity(), dim: privateLane.Embedder.Dims}
	if _, err := Index(context.Background(), homePath, privateLane, embedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("index private owned lane: %v", err)
	}

	report, err := Query(context.Background(), homePath, privateLane, fixture.embedder, "owned", 1)
	if err != nil {
		t.Fatalf("default query: %v", err)
	}
	if len(report.Hits) != 1 {
		t.Fatalf("default hits = %d, want 1", len(report.Hits))
	}
	if report.Hits[0].TextStatus != string(ChunkTextSuppressedPrivate) {
		t.Fatalf("default text status = %q, want %q", report.Hits[0].TextStatus, ChunkTextSuppressedPrivate)
	}
	if report.Hits[0].Text != "" {
		t.Fatalf("default hit leaked text: %q", report.Hits[0].Text)
	}

	optIn, err := QueryWithOptions(context.Background(), homePath, privateLane, fixture.embedder, "owned", 1, QueryOptions{IncludeText: true})
	if err != nil {
		t.Fatalf("opt-in query: %v", err)
	}
	if len(optIn.Hits) != 1 {
		t.Fatalf("opt-in hits = %d, want 1", len(optIn.Hits))
	}
	if optIn.Hits[0].TextStatus != string(ChunkTextOK) {
		t.Fatalf("opt-in text status = %q, want %q", optIn.Hits[0].TextStatus, ChunkTextOK)
	}
	if !strings.Contains(optIn.Hits[0].Text, "owned private chunk alpha") {
		t.Fatalf("opt-in text = %q, want body fragment", optIn.Hits[0].Text)
	}

	dir := IndexDir(homePath, privateLane)
	corpusManifest, err := readManifest(dir)
	if err != nil {
		t.Fatalf("read private corpus manifest: %v", err)
	}
	corpusManifest.Items[0].BodyRef = "artifact:sha256:" + strings.Repeat("0", 64)
	writeJSON(t, filepath.Join(dir, "manifest.json"), corpusManifest)
	suppressedMissing, err := Query(context.Background(), homePath, privateLane, fixture.embedder, "owned", 1)
	if err != nil {
		t.Fatalf("default query with missing private artifact: %v", err)
	}
	if len(suppressedMissing.Hits) != 1 {
		t.Fatalf("default missing-artifact hits = %d, want 1", len(suppressedMissing.Hits))
	}
	if suppressedMissing.Hits[0].TextStatus != string(ChunkTextSuppressedPrivate) {
		t.Fatalf("default missing-artifact text status = %q, want %q", suppressedMissing.Hits[0].TextStatus, ChunkTextSuppressedPrivate)
	}
	if suppressedMissing.Hits[0].Text != "" {
		t.Fatalf("default missing-artifact hit leaked text: %q", suppressedMissing.Hits[0].Text)
	}
}

func TestOwnedSnapshotQueryRejectsMalformedPrivacy(t *testing.T) {
	homePath := t.TempDir()
	fixture := seedOwnedSnapshotLane(t, homePath, "User: owned public chunk alpha")
	removeOwnedSource(t, fixture)

	dir := IndexDir(homePath, fixture.lane)
	corpusManifest, err := readManifest(dir)
	if err != nil {
		t.Fatalf("read corpus manifest: %v", err)
	}
	corpusManifest.Items[0].Privacy = ""
	writeJSON(t, filepath.Join(dir, "manifest.json"), corpusManifest)

	if _, err := Query(context.Background(), homePath, fixture.lane, fixture.embedder, "owned", 1); err == nil || !strings.Contains(err.Error(), "malformed privacy field") {
		t.Fatalf("query malformed privacy error = %v, want fail-closed malformed privacy", err)
	}
	if _, err := QueryWithOptions(context.Background(), homePath, fixture.lane, fixture.embedder, "owned", 1, QueryOptions{IncludeText: true}); err == nil || !strings.Contains(err.Error(), "malformed privacy field") {
		t.Fatalf("include-text query malformed privacy error = %v, want fail-closed malformed privacy", err)
	}
}

func TestOwnedSnapshotPrivateItemInPublicLaneRefusesIndex(t *testing.T) {
	homePath := t.TempDir()
	body := "User: owned private chunk alpha"
	fixture := seedOwnedSnapshotLane(t, homePath, body)
	fixture.manifest.Items[0].Privacy = "private"
	if _, err := sourceobs.RecordSourceManifest(homePath, fixture.manifest); err != nil {
		t.Fatalf("re-record private manifest: %v", err)
	}

	publicLane := fixture.lane
	publicLane.Privacy = "public"

	embedder := &fakeEmbedder{identity: publicLane.Embedder.Identity(), dim: publicLane.Embedder.Dims}
	_, err := Index(context.Background(), homePath, publicLane, embedder, IndexOptions{Rebuild: true})
	if err == nil {
		t.Fatalf("indexing accepted privacy=private owned_snapshot item in a public lane — privacy gate broken")
	}
	if embedder.embedded != 0 {
		t.Fatalf("privacy gate let %d private bytes reach the embedder interface", embedder.embedded)
	}
}

func TestSourceInPlacePrivateItemInPublicLaneRefusedByDefault(t *testing.T) {
	homePath := t.TempDir()
	body := "User: in-place chunk alpha"
	sourcePath := filepath.Join(t.TempDir(), "in-place-source.md")
	if err := os.WriteFile(sourcePath, []byte(body), 0o644); err != nil {
		t.Fatalf("write in-place source: %v", err)
	}
	family := "source_in_place_private_fixture"
	manifest, err := sourceobs.BuildSourceManifest(family, []string{sourcePath}, time.Date(2026, 7, 25, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("build in-place manifest: %v", err)
	}
	manifest.Items[0].ID = "item_in_place_private"
	manifest.Items[0].SourceKind = "synthetic_dialogue"
	manifest.Items[0].PageSlug = "In Place Private Fixture"
	manifest.Items[0].CorpusGeneration = "inplace-gen"
	manifest.Items[0].Privacy = "private"
	if _, err := sourceobs.RecordSourceManifest(homePath, manifest); err != nil {
		t.Fatalf("record in-place manifest: %v", err)
	}
	lane := LaneConfig{
		Lane:         "in-place-private-unchanged",
		SourceFamily: family,
		Generation:   "inplace-gen",
		Privacy:      "public",
		Embedder: EmbedderConfig{
			Provider: "local",
			Model:    "synthetic-embedder",
			Dims:     3,
			Bits:     "f32",
		},
		Chunk: ChunkConfig{Unit: "runes", Size: 256, Overlap: 16, Boundary: "structure"},
	}
	embedder := &fakeEmbedder{identity: lane.Embedder.Identity(), dim: lane.Embedder.Dims}
	_, err = Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true})
	if err == nil || !strings.Contains(err.Error(), "privacy=private refuses non-private lane") {
		t.Fatalf("source_in_place privacy=private in a public lane index error = %v, want refusal", err)
	}
	if embedder.calls != 0 {
		t.Fatalf("embedder called %d times for a refused private item", embedder.calls)
	}
}

func TestSourceInPlaceCorpusBehaviorUnchanged(t *testing.T) {
	homePath := t.TempDir()
	body := "User: in-place chunk alpha"
	sourcePath := filepath.Join(t.TempDir(), "in-place-source.md")
	if err := os.WriteFile(sourcePath, []byte(body), 0o644); err != nil {
		t.Fatalf("write in-place source: %v", err)
	}
	family := "source_in_place_fixture"
	manifest, err := sourceobs.BuildSourceManifest(family, []string{sourcePath}, time.Date(2026, 7, 25, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("build in-place manifest: %v", err)
	}
	manifest.Items[0].ID = "item_in_place"
	manifest.Items[0].SourceKind = "synthetic_dialogue"
	manifest.Items[0].PageSlug = "In Place Fixture"
	manifest.Items[0].CorpusGeneration = "inplace-gen"
	if _, err := sourceobs.RecordSourceManifest(homePath, manifest); err != nil {
		t.Fatalf("record in-place manifest: %v", err)
	}
	lane := LaneConfig{
		Lane:         "in-place",
		SourceFamily: family,
		Generation:   "inplace-gen",
		Privacy:      "private",
		Embedder: EmbedderConfig{
			Provider: "local",
			Model:    "synthetic-embedder",
			Dims:     3,
			Bits:     "f32",
		},
		Chunk: ChunkConfig{Unit: "runes", Size: 256, Overlap: 16, Boundary: "structure"},
	}
	embedder := &fakeEmbedder{identity: lane.Embedder.Identity(), dim: lane.Embedder.Dims}
	if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("index in-place lane: %v", err)
	}

	if err := os.Remove(sourcePath); err != nil {
		t.Fatalf("remove source: %v", err)
	}
	report, err := Query(context.Background(), homePath, lane, embedder, "in-place", 1)
	if err != nil {
		t.Fatalf("query after source deletion: %v", err)
	}
	if len(report.Hits) != 1 {
		t.Fatalf("hits = %d, want 1", len(report.Hits))
	}
	hit := report.Hits[0]
	if hit.TextStatus != string(ChunkTextSourceUnavailable) {
		t.Fatalf("text status = %q, want %q", hit.TextStatus, ChunkTextSourceUnavailable)
	}
	if hit.Text != "" {
		t.Fatalf("hit leaked text on missing in-place source: %q", hit.Text)
	}

	if err := os.WriteFile(sourcePath, []byte("changed-after-indexing"), 0o644); err != nil {
		t.Fatalf("rewrite source: %v", err)
	}
	report, err = Query(context.Background(), homePath, lane, embedder, "in-place", 1)
	if err != nil {
		t.Fatalf("query after rewrite: %v", err)
	}
	if report.Hits[0].TextStatus != string(ChunkTextStaleSource) {
		t.Fatalf("text status = %q, want %q", report.Hits[0].TextStatus, ChunkTextStaleSource)
	}
	if report.Hits[0].Text != "" {
		t.Fatalf("hit leaked text on stale in-place source: %q", report.Hits[0].Text)
	}

	updated, err := sourceobs.LoadSourceManifest(homePath, family)
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}
	if updated.Items[0].BodyPolicy != "source_in_place" {
		t.Fatalf("body_policy mutated by indexing: %q", updated.Items[0].BodyPolicy)
	}
}

func TestOwnedSnapshotStatusesRemainClosedEnum(t *testing.T) {
	want := map[string]bool{
		string(ChunkTextOK):                true,
		string(ChunkTextStaleSource):       true,
		string(ChunkTextSuppressedPrivate): true,
		string(ChunkTextSourceUnavailable): true,
		string(ChunkTextStaleIndex):        true,
	}
	got := map[string]bool{}
	for _, status := range []ChunkTextStatus{
		ChunkTextOK, ChunkTextStaleSource, ChunkTextSuppressedPrivate,
		ChunkTextSourceUnavailable, ChunkTextStaleIndex,
	} {
		got[string(status)] = true
	}
	for name := range want {
		if !got[name] {
			t.Fatalf("status %q removed from enum (corpus failure surface regressed)", name)
		}
	}
	wrapped := errors.New("synthetic")
	probe := wrapped
	if !errors.Is(wrapped, probe) {
		t.Fatalf("errors.Is broken for synthetic error")
	}
}
