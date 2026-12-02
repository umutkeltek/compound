package release

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const plainGuidePath = "../../docs/plain-guide.md"
const readFirstPrefix = "> Before you install anything, download the install script from "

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
		if strings.HasPrefix(line, readFirstPrefix) {
			found = append(found, line)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s holds %d read-first install sentences for an assistant, want exactly 1", name, len(found))
	}
	return found[0]
}

func TestPlainGuideSentenceMatchesTheInstallLine(t *testing.T) {
	readme := readRepoText(t, "../../README.md")
	guide := readRepoText(t, plainGuidePath)
	fromGuide := assistantSentence(t, "docs/plain-guide.md", guide)
	if strings.Contains(readme, strings.TrimPrefix(readFirstPrefix, "> ")) {
		t.Fatal("README holds the read-first sentence; it lives only in docs/plain-guide.md, after who can use Compound and what it records")
	}
	if !strings.Contains(guide, `**"Yes, run the copy you just read."**`) {
		t.Fatal("docs/plain-guide.md lacks the reply that runs the same copy the assistant read")
	}
	for _, before := range []string{"## Can you use it?", "## What Compound records"} {
		if i := strings.Index(guide, before); i < 0 || i > strings.Index(guide, fromGuide) {
			t.Fatalf("docs/plain-guide.md must say %q before the sentence to paste", before)
		}
	}
	command := regexp.MustCompile("(?m)^curl -fsSL \\S+/scripts/get\\.sh \\| sh$").FindString(readme)
	if command == "" {
		t.Fatal("README has no one-line install command")
	}
	script := strings.TrimSuffix(strings.TrimPrefix(command, "curl -fsSL "), " | sh")
	for _, part := range []string{
		readFirstPrefix + script + " ",
		"https://github.com/umutkeltek/compound",
		" into a file without running it, and read that file.",
		"what it downloads, what it adds or changes on this computer, which assistants it connects, and how I can turn it off again.",
		"Then ask me whether to run that same file.",
	} {
		if !strings.Contains(fromGuide, part) {
			t.Fatalf("the read-first sentence lacks %q (install line %q):\n%s", part, command, fromGuide)
		}
	}
	for _, runsAtOnce := range []string{" | sh", "permission, say yes", "Install Compound for me"} {
		for name, text := range map[string]string{"README.md": readme, "docs/plain-guide.md": guide} {
			if name == "README.md" && runsAtOnce == " | sh" {
				continue
			}
			if strings.Contains(text, runsAtOnce) {
				t.Errorf("%s still holds %q: a reader must hear what the install does before anything runs", name, runsAtOnce)
			}
		}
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
	prose = regexp.MustCompile("(?m)^> .*$").ReplaceAllString(prose, "")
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
	if lines := strings.Count(guide, "\n"); lines > 115 {
		t.Fatalf("docs/plain-guide.md has %d lines; the guide must stay short (115 lines)", lines)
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
func TestPlainGuideNeverSaysAgentJargon(t *testing.T) {
	guide := readRepoText(t, plainGuidePath)
	jargon := regexp.MustCompile(`(?i)coding[\s-]+agents?|harness`)
	for i, line := range strings.Split(guide, "\n") {
		if hit := jargon.FindString(line); hit != "" {
			t.Errorf("docs/plain-guide.md:%d says %q: %s", i+1, hit, line)
		}
	}
	readme := readRepoText(t, "../../README.md")
	start := strings.Index(readme, "**Not a terminal person?**")
	if start < 0 {
		t.Fatal(`README has no "Not a terminal person?" block`)
	}
	if install := strings.Index(readme, "\ncurl -fsSL "); install < 0 || start > install || start < strings.Index(readme, "## Install") {
		t.Fatal(`the README's "Not a terminal person?" pointer must stand under the install heading, above the install command`)
	}
	block := readme[start:]
	if end := strings.Index(block, "\n```"); end >= 0 {
		block = block[:end]
	}
	if strings.Contains(block, "\n> ") || strings.Contains(block, "curl ") {
		t.Fatalf("the README block must only point to the plain guide, with no sentence to paste:\n%s", block)
	}
	if !strings.Contains(block, "(docs/plain-guide.md)") {
		t.Fatalf("the README block does not link the plain guide:\n%s", block)
	}
}
func TestPlainGuideTurnOffCoversEveryAssistant(t *testing.T) {
	guide := readRepoText(t, plainGuidePath)
	const want = `> Turn off Compound for every assistant: run "compound hook uninstall" with nothing after it, then run "compound init --check" and tell me what it says.`
	if !strings.Contains(guide, "\n"+want+"\n") {
		t.Fatalf("docs/plain-guide.md lacks the turn-off sentence for every assistant:\n%s", want)
	}
	if !strings.Contains(guide, "Delete nothing until I say yes.") || !strings.Contains(guide, "turn it off and delete nothing") {
		t.Fatal("docs/plain-guide.md must offer turning off without deleting, and ask for a yes before any delete")
	}
	if strings.Contains(guide, "--harness") {
		t.Fatal("docs/plain-guide.md names --harness: that turns Compound off for one assistant only")
	}
}
