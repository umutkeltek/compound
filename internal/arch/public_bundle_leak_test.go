package arch

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindPublicBundleLeaksRefusesEachKind(t *testing.T) {
	cases := []struct {
		name string
		line string
		kind string
	}{
		{"dollar sign before amount", "the plan costs " + "$" + "40 a month", "money amount"},
		{"single-digit dollar amount", "only " + "$" + "5 a month", "money amount"},
		{"single-digit dollar amount at line end", "it costs " + "$" + "5", "money amount"},
		{"euro sign after amount", "about 1.200 " + "€" + " in total", "money amount"},
		{"pound sign with decimals", "paid " + "£" + "12.50", "money amount"},
		{"currency code before amount", "limit " + "USD" + " 300", "money amount"},
		{"currency code after amount", "limit 300" + "EUR", "money amount"},
		{"amount in dollars", "spent 25 " + "dollars", "money amount"},
		{"real-looking e-mail", "write to " + "dana" + "@" + "smallshop" + ".co", "e-mail address"},
		{"reserved e-mail is still refused here", "write to dana" + "@" + "example.com", "e-mail address"},
		{"IPv4 address", "server at 203.0." + "113.7 answers", "IP address"},
		{"IPv6 address", "listen on fe80" + "::1 only", "IP address"},
		{"full IPv6 address", "addr 2001:db8:0:0:" + "0:0:0:1 here", "IP address"},
		{"dot-local host", "open printer" + ".local in a browser", "private host name"},
		{"dot-internal host", "the wiki at wiki" + "." + "corp" + "." + "inter" + "nal", "private host name"},
		{"macOS home path", "saved in /Us" + "ers/dana/notes", "home or volume path"},
		{"Linux home path", "saved in /ho" + "me/dana/notes", "home or volume path"},
		{"external volume", "copied to /Vol" + "umes/Backup/2026", "home or volume path"},
		{"Windows home path", `see C:\Us` + `ers\dana\Desktop`, "home or volume path"},
		{"international phone", "call +44 20 " + "7946 0958", "phone number"},
		{"US phone with area code", "call (555) " + "010-0199", "phone number"},
		{"dotted phone", "call 555.010." + "0199", "phone number"},
		{"dollar sign after amount", "the plan costs 100" + "$" + " a month", "money amount"},
		{"lower-case code after amount", "about 100 " + "usd" + " in total", "money amount"},
		{"lira code after amount", "paid 40 " + "TL" + " for it", "money amount"},
		{"lower-case code before amount", "limit " + "eur" + " 40 a month", "money amount"},
		{"no-break space inside amount", "about 1" + "\u00a0" + "200 " + "€", "money amount"},
		{"thin space before sign", "about 40" + "\u2009" + "€", "money amount"},
		{"narrow space after sign", "€" + "\u202f" + "40 a month", "money amount"},
		{"amount in lira", "spent 300 " + "lira", "money amount"},
		{"amount in pounds", "spent 25 " + "pounds", "money amount"},
		{"amount in bucks", "spent 25 " + "bucks", "money amount"},
		{"bracketed at", "write to dana " + "[at]" + " smallshop.co", "e-mail address"},
		{"spelled at and dot", "write to dana " + "at" + " smallshop " + "dot" + " co", "e-mail address"},
		{"private range with a placeholder", "the router is at 192.168." + "1.x", "IP address"},
		{"defanged address", "the router is at 192[.]168[.]" + "1[.]20", "IP address"},
		{"dot-lan host", "open nas" + ".lan in a browser", "private host name"},
		{"tailnet host", "open box.tail1234" + ".ts.net in a browser", "private host name"},
		{"file URL to a home folder", "open file:///Us" + "ers/dana/notes.md", "home or volume path"},
		{"WSL path to a Windows home", "cd /mnt/c/Us" + "ers/dana/notes", "home or volume path"},
		{"tilde path with a project name", "cd ~/Pro" + "jects/orchard-books", "home or volume path"},
		{"drive path with a folder name", `copy to D:\Da` + `ta\dana`, "home or volume path"},
		{"local mobile with spaces", "call 0555 010 " + "20 30", "phone number"},
		{"local landline with spaces", "ring 020 7946 " + "0958", "phone number"},
		{"two-digit area code with spaces", "number 06 12 34 " + "56 78", "phone number"},
		{"pounds still money without a weight", "it cost 5 " + "pounds" + " in total", "money amount"},
		{"single shell-like amount in prose", "the fee is " + "$" + "1 per page", "money amount"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			leaks := findPublicBundleLeaks(tc.line)
			for _, leak := range leaks {
				if leak.kind == tc.kind {
					return
				}
			}
			t.Fatalf("findPublicBundleLeaks(%q) = %+v, want a %q leak", tc.line, leaks, tc.kind)
		})
	}
}

