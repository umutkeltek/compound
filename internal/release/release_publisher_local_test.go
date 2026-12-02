package release

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalPublisherKeepsSigningAndPublicationGates(t *testing.T) {
	path := "../../scripts/release-publish-local.sh"
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	script := string(body)
	for _, want := range []string{
		`set -euo pipefail`, `${COMPOUND_RELEASE_STAGE:?`, `Darwin/arm64`,
		`git fetch origin main --tags`, `git cat-file -t "refs/tags/$tag"`,
		`git rev-parse "refs/tags/$tag^{commit}"`, `git rev-parse refs/remotes/origin/main`,
		`git ls-remote --tags origin`, `git worktree add --detach`,
		`cmp "$root/expected-candidate" "$staged/CANDIDATE"`,
		`cmp "$root/local/SHA256SUMS" "$staged/SHA256SUMS"`,
		`installed-release-acceptance.mjs`, `"$root/prior" "$prior_commit"`,
		`allowed_signers="$source/release/allowed_signers"`,
		`signing_key=$(awk 'NF { n++; k = $3 " " $4 } END { if (n == 1) print k }' "$allowed_signers")`,
		`printf 'compound-release namespaces="compound-release" %s\n' "$signing_key" > "$root/signers.checked"`,
		`ssh-keygen -Y sign`, `ssh-keygen -Y verify -f "$root/signers.checked" -I compound-release -n compound-release -s SHA256SUMS.sig < SHA256SUMS`,
		"  rm -f signers.checked\n",
		`test "\$(printf '%s\n' "\$KEY" | ssh-keygen -lf - | awk '{print \$2}')" = '$fingerprint' &&`,
		`    printf 'compound-release namespaces="compound-release" %s\n' "\$KEY" > signers.checked &&`,
		`    ssh-keygen -Y verify -f signers.checked -I compound-release -n compound-release -s SHA256SUMS.sig < SHA256SUMS`,
		`  shasum -a 256 -c SHA256SUMS # Linux: sha256sum -c SHA256SUMS`,
		`--draft --verify-tag`, `--notes-file`, `--jq .draft`, `== true`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("publisher lacks %q", want)
		}
	}
	for _, forbidden := range []string{"--draft=false", "gh release edit", "git push", "--clobber", "-Y verify -f allowed_signers", `-Y verify -f "$allowed_signers"`, `{print \$3, \$4}`, `{print $3, $4}`} {
		if strings.Contains(script, forbidden) {
			t.Errorf("publisher contains forbidden mutation %q", forbidden)
		}
	}
	if !(strings.Index(script, "cmp \"$root/local/SHA256SUMS\"") < strings.Index(script, "installed-release-acceptance.mjs") && strings.Index(script, "installed-release-acceptance.mjs") < strings.Index(script, "ssh-keygen -Y sign") && strings.Index(script, "ssh-keygen -Y verify") < strings.Index(script, "gh release create")) {
		t.Fatal("publisher must compare, drill, sign, verify, then create draft")
	}
	if output, err := exec.Command("bash", "-n", path).CombinedOutput(); err != nil {
		t.Fatalf("publisher syntax: %v\n%s", err, output)
	}
	for _, version := range []string{"0.0.0-prior", "01.2.3", "../bad", "0.1.0"} {
		cmd := exec.Command("bash", path, version)
		cmd.Env = append(os.Environ(), "COMPOUND_RELEASE_STAGE=")
		output, err := cmd.CombinedOutput()
		if err == nil || (version == "0.1.0" && !strings.Contains(string(output), "COMPOUND_RELEASE_STAGE")) || (version != "0.1.0" && !strings.Contains(string(output), "strict stable SemVer")) {
			t.Errorf("version/stage preflight %q: %v %s", version, err, output)
		}
	}
}

