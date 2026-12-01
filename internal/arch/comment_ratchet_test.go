package arch

import (
	"bufio"
	"fmt"
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	numparse "strconv"
	"strings"
	"testing"
)

const (
	commentRatchetBaseline  = "comment-ratchet-baseline.tsv"
	commentRatchetUpdateEnv = "COMPOUND_COMMENT_RATCHET_UPDATE"
	commentRatchetListEnv   = "COMPOUND_COMMENT_RATCHET_LIST"
	commentRatchetUpdateCmd = "COMPOUND_COMMENT_RATCHET_UPDATE=1 go test ./internal/arch -run 'TestCommentRatchet$'"
)

type commentScan struct {
	comment map[int]bool
	code    map[int]bool
}

func newCommentScan() commentScan {
	return commentScan{comment: map[int]bool{}, code: map[int]bool{}}
}

func (s commentScan) pure() int {
	n := 0
	for line := range s.comment {
		if !s.code[line] {
			n++
		}
	}
	return n
}

type commentLexer func([]byte) commentScan

var (
	commentExemptPath = regexp.MustCompile(`^operator/|(^|/)(testdata|fixtures|node_modules|vendor)/`)
	generatedSource   = regexp.MustCompile(`(?m)^(//|#) Code generated .* DO NOT EDIT\.?\s*$`)
	heredocStart      = regexp.MustCompile(`^<<-?\s*(?:'([A-Za-z_][A-Za-z0-9_]*)'|"([A-Za-z_][A-Za-z0-9_]*)"|\\?([A-Za-z_][A-Za-z0-9_]*))`)
)

var (
	goDirectivePrefixes     = []string{"//go:", "//line ", "/*line ", "//export ", "//extern ", "//nolint", "//lint:", "// +build", "//sys ", "//sysnb "}
	goExampleOutputPrefixes = []string{"// Output:", "// Unordered output:"}
	cStyleDirectivePrefixes = []string{"@ts-", "eslint-", "eslint ", "global ", "<reference", "#__PURE__", "@__PURE__", "@vite-ignore", "prettier-ignore", "biome-ignore", "istanbul ignore", "c8 ignore", "@jsx", "swiftlint:", "webpack"}
	pythonDirectivePrefixes = []string{"noqa", "type:", "pragma", "pyright:", "ruff:", "fmt:", "pylint:", "mypy:", "isort:"}
	shellDirectivePrefixes  = []string{"shellcheck", "shfmt"}
	jsRegexKeywords         = map[string]bool{"return": true, "typeof": true, "instanceof": true, "in": true, "of": true, "new": true, "delete": true, "void": true, "throw": true, "case": true, "do": true, "else": true, "yield": true, "await": true}
)

func commentRatchetTarget(rel string) (commentLexer, string) {
	if commentExemptPath.MatchString(rel) {
		return nil, ""
	}
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".go":
		return scanGoComments, "go"
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
		return func(src []byte) commentScan { return scanCStyleComments(src, true) }, "ts/js"
	case ".swift":
		return func(src []byte) commentScan { return scanCStyleComments(src, false) }, "swift"
	case ".py":
		return scanPythonComments, "python"
	case ".sh", ".bash", ".zsh":
		return scanShellComments, "shell"
	}
	return nil, ""
}

func scanCommentFile(root, rel string) (commentScan, string, bool) {
	lex, lang := commentRatchetTarget(rel)
	if lex == nil {
		return commentScan{}, "", false
	}
	src, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return commentScan{}, "", false
	}
	if generatedSource.Match(src[:min(len(src), 4096)]) {
		return commentScan{}, "", false
	}
	return lex(src), lang, true
}

func markCommentLines(lines map[int]bool, start int, text string) {
	end := start + strings.Count(text, "\n")
	for line := start; line <= end; line++ {
		lines[line] = true
	}
}

