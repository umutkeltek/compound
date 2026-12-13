package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"compound/internal/authority/gitrepository"
)

const proofRedactCatalogLeak = "LEAK-MARKER-a1b2c3"

func proofRedactCatalog(header, middleValue string, size int) []byte {
	var catalog bytes.Buffer
	catalog.WriteString(header)
	planted := false
	for i := 0; catalog.Len() < size; i++ {
		value := "Wert " + strconv.Itoa(i)
		if !planted && middleValue != "" && catalog.Len() >= 10<<20 {
			value = middleValue
			planted = true
		}
		fmt.Fprintf(&catalog, "    \"key_%07d\" : { \"localizations\" : { \"de\" : { \"value\" : \"%s\" } } },\n", i, value)
	}
	catalog.WriteString("    \"key_last\" : { }\n  },\n  \"version\" : \"1.0\"\n}\n")
	return catalog.Bytes()
}

func installProofRedactCatalogScanner(t *testing.T) {
	t.Helper()
	binDir := t.TempDir()
	shim := "#!/bin/sh\nexec \"$COMPOUND_TEST_REDACT_EXEC\" -test.run=^TestProofCheckRedactCatalogScannerFixture$ -- \"$@\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "redact"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("COMPOUND_TEST_REDACT_EXEC", os.Args[0])
}