func TestLocalPublisherRefusesUnboundTagsBeforeTransfer(t *testing.T) {
	script, err := filepath.Abs("../../scripts/release-publish-local.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"lightweight", "old_main", "remote_mismatch"} {
		t.Run(state, func(t *testing.T) {
			root := t.TempDir()
			fakeGit := `#!/bin/sh
case "$*" in
  'fetch '*) exit 0 ;;
  'cat-file -t '*) if [ "$TAG_STATE" = lightweight ]; then echo commit; else echo tag; fi ;;
  'rev-parse refs/tags/v0.1.0^{commit}') printf '%040d\n' 1 ;;
  'rev-parse refs/remotes/origin/main') if [ "$TAG_STATE" = old_main ]; then printf '%040d\n' 2; else printf '%040d\n' 1; fi ;;
  'rev-parse refs/tags/v0.1.0') printf '%040d\n' 3 ;;
  'ls-remote '*) printf '%040d\trefs/tags/v0.1.0\n%040d\trefs/tags/v0.1.0^{}\n' 4 1 ;;
  *) echo "unexpected git: $*" >&2; exit 99 ;;
esac
`
			for name, body := range map[string]string{
				"git":   fakeGit,
				"uname": "#!/bin/sh\ncase $1 in -s) echo Darwin;; -m) echo arm64;; esac\n",
				"scp":   "#!/bin/sh\ntouch \"$TRANSFER_MARKER\"\nexit 99\n",
				"go":    "#!/bin/sh\nexit 0\n", "make": "#!/bin/sh\nexit 0\n",
				"node": "#!/bin/sh\nexit 0\n", "ssh-keygen": "#!/bin/sh\nexit 0\n",
				"gh": "#!/bin/sh\nexit 99\n", "shasum": "#!/bin/sh\nexit 0\n",
			} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0700); err != nil {
					t.Fatal(err)
				}
			}
			marker := filepath.Join(root, "transferred")
			cmd := exec.Command("bash", script, "0.1.0")
			cmd.Env = append(os.Environ(), "PATH="+root+":"+os.Getenv("PATH"), "COMPOUND_RELEASE_STAGE=publisher@example.invalid:/releases", "TAG_STATE="+state, "TRANSFER_MARKER="+marker)
			output, err := cmd.CombinedOutput()
			want := map[string]string{"lightweight": "tag must exist and be annotated", "old_main": "tag must equal the exact origin/main tip", "remote_mismatch": "remote annotated tag differs"}[state]
			if err == nil || !strings.Contains(string(output), want) {
				t.Fatalf("tag refusal %s: %v %s", state, err, output)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("transferred candidate before tag checks passed")
			}
		})
	}
}