func hasAnyPrefix(text string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

func scanGoComments(src []byte) commentScan {
	out := newCommentScan()
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, func(token.Position, string) {}, scanner.ScanComments)
	outputLine := -2
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return out
		}
		line := file.Line(pos)
		switch {
		case tok == token.COMMENT && (hasAnyPrefix(lit, goExampleOutputPrefixes) || (strings.HasPrefix(lit, "//") && line == outputLine+1)):
			outputLine = line
		case tok == token.COMMENT:
			if !hasAnyPrefix(lit, goDirectivePrefixes) {
				markCommentLines(out.comment, line, lit)
			}
		case tok == token.SEMICOLON && lit == "\n":
		default:
			markCommentLines(out.code, line, lit)
		}
	}
}

func isJSIdentByte(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func jsRegexAllowed(prev byte, word string) bool {
	if word != "" {
		return jsRegexKeywords[word]
	}
	switch prev {
	case 0:
		return true
	case ')', ']', 'a', '<':
		return false
	}
	return true
}

func cStyleDirective(text string) bool {
	return hasAnyPrefix(strings.TrimSpace(strings.TrimLeft(text, "/*")), cStyleDirectivePrefixes)
}

func scanCStyleComments(src []byte, regexAware bool) commentScan {
	out := newCommentScan()
	line := 1
	frames := []int{0}
	templates := []bool{false}
	prev := byte(0)
	word := ""
	n := len(src)
	for i := 0; i < n; {
		c := src[i]
		top := len(frames) - 1
		if templates[top] {
			switch {
			case c == '\\':
				if i+1 < n && src[i+1] == '\n' {
					line++
				}
				out.code[line] = true
				i += 2
			case c == '\n':
				line++
				i++
			case c == '`':
				frames, templates = frames[:top], templates[:top]
				out.code[line] = true
				prev, word = 'a', ""
				i++
			case c == '$' && i+1 < n && src[i+1] == '{':
				frames, templates = append(frames, 0), append(templates, false)
				out.code[line] = true
				prev, word = '{', ""
				i += 2
			default:
				if c != ' ' && c != '\t' && c != '\r' {
					out.code[line] = true
				}
				i++
			}
			continue
		}
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f':
			i++
		case c == '/' && i+1 < n && src[i+1] == '/':
			j := i
			for j < n && src[j] != '\n' {
				j++
			}
			if !cStyleDirective(string(src[i:j])) {
				out.comment[line] = true
			}
			i = j
		case c == '/' && i+1 < n && src[i+1] == '*':
			j := n
			if end := strings.Index(string(src[i+2:]), "*/"); end >= 0 {
				j = i + 2 + end + 2
			}
			text := string(src[i:j])
			if !cStyleDirective(text) {
				markCommentLines(out.comment, line, text)
			}
			line += strings.Count(text, "\n")
			i = j
		case c == '/' && regexAware && jsRegexAllowed(prev, word):
			j := i + 1
			inClass := false
			for j < n && src[j] != '\n' {
				d := src[j]
				if d == '\\' {
					j += 2
					continue
				}
				if d == '[' {
					inClass = true
				} else if d == ']' {
					inClass = false
				} else if d == '/' && !inClass {
					j++
					break
				}
				j++
			}
			for j < n && isJSIdentByte(src[j]) {
				j++
			}
			out.code[line] = true
			prev, word = 'a', ""
			i = min(j, n)
		case c == '\'' || c == '"':
			j := i + 1
			for j < n {
				d := src[j]
				if d == '\\' {
					if j+1 < n && src[j+1] == '\n' {
						line++
					}
					j += 2
					continue
				}
				if d == c {
					j++
					break
				}
				if d == '\n' {
					break
				}
				j++
			}
			out.code[line] = true
			prev, word = 'a', ""
			i = min(j, n)
		case c == '`':
			frames, templates = append(frames, 0), append(templates, true)
			out.code[line] = true
			i++
		case c == '{':
			frames[top]++
			out.code[line] = true
			prev, word = '{', ""
			i++
		case c == '}':
			out.code[line] = true
			if frames[top] == 0 && top > 0 {
				frames, templates = frames[:top], templates[:top]
			} else {
				frames[top]--
				prev, word = '}', ""
			}
			i++
		case isJSIdentByte(c):
			j := i
			for j < n && isJSIdentByte(src[j]) {
				j++
			}
			out.code[line] = true
			prev, word = 'a', string(src[i:j])
			if c >= '0' && c <= '9' {
				word = ""
			}
			i = j
		default:
			out.code[line] = true
			prev, word = c, ""
			i++
		}
	}
	return out
}