func TestFindPublicBundleLeaksKeepsFalseAlarmsLow(t *testing.T) {
	clean := []string{
		"Order 40 binders from the usual supplier.",
		"Set month_limit to 80 in budget.json; the currency field says which money.",
		"Written on 2026-12-01 at 12:30:45 for version v1.2.3.",
		"Run `go test ./internal/arch -count=1` from the repository root.",
		"Tools often live in ~/.local/bin on Linux.",
		"Call std::vector or Foo::bar in C++ and Rust examples.",
		"Test hosts use .invalid and .example names, never real ones.",
		"A file under /Users/example/notes or /home/tester stays a made-up example.",
		"Diff stats such as +12 -3 or a score of +0.5 are not phone numbers.",
		"Ticket PO-2231 and step 3 of 5 are plain numbers.",
		"Use $HOME or ${COMPOUND_HOME} in a shell command.",
		`git diff --name-only "$1" "$2" | xargs -n1 dirname`,
		"Open the page on 127.0.0.1 or ::1 on your own computer.",
		"Try 3 times, then stop.",
		"localhost is a machine word, not a private host.",
		"| Column | Value |",
		"|---|:---:|",
		"echo $1 $2",
		"TRY 3 times",
		"CAD 2D",
		"version 1.2." + "3.4",
		"items[::2]",
		"settings" + ".local.json",
		".env" + ".local",
		"+2030-03-01",
		"100-200-" + "3000",
		"Copy the folder to ~/.claude/skills/<skill-name>/SKILL.md or ~/Projects/<your-project>.",
		"Read the invoice 0012 and the step 3 of 5.",
		"Keep the file at ~/Documents/my-rules.md and point every agent at it.",
		"echo $1",
		"Buy 5 pounds of flour for the week.",
		"Use threading" + ".local() for per-thread state.",
	}
	for _, line := range clean {
		if leaks := findPublicBundleLeaks(line); len(leaks) != 0 {
			t.Errorf("findPublicBundleLeaks(%q) = %+v, want no leak", line, leaks)
		}
	}
}

func publicBundleFails(findings []Finding) []Finding {
	var out []Finding
	for _, finding := range findings {
		if finding.Check == "doc-leak" && finding.Severity == Fail && strings.Contains(finding.Message, "public bundle refuses") {
			out = append(out, finding)
		}
	}
	return out
}