func TestLocalPublisherRequiresPassedAcceptanceReportBeforeSigning(t *testing.T) {
	body, err := os.ReadFile("../../scripts/release-publish-local.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(body)
	marker := "node --input-type=module - \"$root/darwin-acceptance/installed-acceptance.json\" \"$commit\" \"$source/scripts/installed-release-acceptance.mjs\" \"$source/scripts/stranger-check.mjs\" <<'NODE'\n"
	start := strings.Index(script, marker)
	if start < 0 {
		t.Fatal("publisher must consume its expected acceptance report before signing")
	}
	end := strings.Index(script[start+len(marker):], "\nNODE\n")
	if end < 0 {
		t.Fatal("missing report validation body")
	}
	validation := script[start+len(marker) : start+len(marker)+end]
	if start >= strings.Index(script, "ssh-keygen -Y sign") {
		t.Fatal("report validation must precede signing")
	}
	for _, name := range []string{"passed", "missing", "malformed", "failed", "wrong-candidate", "wrong-runner", "wrong-stranger-check", "missing-stranger-check", "wrong-platform", "empty-checks", "rejected-check", "empty-steps", "external-effects"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			runner := filepath.Join(root, "runner.mjs")
			runnerBody := []byte("// synthetic acceptance runner\n")
			if err := os.WriteFile(runner, runnerBody, 0600); err != nil {
				t.Fatal(err)
			}
			stranger := filepath.Join(root, "stranger-check.mjs")
			strangerBody := []byte("// synthetic stranger check\n")
			if err := os.WriteFile(stranger, strangerBody, 0600); err != nil {
				t.Fatal(err)
			}
			report := map[string]any{
				"schema_version": "compound.release_installed_acceptance.v0.1", "status": "passed", "candidate": releaseFixtureCommit,
				"test_runner_sha256":    fmt.Sprintf("%x", sha256.Sum256(runnerBody)),
				"stranger_check_sha256": fmt.Sprintf("%x", sha256.Sum256(strangerBody)),
				"native":                map[string]any{"platform": "darwin", "arch": "arm64"},
				"steps":                 []any{map[string]any{"name": "installed-version", "exit_code": 0}},
				"checks":                []any{map[string]any{"gate": "installation_first_use", "passed": true}},
				"external_effects":      []any{},
			}
			switch name {
			case "failed":
				report["status"] = "failed"
			case "wrong-candidate":
				report["candidate"] = strings.Repeat("a", 40)
			case "wrong-runner":
				report["test_runner_sha256"] = strings.Repeat("0", 64)
			case "wrong-stranger-check":
				report["stranger_check_sha256"] = strings.Repeat("0", 64)
			case "missing-stranger-check":
				delete(report, "stranger_check_sha256")
			case "wrong-platform":
				report["native"] = map[string]any{"platform": "linux", "arch": "amd64"}
			case "empty-checks":
				report["checks"] = []any{}
			case "rejected-check":
				report["checks"] = []any{map[string]any{"gate": "installation_first_use", "passed": false}}
			case "empty-steps":
				report["steps"] = []any{}
			case "external-effects":
				report["external_effects"] = []any{"unexpected"}
			}
			file := filepath.Join(root, "installed-acceptance.json")
			if name != "missing" {
				data, err := json.Marshal(report)
				if err != nil {
					t.Fatal(err)
				}
				if name == "malformed" {
					data = []byte("{")
				}
				if err := os.WriteFile(file, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("node", "--input-type=module", "-", file, releaseFixtureCommit, runner, stranger)
			cmd.Stdin = strings.NewReader(validation)
			output, err := cmd.CombinedOutput()
			if name == "passed" && err != nil {
				t.Fatalf("passed report refused: %v %s", err, output)
			}
			if name != "passed" && err == nil {
				t.Fatalf("accepted %s report", name)
			}
		})
	}
}

const notesFixtureChangelog = `# Changelog

## [Unreleased]

### Added
- unreleased fixture entry

## [0.2.0] - 2030-01-02

Plain summary of the fixture release.

### Fixed
- fixture fix that ships in 0.2.0

## [0.1.9] - 2030-01-01

### Added
- older fixture entry that must not appear
`

func runNotesOnly(t *testing.T, changelog, version string) (string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "CHANGELOG.md")
	if err := os.WriteFile(path, []byte(changelog), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "../../scripts/release-publish-local.sh", "--notes-only", path, version,
		strings.Repeat("a", 40), "12", "SHA256:fixture-fingerprint", "example-owner/example-repo")
	cmd.Env = append(os.Environ(), "PATH=/usr/bin:/bin")
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func TestReleaseNotesComeFromTheVersionChangelogSection(t *testing.T) {
	notes, err := runNotesOnly(t, notesFixtureChangelog, "0.2.0")
	if err != nil {
		t.Fatalf("notes builder failed: %v\n%s", err, notes)
	}
	if !strings.HasPrefix(notes, "Plain summary of the fixture release.\n\n### Fixed\n- fixture fix that ships in 0.2.0\n\n## Install\n") {
		t.Fatalf("notes do not start with the 0.2.0 section body:\n%s", notes)
	}
	for _, want := range []string{
		"curl -fsSL https://raw.githubusercontent.com/example-owner/example-repo/main/scripts/get.sh | sh\n",
		"| COMPOUND_VERSION=0.2.0 sh\n",
		"## Verification\n",
		"compound 0.2.0, commit " + strings.Repeat("a", 40) + ", Woodpecker pipeline 12.",
		"fingerprint: SHA256:fixture-fingerprint.",
		"See docs/release.md and SECURITY.md at tag v0.2.0",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}
	for _, unwanted := range []string{"older fixture entry", "unreleased fixture entry", "## [0.1.9]", "The maintainer must review this draft"} {
		if strings.Contains(notes, unwanted) {
			t.Errorf("notes contain %q:\n%s", unwanted, notes)
		}
	}
}

func TestReleaseNotesKeepHeadingsInsideCodeFences(t *testing.T) {
	for name, section := range map[string]string{
		"back-ticks":                "Example:\n\n```md\n## [not a heading] inside code\n```\nafter the code block",
		"tildes":                    "Example:\n\n~~~md\n## [not a heading] inside code\n~~~\nafter the code block",
		"indented fence":            "- item\n  ```sh\n## [at column 0 inside an indented fence]\n   ```\nafter the code block",
		"four ticks around three":   "````md\n```\n## [inside the outer fence]\n```\n````\nafter the code block",
		"closing line with spaces":  "```\n## [not a heading]\n```   \nafter the code block",
		"ticks inside an info line": "```inline``` starts a prose line\nafter it",
	} {
		t.Run(name, func(t *testing.T) {
			notes, err := runNotesOnly(t, "# Changelog\n\n## [0.2.0] - 2030-01-02\n\n"+section+"\n\n## [0.1.9]\n- old\n", "0.2.0")
			if err != nil {
				t.Fatalf("notes builder failed: %v\n%s", err, notes)
			}
			if !strings.HasPrefix(notes, section+"\n\n## Install\n") || strings.Contains(notes, "- old") {
				t.Fatalf("the section was cut or ran on:\n%s", notes)
			}
		})
	}
}

func TestReleaseNotesRefuseACodeFenceThatIsNeverClosed(t *testing.T) {
	for name, section := range map[string]string{
		"back-ticks":               "```md\n## [not a heading]\nlast line",
		"closed by a shorter run":  "````md\n## [not a heading]\n```\nlast line",
		"closed by the other mark": "~~~\n## [not a heading]\n```\nlast line",
	} {
		t.Run(name, func(t *testing.T) {
			output, err := runNotesOnly(t, "# Changelog\n\n## [0.2.0] - 2030-01-02\n\n"+section+"\n\n## [0.1.9]\n- old\n", "0.2.0")
			if err == nil || !strings.Contains(output, "CHANGELOG.md has a code fence that is never closed") || strings.Contains(output, "## Install") {
				t.Fatalf("an unclosed code fence was not refused: %v\n%s", err, output)
			}
		})
	}
}

func TestReleaseNotesFromTheRealChangelogAreUnchanged(t *testing.T) {
	body, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	var section []string
	found := false
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(strings.TrimLeft(line, " "), "```") || strings.HasPrefix(strings.TrimLeft(line, " "), "~~~") {
			t.Fatalf("CHANGELOG.md now holds a code fence; build the expected 0.1.2 notes another way: %q", line)
		}
		if strings.HasPrefix(line, "## [") {
			if found {
				break
			}
			found = strings.HasPrefix(line, "## [0.1.2]")
			continue
		}
		if found {
			section = append(section, line)
		}
	}
	plain := "## [0.1.2]\n" + strings.Join(section, "\n") + "\n"
	want, err := runNotesOnly(t, plain, "0.1.2")
	if err != nil {
		t.Fatalf("notes from the plain 0.1.2 section: %v\n%s", err, want)
	}
	got, err := runNotesOnly(t, string(body), "0.1.2")
	if err != nil {
		t.Fatalf("notes from CHANGELOG.md: %v\n%s", err, got)
	}
	if got != want || !strings.HasPrefix(got, strings.TrimSpace(strings.Join(section, "\n"))+"\n\n## Install\n") {
		t.Fatalf("0.1.2 notes from CHANGELOG.md differ from its section:\n%s", got)
	}
}