func pythonDirective(text string, line int) bool {
	if line <= 2 && strings.Contains(text, "coding") {
		return true
	}
	return hasAnyPrefix(strings.TrimSpace(strings.TrimPrefix(text, "#")), pythonDirectivePrefixes)
}

func scanPythonComments(src []byte) commentScan {
	out := newCommentScan()
	line := 1
	n := len(src)
	for i := 0; i < n; {
		c := src[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f':
			i++
		case c == '\\':
			if i+1 < n && src[i+1] == '\n' {
				line++
			}
			i += 2
		case c == '#':
			j := i
			for j < n && src[j] != '\n' {
				j++
			}
			text := string(src[i:j])
			if !(line == 1 && strings.HasPrefix(text, "#!")) && !pythonDirective(text, line) {
				out.comment[line] = true
			}
			i = j
		case c == '\'' || c == '"':
			triple := i+2 < n && src[i+1] == c && src[i+2] == c
			j := i + 1
			if triple {
				j = i + 3
			}
			out.code[line] = true
			for j < n {
				d := src[j]
				if d == '\\' {
					if j+1 < n && src[j+1] == '\n' {
						line++
						out.code[line] = true
					}
					j += 2
					continue
				}
				if d == '\n' {
					if !triple {
						break
					}
					line++
					out.code[line] = true
					j++
					continue
				}
				if d == c && !triple {
					j++
					break
				}
				if d == c && j+2 < n && src[j+1] == c && src[j+2] == c {
					j += 3
					break
				}
				j++
			}
			i = min(j, n)
		default:
			out.code[line] = true
			i++
		}
	}
	return out
}

type shellHeredoc struct {
	delim     string
	stripTabs bool
}

func scanShellComments(src []byte) commentScan {
	out := newCommentScan()
	lines := strings.Split(string(src), "\n")
	inSingle, inDouble := false, false
	for idx := 0; idx < len(lines); idx++ {
		ln := idx + 1
		text := lines[idx]
		var pending []shellHeredoc
		for i := 0; i < len(text); i++ {
			c := text[i]
			if inSingle {
				out.code[ln] = true
				if c == '\'' {
					inSingle = false
				}
				continue
			}
			if inDouble {
				out.code[ln] = true
				if c == '\\' {
					i++
				} else if c == '"' {
					inDouble = false
				}
				continue
			}
			switch c {
			case ' ', '\t', '\r':
				continue
			case '\\':
				i++
			case '\'':
				inSingle = true
			case '"':
				inDouble = true
			case '#':
				if i == 0 || strings.IndexByte(" \t;&|()", text[i-1]) >= 0 {
					rest := text[i:]
					directive := hasAnyPrefix(strings.TrimSpace(strings.TrimPrefix(rest, "#")), shellDirectivePrefixes)
					if !(ln == 1 && strings.HasPrefix(rest, "#!")) && !directive {
						out.comment[ln] = true
					}
					i = len(text)
					continue
				}
			case '<':
				if strings.HasPrefix(text[i:], "<<") && !strings.HasPrefix(text[i:], "<<<") {
					if m := heredocStart.FindStringSubmatch(text[i:]); m != nil {
						pending = append(pending, shellHeredoc{delim: m[1] + m[2] + m[3], stripTabs: strings.HasPrefix(text[i:], "<<-")})
						i += len(m[0]) - 1
					}
				}
			}
			out.code[ln] = true
		}
		for _, doc := range pending {
			for idx+1 < len(lines) {
				idx++
				out.code[idx+1] = true
				body := lines[idx]
				if doc.stripTabs {
					body = strings.TrimLeft(body, "\t")
				}
				if strings.TrimRight(body, "\r") == doc.delim {
					break
				}
			}
		}
	}
	return out
}

