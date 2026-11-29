package work

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type presubmitGoPlatform struct {
	os, arch string
}

func (platform presubmitGoPlatform) matchFile(file string) (bool, error) {
	ctx := build.Default
	ctx.GOOS, ctx.GOARCH = platform.os, platform.arch
	return ctx.MatchFile(filepath.Dir(file), filepath.Base(file))
}

func presubmitGoBranchesOnPlatform(body []byte) bool {
	return bytes.Contains(body, []byte("runtime.GOOS")) || bytes.Contains(body, []byte("runtime.GOARCH"))
}

func (state *presubmitRemoteGoState) platformFallback(repo, changed string) (string, error) {
	for name := range strings.SplitSeq(changed, "\x00") {
		if !strings.HasSuffix(name, ".go") {
			continue
		}
		file := filepath.Join(repo, name)
		body, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		local, host, err := state.matchFile(file)
		if err != nil {
			return "", err
		}
		if local && !host {
			return fmt.Sprintf("platform-specific path changed (%q)", name), nil
		}
		if (local || !host) && !strings.HasSuffix(name, "_test.go") && presubmitGoBranchesOnPlatform(body) {
			return fmt.Sprintf("path that branches on the platform changed (%q)", name), nil
		}
	}
	return "", nil
}

func (state *presubmitRemoteGoState) matchFile(file string) (bool, bool, error) {
	local, err := state.localPlatform.matchFile(file)
	if err != nil {
		return false, false, err
	}
	host, err := state.hostPlatform.matchFile(file)
	return local, host, err
}

type presubmitGoTestCommand struct {
	flags    []string
	packages []string
	filter   *regexp.Regexp
}

func parsePresubmitGoTestCommand(argv []string) (presubmitGoTestCommand, error) {
	if len(argv) < 3 || argv[0] != "go" || argv[1] != "test" {
		return presubmitGoTestCommand{}, fmt.Errorf("invalid Go test command for remote presubmit")
	}
	cmd := presubmitGoTestCommand{flags: slices.Clone(argv[:2])}
	for i := 2; i < len(argv); i++ {
		arg := argv[i]
		if arg == "compound" || strings.HasPrefix(arg, modulePrefix) {
			cmd.packages = append(cmd.packages, arg)
			continue
		}
		if arg != "-run" && !strings.HasPrefix(arg, "-run=") {
			cmd.flags = append(cmd.flags, arg)
			continue
		}
		filter := strings.TrimPrefix(arg, "-run=")
		if arg == "-run" {
			i++
			if i == len(argv) {
				return cmd, fmt.Errorf("missing go test -run expression")
			}
			filter = argv[i]
		}
		first, _, _ := strings.Cut(filter, "/")
		re, err := regexp.Compile(first)
		if err != nil {
			return cmd, fmt.Errorf("invalid go test -run expression: %w", err)
		}
		cmd.filter = re
	}
	if len(cmd.packages) == 0 {
		return cmd, fmt.Errorf("remote presubmit Go test command has no packages")
	}
	return cmd, nil
}

func (state *presubmitRemoteGoState) localTests(ctx context.Context, repo string, cmd presubmitGoTestCommand) ([]string, []string, int, error) {
	var packages []string
	count := 0
	names := make(map[string]struct{})
	for _, pkg := range cmd.packages {
		if err := context.Cause(ctx); err != nil {
			return nil, nil, 0, err
		}
		relative := strings.TrimPrefix(strings.TrimPrefix(pkg, "compound"), "/")
		if relative != "" && (!filepath.IsLocal(relative) || path.Clean(relative) != relative) {
			return nil, nil, 0, fmt.Errorf("invalid presubmit package path %q", pkg)
		}
		dir := filepath.Join(repo, relative)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, nil, 0, err
		}
		keepPackage := false
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			tests, err := state.localTestNames(filepath.Join(dir, entry.Name()), cmd.filter)
			if err != nil {
				return nil, nil, 0, err
			}
			keepPackage = keepPackage || len(tests) > 0
			count += len(tests)
			for _, name := range tests {
				names[name] = struct{}{}
			}
		}
		if keepPackage {
			packages = append(packages, pkg)
		}
	}
	if len(names) == 0 {
		return nil, nil, 0, nil
	}
	sorted := make([]string, 0, len(names))
	for name := range names {
		sorted = append(sorted, regexp.QuoteMeta(name))
	}
	slices.Sort(sorted)
	argv := append(slices.Clone(cmd.flags), "-run", "^("+strings.Join(sorted, "|")+")$")
	return append(argv, packages...), packages, count, nil
}

func (state *presubmitRemoteGoState) localTestNames(file string, filter *regexp.Regexp) ([]string, error) {
	local, host, err := state.matchFile(file)
	if err != nil || !local {
		return nil, err
	}
	body, err := os.ReadFile(file)
	if err != nil || host && !presubmitGoBranchesOnPlatform(body) {
		return nil, err
	}
	parsed, err := parser.ParseFile(token.NewFileSet(), file, body, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, decl := range parsed.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil {
			continue
		}
		name := fn.Name.Name
		suffix, test := strings.CutPrefix(name, "Test")
		first, _ := utf8.DecodeRuneInString(suffix)
		if test && name != "TestMain" && !unicode.IsLower(first) && (filter == nil || filter.MatchString(name)) {
			names = append(names, name)
		}
	}
	return names, nil
}