func TestReleaseNotesRefuseAVersionWithoutAChangelogSection(t *testing.T) {
	for _, version := range []string{"0.3.0", "0.2", "0.2.00"} {
		output, err := runNotesOnly(t, notesFixtureChangelog, version)
		if err == nil {
			t.Fatalf("notes for %s built without a changelog section:\n%s", version, output)
		}
	}
	output, _ := runNotesOnly(t, notesFixtureChangelog, "0.3.0")
	if !strings.Contains(output, "CHANGELOG.md has no ## [0.3.0] section") || strings.Contains(output, "## Install") {
		t.Fatalf("missing-section refusal was unclear:\n%s", output)
	}
	empty, err := runNotesOnly(t, "# Changelog\n\n## [0.4.0] - 2030-02-01\n\n## [0.3.9]\n- old\n", "0.4.0")
	if err == nil {
		t.Fatalf("notes built from an empty section:\n%s", empty)
	}
}

func TestLocalPublisherChecksTheChangelogBeforeCreatingAnything(t *testing.T) {
	body, err := os.ReadFile("../../scripts/release-publish-local.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(body)
	check := strings.Index(script, `changelog_section <(git show "$commit:CHANGELOG.md") "$version"`)
	if check < 0 || check > strings.Index(script, "root=$(mktemp -d)") || check > strings.Index(script, "scp -r") {
		t.Fatal("publisher must refuse a version without a changelog section before it transfers or creates anything")
	}
	notes := strings.Index(script, `write_release_notes "$source/CHANGELOG.md"`)
	if notes < 0 || notes > strings.Index(script, "gh release create") {
		t.Fatal("publisher must write notes from the tag's changelog before it creates the draft")
	}
}