func TestCheckDocLeakPublicBundleRefusesPlantedLeaksInCopyOfRealSkill(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(repoRoot, "skills", "working-methods", "plain-writing", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	repo, runGit := newDocLeakGitRepo(t)
	rel := filepath.Join("skills", "working-methods", "plain-writing", "SKILL.md")
	docsRel := filepath.Join("docs", "copy-of-plain-writing.md")
	write := func(path, text string) {
		t.Helper()
		mustWriteArchFixture(t, repo, path, text)
		runGit("add", "--", path)
	}

	write(rel, string(body))
	if fails := publicBundleFails(checkDocLeak(repo, true)); len(fails) != 0 {
		t.Fatalf("clean copy of a real skill must pass: %+v", fails)
	}

	plants := []struct {
		kind string
		line string
	}{
		{"money amount", "The plan costs " + "$" + "49 a month."},
		{"e-mail address", "Mail " + "dana" + "@" + "smallshop" + ".co for help."},
		{"home or volume path", "Notes live in /Us" + "ers/dana/notes."},
	}
	for _, plant := range plants {
		write(rel, string(body)+"\n"+plant.line+"\n")
		fails := publicBundleFails(checkDocLeak(repo, true))
		if len(fails) != 1 || !strings.Contains(fails[0].Message, "public bundle refuses "+plant.kind) {
			t.Fatalf("planted %s: want exactly one public bundle refusal of that kind, got %+v", plant.kind, fails)
		}
		write(docsRel, string(body)+"\n"+plant.line+"\n")
		if outside := publicBundleFails(checkDocLeak(repo, true)); len(outside) != 1 {
			t.Fatalf("planted %s outside the bundle must not add a public bundle refusal: %+v", plant.kind, outside)
		}
		write(docsRel, "clean\n")
	}

	write(rel, string(body))
	if fails := publicBundleFails(checkDocLeak(repo, true)); len(fails) != 0 {
		t.Fatalf("after the plants are removed the copy must pass again: %+v", fails)
	}
}

func TestPublicBundleScanPrefixesNameRealFolders(t *testing.T) {
	for _, prefix := range publicBundleLeakScanPrefixes {
		info, err := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(prefix)))
		if err != nil || !info.IsDir() {
			t.Errorf("public bundle prefix %q is not a folder in the repository: %v", prefix, err)
		}
	}
}

func readSkillFrontmatter(t *testing.T, path string) (map[string]string, int) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fields := map[string]string{}
	scanner := bufio.NewScanner(f)
	lines, state := 0, "start"
	for scanner.Scan() {
		lines++
		line := scanner.Text()
		switch {
		case state == "start" && line == "---":
			state = "inside"
		case state == "start":
			t.Fatalf("%s: frontmatter must open with --- on the first line", path)
		case state == "inside" && line == "---":
			state = "body"
		case state == "inside":
			key, value, ok := strings.Cut(line, ":")
			if !ok || strings.HasPrefix(line, " ") {
				continue
			}
			value = strings.TrimSpace(value)
			value = strings.TrimSuffix(strings.TrimPrefix(value, `"`), `"`)
			fields[strings.TrimSpace(key)] = value
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if state != "body" {
		t.Fatalf("%s: frontmatter is not closed with ---", path)
	}
	return fields, lines
}

func TestPublicBundleSkillsSayWhenToLoadThem(t *testing.T) {
	for _, prefix := range publicBundleLeakScanPrefixes {
		bundle := filepath.Join(repoRoot, filepath.FromSlash(prefix))
		readme, err := os.ReadFile(filepath.Join(bundle, "README.md"))
		if err != nil {
			t.Fatalf("%s: bundle README for people is missing: %v", prefix, err)
		}
		entries, err := os.ReadDir(bundle)
		if err != nil {
			t.Fatal(err)
		}
		skills := 0
		for _, entry := range entries {
			if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			skills++
			path := filepath.Join(bundle, entry.Name(), "SKILL.md")
			if _, err := os.Stat(path); err != nil {
				t.Errorf("%s/%s: folder has no SKILL.md", prefix, entry.Name())
				continue
			}
			fields, lines := readSkillFrontmatter(t, path)
			if fields["name"] != entry.Name() {
				t.Errorf("%s/%s: frontmatter name %q must equal the folder name", prefix, entry.Name(), fields["name"])
			}
			desc := fields["description"]
			if !strings.Contains(strings.ToLower(desc), "use when") {
				t.Errorf("%s/%s: description must say when to load the skill (\"Use when ...\"), got %q", prefix, entry.Name(), desc)
			}
			if lines > 120 {
				t.Errorf("%s/%s: SKILL.md has %d lines, the bundle keeps each skill at 120 or fewer", prefix, entry.Name(), lines)
			}
			if !strings.Contains(string(readme), "("+entry.Name()+"/SKILL.md)") {
				t.Errorf("%s: README does not link %s/SKILL.md", prefix, entry.Name())
			}
		}
		if skills == 0 {
			t.Errorf("%s: bundle has no skills", prefix)
		}
	}
}
