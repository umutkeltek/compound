package work

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"compound/internal/authority/gitrepository"
)

func writeReviewFixtureFiles(t *testing.T, repo string, files []PublicRedactionInput) {
	t.Helper()
	for _, file := range files {
		full := filepath.Join(repo, filepath.FromSlash(file.Path))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, file.Body, 0600); err != nil {
			t.Fatal(err)
		}
		runProofSourceGit(t, repo, "add", "--", file.Path)
	}
}

func publicReviewWithCleanFiles(t *testing.T, reviewed PublicRedactionFile, clean []PublicRedactionInput) []PublicRedactionFile {
	t.Helper()
	files := []PublicRedactionFile{reviewed}
	report := publicReviewJSON(t, map[string]any{"findings": []PublicRedactionFinding{}, "counts": map[string]int{"HIGH": 0, "MEDIUM": 0, "LOW": 0, "WARN": 0}, "repoVisibility": "public", "oversize": false})
	for _, file := range clean {
		hash := sha256.Sum256(file.Body)
		files = append(files, PublicRedactionFile{PublicRedactionScan: PublicRedactionScan{Path: file.Path, SHA256: hex.EncodeToString(hash[:]), Report: report, ExitCode: 0}})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files
}

type reviewedCatalogRun func(t *testing.T, parent context.Context, extra []PublicRedactionInput, inputs func(reviewed []byte, files []PublicRedactionFile) []PublicRedactionInput, command func(context.Context, string, ...string) *exec.Cmd) ([]PublicRedactionScan, error)

func TestReviewedRedactionScansLargeStringCatalogWhole(t *testing.T) {
	catalog := publicRedactionTestCatalog("{\n  \"sourceLanguage\" : \"en\",\n  \"version\" : \"1.0\",\n  \"strings\" : {\n", 12<<20)
	fake := bytes.Repeat([]byte("not a catalog line\n"), (12<<20)/19)
	runs := map[string]reviewedCatalogRun{
		"public": func(t *testing.T, parent context.Context, extra []PublicRedactionInput, inputs func([]byte, []PublicRedactionFile) []PublicRedactionInput, command func(context.Context, string, ...string) *exec.Cmd) ([]PublicRedactionScan, error) {
			f := newPublicReviewFixtureAt(t, "public", true, time.Now().UTC().Add(-10*time.Second), nil, extra...)
			a, err := f.store.ResolvePublicRedactionReview(f.workID, proofActorAlpha, f.action.ID, f.repo, f.source, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			plan := publicReviewBoundPlan(t, f, a.Binding)
			reviewed, err := canonicalProofGitBlob(f.repo, f.source.HeadSHA, "catalog.txt")
			if err != nil {
				t.Fatal(err)
			}
			ctx := ContextWithPublicRedactionReview(ContextWithCanonicalProofPlan(parent, plan), f.store.home, f.workID, proofActorAlpha)
			_, evidence, err := RunReviewedPublicRedaction(ctx, f.repo, plan.Steps[0], f.source.BaseSHA, []string{f.source.HeadSHA}, func(context.Context, string, gitrepository.Snapshot) ([]PublicRedactionInput, error) {
				return inputs(reviewed, f.review.Files), nil
			}, command)
			if evidence == nil {
				return nil, err
			}
			return evidence.Scans, err
		},
		"private_source": func(t *testing.T, parent context.Context, extra []PublicRedactionInput, inputs func([]byte, []PublicRedactionFile) []PublicRedactionInput, command func(context.Context, string, ...string) *exec.Cmd) ([]PublicRedactionScan, error) {
			f := newPrivateSourceFixtureWithRoots(t, "public", true, time.Now().UTC().Add(-20*time.Second), nil, false, extra...)
			stubPrivateDestination(t, f.review.Destination)
			plan := privateSourceBoundPlan(t, f)
			reviewed, err := canonicalProofGitBlob(f.repo, f.source.HeadSHA, "catalog.txt")
			if err != nil {
				t.Fatal(err)
			}
			ctx := ContextWithPublicRedactionReview(ContextWithCanonicalProofPlan(parent, plan), f.store.home, f.workID, proofActorAlpha)
			_, evidence, err := runReviewedPrivateSourceRedaction(ctx, f.repo, plan.Steps[0], f.source.BaseSHA, []string{f.source.HeadSHA}, func(context.Context, string, gitrepository.Snapshot) ([]PublicRedactionInput, error) {
				return inputs(reviewed, f.review.Files), nil
			}, command)
			if evidence == nil {
				return nil, err
			}
			return evidence.Scans, err
		},
	}
	scanner := func(t *testing.T, reports []PublicRedactionFile, bodies []PublicRedactionInput, calls *[]string) func(context.Context, string, ...string) *exec.Cmd {
		dir := t.TempDir()
		return func(ctx context.Context, tool string, args ...string) *exec.Cmd {
			i := slices.Index(args, "--max-bytes")
			if tool != "redact" || len(args) != 7 || args[0] != "--repo-visibility" || args[1] != "public" || i != 2 || args[4] != "--source-path" || args[6] != "--json" {
				t.Fatalf("scanner posture changed: %q %q", tool, args)
			}
			*calls = append(*calls, args[5]+" "+args[3])
			reportFile, exit := filepath.Join(dir, "none"), "0"
			for _, file := range reports {
				if file.Path == args[5] {
					reportFile, exit = filepath.Join(dir, strconv.Itoa(len(*calls))), strconv.Itoa(file.ExitCode)
					if err := os.WriteFile(reportFile, file.Report, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			want := ""
			for _, body := range bodies {
				if body.Path == args[5] {
					hash := sha256.Sum256(body.Body)
					want = hex.EncodeToString(hash[:])
				}
			}
			body := filepath.Join(dir, "body-"+strconv.Itoa(len(*calls)))
			script := `cat >"$5"; [ "$(wc -c <"$5")" -le "$4" ] || { echo BLOCKED; exit 3; }; [ "$(shasum -a 256 <"$5" | cut -c1-64)" = "$1" ] || exit 9; [ ! -f "$2" ] || cat "$2"; exit "$3"`
			return exec.CommandContext(ctx, "sh", "-c", script, "scanner", want, reportFile, exit, args[3], body)
		}
	}
	for name, run := range runs {
		t.Run(name+"/review_covers_catalog", func(t *testing.T) {
			extra := []PublicRedactionInput{{Path: "App/Localizable.xcstrings", Body: catalog}}
			var calls []string
			var command func(context.Context, string, ...string) *exec.Cmd
			scans, err := run(t, context.Background(), extra, func(reviewed []byte, files []PublicRedactionFile) []PublicRedactionInput {
				inputs := []PublicRedactionInput{{Path: "catalog.txt", Body: reviewed}, {Path: "App/Localizable.xcstrings", Body: catalog, CatalogRegularFile: true}}
				command = scanner(t, files, inputs, &calls)
				return slices.Clone(inputs)
			}, func(ctx context.Context, tool string, args ...string) *exec.Cmd {
				return command(ctx, tool, args...)
			})
			if err != nil {
				t.Fatalf("matching review covering a large catalog refused: %v (calls %q)", err, calls)
			}
			want := []string{"App/Localizable.xcstrings " + strconv.Itoa(PublicRedactionCatalogMaxBytes), "catalog.txt " + strconv.Itoa(PublicRedactionDefaultMaxBytes)}
			if !reflect.DeepEqual(calls, want) || len(scans) != 2 || scans[0].ExitCode != 0 {
				t.Fatalf("scanner calls = %q scans=%d, want %q", calls, len(scans), want)
			}
		})
		t.Run(name+"/caps_and_refusals", func(t *testing.T) {
			var calls []string
			inputs := []PublicRedactionInput{
				{Path: "App/Linked.xcstrings", Body: catalog},
				{Path: "App/Fake.xcstrings", Body: fake, CatalogRegularFile: true},
				{Path: "App/Localizable.xcstrings", Body: catalog, CatalogRegularFile: true},
			}
			scans, err := run(t, context.Background(), nil, func([]byte, []PublicRedactionFile) []PublicRedactionInput { return slices.Clone(inputs) }, scanner(t, nil, inputs, &calls))
			if err == nil {
				t.Fatal("unreviewed catalog scans accepted")
			}
			want := []string{
				"App/Fake.xcstrings " + strconv.Itoa(PublicRedactionDefaultMaxBytes),
				"App/Linked.xcstrings " + strconv.Itoa(PublicRedactionDefaultMaxBytes),
				"App/Localizable.xcstrings " + strconv.Itoa(PublicRedactionCatalogMaxBytes),
			}
			if !reflect.DeepEqual(calls, want) || len(scans) != 3 || scans[0].ExitCode != 3 || scans[1].ExitCode != 3 || scans[2].ExitCode != 0 {
				t.Fatalf("scanner calls = %q scans=%+v, want %q with only the catalog read whole", calls, scans, want)
			}
			calls = nil
			refused := append(slices.Clone(inputs), PublicRedactionInput{Path: "-h", Body: []byte("x\n")})
			_, err = run(t, context.Background(), nil, func([]byte, []PublicRedactionFile) []PublicRedactionInput { return slices.Clone(refused) }, scanner(t, nil, refused, &calls))
			if err == nil || !strings.Contains(err.Error(), "would read it as an option") || len(calls) != 0 {
				t.Fatalf("option-like path reached the scanner: calls=%q err=%v", calls, err)
			}
		})
		t.Run(name+"/stops_at_deadline", func(t *testing.T) {
			var calls []string
			inputs := []PublicRedactionInput{
				{Path: "App/A.xcstrings", Body: catalog, CatalogRegularFile: true},
				{Path: "App/B.xcstrings", Body: catalog, CatalogRegularFile: true},
				{Path: "App/C.xcstrings", Body: catalog, CatalogRegularFile: true},
			}
			parent, cancel := context.WithCancel(context.Background())
			defer cancel()
			scan := scanner(t, nil, inputs, &calls)
			scans, err := run(t, parent, nil, func([]byte, []PublicRedactionFile) []PublicRedactionInput { return slices.Clone(inputs) }, func(ctx context.Context, tool string, args ...string) *exec.Cmd {
				cmd := scan(ctx, tool, args...)
				cancel()
				return cmd
			})
			if !errors.Is(err, context.Canceled) || len(calls) != 1 || len(scans) != 1 {
				t.Fatalf("scan loop after the deadline: err=%v calls=%q scans=%d, want one completed scan and context.Canceled", err, calls, len(scans))
			}
		})
	}
}