func TestProofCheckRedactScansLargeStringCatalogWhole(t *testing.T) {
	repo := initCompoundCommandGitRepo(t)
	installProofRedactCatalogScanner(t)
	catalogHeader := "{\n  \"sourceLanguage\" : \"en\",\n  \"strings\" : {\n"
	clean := proofRedactCatalog(catalogHeader, "", 12<<20)
	wrongKeys := proofRedactCatalog("{\n  \"language\" : \"en\",\n  \"strings\" : {\n", "", 12<<20)
	duplicateStrings := proofRedactCatalog("{\n  \"sourceLanguage\" : \"en\",\n  \"strings\" : [],\n  \"strings\" : {\n", "", 12<<20)
	tooBig := proofRedactCatalog(catalogHeader, "", 17<<20)
	linkTarget := filepath.Join(t.TempDir(), "outside.xcstrings")
	if err := os.WriteFile(linkTarget, clean, 0o644); err != nil {
		t.Fatal(err)
	}
	plainText := bytes.Repeat([]byte("not a catalog line\n"), (9<<20)/19)
	for _, tc := range []struct {
		name     string
		path     string
		body     []byte
		link     string
		gitLink  bool
		fromLink bool
		worktree bool
		wantExit int
		wantCall string
		wantOut  string
		wantErr  string
	}{
		{name: "clean_catalog", path: "Sources/App/Localizable.xcstrings", body: clean, wantCall: "stdin 16777216 Sources/App/Localizable.xcstrings", wantOut: "(no findings)"},
		{name: "catalog_named_like_pathspec_magic", path: "Sources/App/:(glob)Catalog.xcstrings", body: clean, wantCall: "stdin 16777216 Sources/App/:(glob)Catalog.xcstrings", wantOut: "(no findings)"},
		{name: "leak_deep_in_catalog", path: "Sources/App/Localizable.xcstrings", body: proofRedactCatalog(catalogHeader, proofRedactCatalogLeak, 12<<20), wantExit: 3, wantCall: "stdin 16777216 Sources/App/Localizable.xcstrings", wantOut: "HIGH leak"},
		{name: "catalog_above_ceiling", path: "Sources/App/Huge.xcstrings", body: tooBig, wantExit: 3, wantCall: "stdin 8388608 Sources/App/Huge.xcstrings", wantOut: "BLOCKED"},
		{name: "oversized_non_catalog", path: "Sources/App/dump.json", body: clean, wantExit: 3, wantCall: "stdin 8388608 Sources/App/dump.json", wantOut: "BLOCKED"},
		{name: "fake_catalog_plain_text", path: "Sources/App/Fake.xcstrings", body: plainText, wantExit: 3, wantCall: "stdin 8388608 Sources/App/Fake.xcstrings", wantOut: "BLOCKED"},
		{name: "fake_catalog_wrong_keys", path: "Sources/App/Wrong.xcstrings", body: wrongKeys, wantExit: 3, wantCall: "stdin 8388608 Sources/App/Wrong.xcstrings", wantOut: "BLOCKED"},
		{name: "fake_catalog_duplicate_strings", path: "Sources/App/Dup.xcstrings", body: duplicateStrings, wantExit: 3, wantCall: "stdin 8388608 Sources/App/Dup.xcstrings", wantOut: "BLOCKED"},
		{name: "committed_symlink_entry_with_catalog_body", path: "Sources/App/Sym.xcstrings", body: clean, gitLink: true, wantExit: 3, wantCall: "stdin 8388608 Sources/App/Sym.xcstrings", wantOut: "BLOCKED"},
		{name: "committed_symlink_replaced_by_file", path: "Sources/App/swap.txt", body: []byte(proofRedactCatalogLeak + "\n"), fromLink: true, wantExit: 3, wantCall: "stdin 8388608 Sources/App/swap.txt", wantOut: "HIGH leak"},
		{name: "committed_path_like_help_option", path: "--help", body: []byte(proofRedactCatalogLeak + "\n"), wantErr: "would read it as an option"},
		{name: "committed_path_like_short_help_option", path: "-h", body: []byte(proofRedactCatalogLeak + "\n"), wantErr: "would read it as an option"},
		{name: "worktree_catalog_keeps_old_cap", path: "Sources/App/Other.xcstrings", body: clean, worktree: true, wantExit: 3, wantCall: "file 8388608 -", wantOut: "BLOCKED"},
		{name: "worktree_symlinked_catalog", path: "Sources/App/Link.xcstrings", body: clean, link: linkTarget, worktree: true, wantExit: 3, wantCall: "file 8388608 -", wantOut: "BLOCKED"},
		{name: "worktree_oversized_non_catalog", path: "Sources/App/dump2.json", body: clean, worktree: true, wantExit: 3, wantCall: "file 8388608 -", wantOut: "BLOCKED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			full := filepath.Join(repo, filepath.FromSlash(tc.path))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.fromLink {
				if err := os.Symlink("elsewhere.txt", full); err != nil {
					t.Fatal(err)
				}
				runCommandGit(t, repo, "add", "--", tc.path)
				runCommandGit(t, repo, "commit", "-m", tc.name+" link")
				if err := os.Remove(full); err != nil {
					t.Fatal(err)
				}
			}
			baseSHA := proofSourceGitOutput(t, repo, "rev-parse", "HEAD")
			if tc.gitLink {
				blob := filepath.Join(t.TempDir(), "blob")
				if err := os.WriteFile(blob, tc.body, 0o644); err != nil {
					t.Fatal(err)
				}
				oid := proofSourceGitOutput(t, repo, "hash-object", "-w", blob)
				runCommandGit(t, repo, "update-index", "--add", "--cacheinfo", "120000,"+oid+","+tc.path)
			} else if tc.link != "" {
				if err := os.Symlink(tc.link, full); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(full, tc.body, 0o644); err != nil {
				t.Fatal(err)
			}
			if !tc.gitLink {
				runCommandGit(t, repo, "add", "--", tc.path)
			}
			runCommandGit(t, repo, "commit", "-m", tc.name)

			logPath := filepath.Join(t.TempDir(), "calls.log")
			t.Setenv("COMPOUND_TEST_REDACT_CATALOG_LOG", logPath)
			var out []byte
			var err error
			if tc.worktree {
				out, err = runProofCheckRedactContext(t.Context(), repo, baseSHA)
			} else if tc.gitLink {
				out, err = runProofCheckRedactContext(t.Context(), repo, baseSHA, proofSourceGitOutput(t, repo, "rev-parse", "HEAD"))
				runCommandGit(t, repo, "rm", "-q", "--cached", tc.path)
				runCommandGit(t, repo, "commit", "-m", tc.name+" removed")
			} else {
				source, captureErr := gitrepository.CaptureCleanSnapshot(repo, baseSHA)
				if captureErr != nil {
					t.Fatal(captureErr)
				}
				out, err = runProofCheckRedactContext(t.Context(), repo, source.BaseSHA, source.HeadSHA)
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("gate error = %v, want refusal %q", err, tc.wantErr)
				}
				if _, statErr := os.Stat(logPath); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("scanner ran for a refused path: %v", statErr)
				}
				return
			}
			if tc.wantExit == 0 && err != nil {
				t.Fatalf("clean catalog failed the gate: %v\n%.400s", err, out)
			}
			if tc.wantExit != 0 {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) || exitErr.ExitCode() != tc.wantExit {
					t.Fatalf("gate error = %v, want scanner exit %d", err, tc.wantExit)
				}
			}
			if !strings.Contains(string(out), tc.wantOut) {
				t.Fatalf("gate output does not contain %q:\n%.400s", tc.wantOut, out)
			}
			raw, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf("%s %x", tc.wantCall, sha256.Sum256(tc.body))
			if calls := strings.Split(strings.TrimSpace(string(raw)), "\n"); len(calls) != 1 || calls[0] != want {
				t.Fatalf("scanner calls = %q, want one whole scan %q", calls, want)
			}
		})
	}
}

