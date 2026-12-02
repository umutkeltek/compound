package release

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const plainGuidePath = "../../docs/plain-guide.md"

func readRepoText(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func assistantSentence(t *testing.T, name, text string) string {
	t.Helper()
	var found []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "> Install Compound for me: ") {
			found = append(found, line)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s holds %d install sentences for an assistant, want exactly 1", name, len(found))
	}
	return found[0]
}

func TestPlainGuideSentenceMatchesTheInstallLine(t *testing.T) {
	readme := readRepoText(t, "../../README.md")
	guide := readRepoText(t, plainGuidePath)
	fromReadme := assistantSentence(t, "README.md", readme)
	fromGuide := assistantSentence(t, "docs/plain-guide.md", guide)
	if fromReadme != fromGuide {
		t.Fatalf("README and plain guide give different sentences:\n%s\n%s", fromReadme, fromGuide)
	}
	command := regexp.MustCompile("(?m)^curl -fsSL \\S+/scripts/get\\.sh \\| sh$").FindString(readme)
	if command == "" {
		t.Fatal("README has no one-line install command")
	}
	if !strings.Contains(fromGuide, `run "`+command+`" and then tell me in plain words what it changed.`) {
		t.Fatalf("the sentence does not run the README's install line %q:\n%s", command, fromGuide)
	}
	if _, err := os.Stat(getScriptPath); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readme, "(docs/plain-guide.md)") {
		t.Fatal("README does not link docs/plain-guide.md")
	}
	if !strings.Contains(readRepoText(t, "../../docs/getting-started.md"), "(plain-guide.md)") {
		t.Fatal("getting started does not link the plain guide")
	}
}

func TestPlainGuideUsesNoTechnicalWords(t *testing.T) {
	guide := readRepoText(t, plainGuidePath)
	prose := regexp.MustCompile(`\]\([^)]*\)`).ReplaceAllString(guide, "]")
	prose = regexp.MustCompile("(?m)^> Install Compound for me: .*$").ReplaceAllString(prose, "")
	banned := regexp.MustCompile(`(?i)\b(hooks?|harness(es)?|receipts?|envelopes?|cli|repository|repositories|sessions?|binary|binaries)\b`)
	path := regexp.MustCompile(`\bPATH\b`)
	for i, line := range strings.Split(prose, "\n") {
		if hit := banned.FindString(line); hit != "" {
			t.Errorf("docs/plain-guide.md:%d uses %q: %s", i+1, hit, line)
		}
		if path.MatchString(line) {
			t.Errorf("docs/plain-guide.md:%d uses PATH: %s", i+1, line)
		}
	}
	if lines := strings.Count(guide, "\n"); lines > 80 {
		t.Fatalf("docs/plain-guide.md has %d lines; the guide must fit on two screens (80 lines)", lines)
	}
}

func TestPlainGuidePlatformsMatchTheInstaller(t *testing.T) {
	script := readRepoText(t, getScriptPath)
	arms := regexp.MustCompile(`(?m)^[ \t]+(\S[^)\n]*)\) platform=(\S+) ;;$`).FindAllStringSubmatch(script, -1)
	got := map[string]string{}
	for _, arm := range arms {
		got[arm[2]] = arm[1]
	}
	want := map[string]string{"darwin_arm64": "Darwin/arm64", "linux_amd64": "Linux/x86_64 | Linux/amd64"}
	if len(got) != len(want) {
		t.Fatalf("get.sh installs on %v; update the platform lines in README.md and docs/plain-guide.md", got)
	}
	for platform, match := range want {
		if got[platform] != match {
			t.Fatalf("get.sh platform %s matches %q, want %q; update the platform lines", platform, got[platform], match)
		}
	}
	for name, text := range map[string]string{"README.md": readRepoText(t, "../../README.md"), "docs/plain-guide.md": readRepoText(t, plainGuidePath)} {
		flat := strings.Join(strings.Fields(text), " ")
		for _, phrase := range []string{"Apple chip", "macOS 15 or newer", "Intel or AMD 64-bit", "Windows is not supported yet."} {
			if !strings.Contains(flat, phrase) {
				t.Errorf("%s does not say %q", name, phrase)
			}
		}
	}
}
