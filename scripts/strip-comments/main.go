package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/format"
	"go/scanner"
	"go/token"
	"os"
	"strings"
)

var directivePrefixes = []string{"//go:", "//line ", "/*line ", "//export ", "//extern ", "//nolint", "//lint:", "// +build", "//sys ", "//sysnb "}

var exampleOutputPrefixes = []string{"// Output:", "// Unordered output:"}

func hasPrefix(text string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

type span struct{ start, end int }

func commentSpans(src []byte) ([]span, error) {
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var scanErr error
	var s scanner.Scanner
	s.Init(file, src, func(pos token.Position, msg string) {
		if scanErr == nil {
			scanErr = fmt.Errorf("%s: %s", pos, msg)
		}
	}, scanner.ScanComments)
	var spans []span
	outputLine := -2
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok != token.COMMENT {
			continue
		}
		line := file.Line(pos)
		if hasPrefix(lit, exampleOutputPrefixes) || (strings.HasPrefix(lit, "//") && line == outputLine+1) {
			outputLine = line
			continue
		}
		if hasPrefix(lit, directivePrefixes) {
			continue
		}
		start := file.Offset(pos)
		end := len(src)
		if strings.HasPrefix(lit, "//") {
			if i := bytes.IndexByte(src[start:], '\n'); i >= 0 {
				end = start + i
			}
			for end > start && src[end-1] == '\r' {
				end--
			}
		} else if i := bytes.Index(src[start+2:], []byte("*/")); i >= 0 {
			end = start + 2 + i + 2
		}
		spans = append(spans, span{start, end})
	}
	return spans, scanErr
}

func isBlank(c byte) bool { return c == ' ' || c == '\t' }

func strip(src []byte) ([]byte, int, error) {
	spans, err := commentSpans(src)
	if err != nil {
		return nil, 0, err
	}
	if len(spans) == 0 {
		return src, 0, nil
	}
	n := len(src)
	var out bytes.Buffer
	cursor := 0
	for _, sp := range spans {
		from, to := sp.start, sp.end
		lineStart := from
		for lineStart > cursor && isBlank(src[lineStart-1]) {
			lineStart--
		}
		lineEnd := to
		for lineEnd < n && (isBlank(src[lineEnd]) || src[lineEnd] == '\r') {
			lineEnd++
		}
		atStart := lineStart == 0 || src[lineStart-1] == '\n'
		atEnd := lineEnd == n || src[lineEnd] == '\n'
		switch {
		case atStart && atEnd:
			from, to = lineStart, min(lineEnd+1, n)
		case atEnd:
			from = lineStart
		}
		out.Write(src[cursor:from])
		cursor = to
	}
	out.Write(src[cursor:])
	formatted, err := format.Source(out.Bytes())
	if err != nil {
		return nil, 0, fmt.Errorf("gofmt after strip: %w", err)
	}
	return formatted, len(spans), nil
}

func main() {
	check := flag.Bool("check", false, "list files that still carry comments and change nothing")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: go run ./scripts/strip-comments [-check] file.go...")
		fmt.Fprintln(os.Stderr, "Removes every non-directive comment from the named Go files and gofmts them.")
		fmt.Fprintln(os.Stderr, "Keeps //go:, //nolint, //line, //export, // +build and example // Output: blocks.")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	status := 0
	for _, path := range flag.Args() {
		if !strings.HasSuffix(path, ".go") {
			fmt.Fprintf(os.Stderr, "%s: not a Go file; edit it by hand\n", path)
			status = 2
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			status = 2
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			status = 2
			continue
		}
		out, removed, err := strip(src)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", path, err)
			status = 2
			continue
		}
		if removed == 0 {
			continue
		}
		if *check {
			fmt.Printf("%s: %d comment(s)\n", path, removed)
			status = max(status, 1)
			continue
		}
		if err := os.WriteFile(path, out, info.Mode().Perm()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			status = 2
			continue
		}
		fmt.Printf("%s: removed %d comment(s)\n", path, removed)
	}
	os.Exit(status)
}