func TestProofCheckRedactCatalogScannerFixture(t *testing.T) {
	logPath := os.Getenv("COMPOUND_TEST_REDACT_CATALOG_LOG")
	if logPath == "" {
		return
	}
	args := os.Args[slices.Index(os.Args, "--")+1:]
	limit, err := strconv.Atoi(args[slices.Index(args, "--max-bytes")+1])
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.Index(args, "--repo-visibility"); i < 0 || i+1 >= len(args) || args[i+1] != "public" {
		fmt.Println("WRONG VISIBILITY")
		os.Exit(5)
	}
	mode := "stdin"
	var body []byte
	if i := slices.Index(args, "--from-file"); i >= 0 {
		mode = "file"
		body, err = os.ReadFile(args[i+1])
	} else {
		body, err = io.ReadAll(os.Stdin)
	}
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	identity := "-"
	if i := slices.Index(args, "--source-path"); i >= 0 {
		identity = args[i+1]
	}
	fmt.Fprintf(f, "%s %d %s %x\n", mode, limit, identity, sha256.Sum256(body))
	f.Close()
	if len(body) > limit {
		fmt.Println("BLOCKED — input too large to scan safely (fail-closed)")
		os.Exit(3)
	}
	if bytes.Contains(body, []byte(proofRedactCatalogLeak)) {
		fmt.Println("HIGH leak")
		os.Exit(3)
	}
	fmt.Println("(no findings)")
	os.Exit(0)
}

func TestProofCheckRedactRealScannerFindsDeepCatalogFinding(t *testing.T) {
	if _, err := exec.LookPath("redact"); err != nil {
		t.Skip("real PUBLIC scanner coverage UNEXECUTED: scanner unavailable")
	}
	header := "{\n  \"sourceLanguage\" : \"en\",\n  \"strings\" : {\n"
	contact := strings.Join([]string{"helpdesk", "catalog.invalid"}, "@")
	planted := proofRedactCatalog(header, contact, 12<<20)
	at := bytes.Index(planted, []byte(contact))
	if at < 9<<20 {
		t.Fatalf("finding planted at byte %d, want past the old 8 MiB cap", at)
	}
	line := strconv.Itoa(bytes.Count(planted[:at], []byte("\n"))+1) + ":"
	for _, tc := range []struct {
		name  string
		body  []byte
		clean bool
	}{
		{name: "clean", body: proofRedactCatalog(header, "", 12<<20), clean: true},
		{name: "deep_finding", body: planted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var combined bytes.Buffer
			input := proofCheckRedactInput{Path: "App/Localizable.xcstrings", Body: tc.body, CatalogRegularFile: true}
			err := runProofCheckRedactBody(t.Context(), t.TempDir(), input, &combined)
			out := combined.String()
			if tc.clean {
				if err != nil || strings.Contains(out, "BLOCKED") {
					t.Fatalf("clean 12 MiB catalog refused: %v\n%s", err, out)
				}
				return
			}
			found := false
			for _, row := range strings.Split(out, "\n") {
				fields := strings.Fields(row)
				found = found || len(fields) >= 3 && fields[0] == "MEDIUM" && fields[1] == "pii.email" && strings.HasPrefix(fields[2], line)
			}
			if err == nil || !found {
				t.Fatalf("real scanner missed the contact at line %s: %v\n%s", line, err, out)
			}
		})
	}
}

func TestProofCheckRedactContinuesAfterOversize(t *testing.T) {
	repo := initCompoundCommandGitRepo(t)
	installProofRedactCatalogScanner(t)
	base := proofSourceGitOutput(t, repo, "rev-parse", "HEAD")
	files := []struct {
		path string
		body []byte
	}{
		{"a-large.txt", bytes.Repeat([]byte("x"), (8<<20)+1)},
		{"b-secret.txt", []byte(proofRedactCatalogLeak)},
		{"c-clean.txt", []byte("public")},
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(repo, f.path), f.body, 0o644); err != nil {
			t.Fatal(err)
		}
		runCommandGit(t, repo, "add", "--", f.path)
	}
	runCommandGit(t, repo, "commit", "-m", "oversize then leak then clean")
	head := proofSourceGitOutput(t, repo, "rev-parse", "HEAD")
	for _, snapshot := range []string{head, ""} {
		t.Run("head="+snapshot, func(t *testing.T) {
			logPath := filepath.Join(t.TempDir(), "calls.log")
			t.Setenv("COMPOUND_TEST_REDACT_CATALOG_LOG", logPath)
			out, err := runProofCheckRedactContext(t.Context(), repo, base, snapshot)
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 3 {
				t.Fatalf("expected blocking scanner exit, got %v", err)
			}
			calls, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range files {
				if !bytes.Contains(out, []byte(f.path)) || bytes.Count(calls, []byte(fmt.Sprintf("%x", sha256.Sum256(f.body)))) != 1 {
					t.Errorf("missing named whole scan of %s: %s\n%s", f.path, calls, out)
				}
			}
			for _, verdict := range []string{"BLOCKED", "HIGH leak", "(no findings)"} {
				if !bytes.Contains(out, []byte(verdict)) {
					t.Errorf("missing verdict %q: %s", verdict, out)
				}
			}
		})
	}
}