type commentCensus struct {
	counts  map[string]int
	tracked map[string]bool
	files   map[string]int
	lines   map[string]int
	pure    map[string]int
}

func takeCommentCensus(root string, files []string) commentCensus {
	census := commentCensus{counts: map[string]int{}, tracked: map[string]bool{}, files: map[string]int{}, lines: map[string]int{}, pure: map[string]int{}}
	for _, rel := range files {
		census.tracked[rel] = true
		scan, lang, ok := scanCommentFile(root, rel)
		if !ok || len(scan.comment) == 0 {
			continue
		}
		census.counts[rel] = len(scan.comment)
		census.files[lang]++
		census.lines[lang] += len(scan.comment)
		census.pure[lang] += scan.pure()
	}
	return census
}

func readCommentBaseline(path string) (map[string]int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	baseline := map[string]int{}
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		row := strings.TrimSpace(lines.Text())
		if row == "" {
			continue
		}
		rel, count, ok := strings.Cut(row, "\t")
		n, err := numparse.Atoi(count)
		if !ok || err != nil || n < 1 {
			return nil, fmt.Errorf("%s: malformed row %q", path, row)
		}
		baseline[rel] = n
	}
	return baseline, lines.Err()
}

func writeCommentBaseline(path string, counts map[string]int) error {
	keys := make([]string, 0, len(counts))
	for rel := range counts {
		keys = append(keys, rel)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, rel := range keys {
		fmt.Fprintf(&b, "%s\t%d\n", rel, counts[rel])
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

func compareCommentRatchet(counts, baseline map[string]int, tracked map[string]bool) (grew, fresh, stale []string) {
	for rel, n := range counts {
		ceiling, ok := baseline[rel]
		switch {
		case !ok:
			fresh = append(fresh, fmt.Sprintf("%s (%d)", rel, n))
		case n > ceiling:
			grew = append(grew, fmt.Sprintf("%s (%d -> %d)", rel, ceiling, n))
		case n < ceiling:
			stale = append(stale, fmt.Sprintf("%s (%d -> %d)", rel, ceiling, n))
		}
	}
	for rel, ceiling := range baseline {
		if _, ok := counts[rel]; !ok && tracked[rel] {
			stale = append(stale, fmt.Sprintf("%s (%d -> 0)", rel, ceiling))
		}
	}
	sort.Strings(grew)
	sort.Strings(fresh)
	sort.Strings(stale)
	return grew, fresh, stale
}

func clipList(items []string) string {
	const limit = 25
	if len(items) <= limit {
		return strings.Join(items, "\n  ")
	}
	return strings.Join(items[:limit], "\n  ") + fmt.Sprintf("\n  ... and %d more", len(items)-limit)
}

func printCommentListing(t *testing.T, root string, files []string, prefix string) {
	t.Helper()
	for _, rel := range files {
		if !strings.HasPrefix(rel, prefix) {
			continue
		}
		scan, _, ok := scanCommentFile(root, rel)
		if !ok || len(scan.comment) == 0 {
			continue
		}
		src, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(src), "\n")
		numbers := make([]int, 0, len(scan.comment))
		for line := range scan.comment {
			numbers = append(numbers, line)
		}
		sort.Ints(numbers)
		for _, line := range numbers {
			kind := "pure"
			if scan.code[line] {
				kind = "trailing"
			}
			fmt.Printf("%s:%d:%s:%s\n", rel, line, kind, lines[line-1])
		}
	}
}

func TestCommentRatchet(t *testing.T) {
	root := clockGuardRepoRoot(t)
	files, err := gitTrackedFiles(root)
	if err != nil {
		t.Skipf("comment ratchet needs a git checkout to enumerate tracked files: %v", err)
	}
	if prefix, ok := os.LookupEnv(commentRatchetListEnv); ok {
		printCommentListing(t, root, files, prefix)
		return
	}
	census := takeCommentCensus(root, files)
	langs := make([]string, 0, len(census.files))
	for lang := range census.files {
		langs = append(langs, lang)
	}
	sort.Strings(langs)
	for _, lang := range langs {
		t.Logf("%-7s files=%d comment_lines=%d whole_line=%d", lang, census.files[lang], census.lines[lang], census.pure[lang])
	}
	path := filepath.Join(root, "internal", "arch", commentRatchetBaseline)
	mode := os.Getenv(commentRatchetUpdateEnv)
	if mode == "seed" {
		if _, err := os.Stat(path); err == nil {
			t.Fatalf("%s=seed only creates a missing baseline; %s exists, so lower it with %s", commentRatchetUpdateEnv, path, commentRatchetUpdateCmd)
		}
		if err := writeCommentBaseline(path, census.counts); err != nil {
			t.Fatal(err)
		}
		return
	}
	baseline, err := readCommentBaseline(path)
	if err != nil {
		t.Fatalf("read comment ceiling: %v", err)
	}
	grew, fresh, stale := compareCommentRatchet(census.counts, baseline, census.tracked)
	var problems []string
	if len(grew) > 0 {
		problems = append(problems, fmt.Sprintf("comments GREW in %d file(s). New code carries no comments: say it with names, types and tests, and record a real decision in docs/adr/.\n  %s", len(grew), clipList(grew)))
	}
	if len(fresh) > 0 {
		problems = append(problems, fmt.Sprintf("comments APPEARED in %d file(s) that have no ceiling. New files start at zero comments.\n  %s", len(fresh), clipList(fresh)))
	}
	if mode == "1" {
		if len(problems) > 0 {
			t.Fatalf("refusing to update the comment ceiling: it may only go down.\n%s", strings.Join(problems, "\n"))
		}
		if err := writeCommentBaseline(path, census.counts); err != nil {
			t.Fatal(err)
		}
		return
	}
	if len(stale) > 0 {
		t.Logf("comments shrank in %d file(s). Lower the ceiling so the gain cannot come back: %s\n  %s", len(stale), commentRatchetUpdateCmd, clipList(stale))
	}
	if len(problems) > 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
}

func TestCommentRatchetCompare(t *testing.T) {
	baseline := map[string]int{"a.go": 3, "b.go": 2, "gone.go": 4, "untracked.go": 1}
	counts := map[string]int{"a.go": 4, "b.go": 1, "new.go": 2}
	tracked := map[string]bool{"a.go": true, "b.go": true, "gone.go": true, "new.go": true}
	grew, fresh, stale := compareCommentRatchet(counts, baseline, tracked)
	if got, want := strings.Join(grew, ","), "a.go (3 -> 4)"; got != want {
		t.Errorf("grew = %q, want %q", got, want)
	}
	if got, want := strings.Join(fresh, ","), "new.go (2)"; got != want {
		t.Errorf("fresh = %q, want %q", got, want)
	}
	if got, want := strings.Join(stale, ","), "b.go (2 -> 1),gone.go (4 -> 0)"; got != want {
		t.Errorf("stale = %q, want %q", got, want)
	}
}

func TestCommentRatchetBaselineRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ceiling.tsv")
	want := map[string]int{"z/b.go": 2, "a.ts": 7}
	if err := writeCommentBaseline(path, want); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "a.ts\t7\nz/b.go\t2\n" {
		t.Fatalf("baseline not sorted tab-separated rows: %q", raw)
	}
	got, err := readCommentBaseline(path)
	if err != nil || len(got) != 2 || got["a.ts"] != 7 || got["z/b.go"] != 2 {
		t.Fatalf("round trip = %v, %v", got, err)
	}
	if err := os.WriteFile(path, []byte("a.go\t0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readCommentBaseline(path); err == nil {
		t.Fatal("a zero ceiling row must be rejected: zero-comment files have no row")
	}
}

func TestCommentLexers(t *testing.T) {
	cases := []struct {
		name        string
		file        string
		src         string
		wantComment []int
		wantPure    []int
	}{
		{
			name: "go skips directives, raw strings and URLs",
			file: "x.go",
			src: "package p\n" +
				"//go:generate stringer\n" +
				"// doc\n" +
				"func f() string { return \"http://x\" } // trailing\n" +
				"var r = `\n" +
				"// inside raw string\n" +
				"`\n" +
				"/* block\n" +
				"two */\n" +
				"//nolint:errcheck\n" +
				"func ExampleF() {\n" +
				"\t// Output:\n" +
				"\t// expected line\n" +
				"}\n",
			wantComment: []int{3, 4, 8, 9},
			wantPure:    []int{3, 8, 9},
		},
		{
			name: "ts handles strings, templates, regex and division",
			file: "x.ts",
			src: "const url = \"https://a.b\"; // why\n" +
				"const t = `x // not ${a /* real */} y`;\n" +
				"const re = /[/*]+/g;\n" +
				"// @ts-expect-error\n" +
				"/** doc\n" +
				" */\n" +
				"const d = a / b / c; // div\n" +
				"const s = `line one\n" +
				"// still template\n" +
				"`;\n",
			wantComment: []int{1, 2, 5, 6, 7},
			wantPure:    []int{5, 6},
		},
		{
			name:        "tsx closing tag is not a regex",
			file:        "x.tsx",
			src:         "const x = <a href=\"https://x\">link</a>; // jsx\n",
			wantComment: []int{1},
			wantPure:    nil,
		},
		{
			name: "python skips shebang, coding, docstrings and pragmas",
			file: "x.py",
			src: "#!/usr/bin/env python3\n" +
				"# -*- coding: utf-8 -*-\n" +
				"\"\"\"doc\n" +
				"# inside docstring\n" +
				"\"\"\"\n" +
				"x = \"#not\" # real\n" +
				"y = 1  # noqa: E501\n" +
				"# pure\n",
			wantComment: []int{6, 8},
			wantPure:    []int{8},
		},
		{
			name: "shell skips shebang, parameter hashes, heredocs and directives",
			file: "x.sh",
			src: "#!/bin/sh\n" +
				"# shellcheck disable=SC2086\n" +
				"echo \"$# args ${#x}\" # trailing\n" +
				"cat <<'EOF'\n" +
				"# heredoc body\n" +
				"EOF\n" +
				"echo a#b\n" +
				"  # indented pure\n",
			wantComment: []int{3, 8},
			wantPure:    []int{8},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lex, _ := commentRatchetTarget(tc.file)
			if lex == nil {
				t.Fatalf("no lexer for %s", tc.file)
			}
			scan := lex([]byte(tc.src))
			var gotComment, gotPure []int
			for line := range scan.comment {
				gotComment = append(gotComment, line)
				if !scan.code[line] {
					gotPure = append(gotPure, line)
				}
			}
			sort.Ints(gotComment)
			sort.Ints(gotPure)
			if fmt.Sprint(gotComment) != fmt.Sprint(tc.wantComment) {
				t.Errorf("comment lines = %v, want %v", gotComment, tc.wantComment)
			}
			if fmt.Sprint(gotPure) != fmt.Sprint(tc.wantPure) {
				t.Errorf("whole-line comments = %v, want %v", gotPure, tc.wantPure)
			}
		})
	}
}

func TestCommentRatchetExemptions(t *testing.T) {
	for rel, want := range map[string]bool{
		"internal/x/a.go":               true,
		"internal/x/testdata/a.go":      false,
		"fixtures/a.py":                 false,
		"console/src/a.tsx":             true,
		"docs/a.md":                     false,
		"console/node_modules/a/i.js":   false,
		"scripts/a.zsh":                 true,
		"internal/x/a.yaml":             false,
		"adapters/opencode/plugin.mjs":  true,
		"internal/x/fixtures/sample.sh": false,
		"operator/samplekit/tool.sh":    false,
		"operator/samplekit/main.go":    false,
		"x/operator/a.go":               true,
		"internal/operator/a.sh":        true,
	} {
		lex, _ := commentRatchetTarget(rel)
		if got := lex != nil; got != want {
			t.Errorf("covered(%s) = %v, want %v", rel, got, want)
		}
	}
	if !generatedSource.MatchString("// Code generated by stringer; DO NOT EDIT.\n") {
		t.Error("generated Go header must exempt the file")
	}
}
