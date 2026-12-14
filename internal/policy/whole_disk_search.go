package policy

import (
	"path/filepath"
	"strings"
)

const WholeDiskSearchFloorReason = "whole-disk search: this find/bfs/fd starts at / or /Volumes and would walk the NAS network drives and the Time Machine share for minutes; search a scoped folder instead (the repository, ~, or a named folder such as ~/Projects), or add -xdev (fd: --one-file-system) to stay on one disk"

var wholeDiskSearchShells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true,
}

var wholeDiskFindLeadingFlags = map[string]bool{
	"-H": true, "-L": true, "-P": true, "-E": true, "-X": true, "-s": true, "-d": true,
}

var wholeDiskFdValueFlags = map[string]bool{
	"-e": true, "--extension": true, "-t": true, "--type": true, "-E": true, "--exclude": true,
	"-d": true, "--max-depth": true, "--min-depth": true, "--exact-depth": true,
	"-x": true, "--exec": true, "-X": true, "--exec-batch": true, "-c": true, "--color": true,
	"-j": true, "--threads": true, "-S": true, "--size": true, "--changed-within": true,
	"--changed-before": true, "-o": true, "--owner": true, "--ignore-file": true,
	"--max-results": true, "--batch-size": true, "--path-separator": true, "--format": true,
}

func shellCommandSearchesWholeDisk(command string) bool {
	return wholeDiskSearchText(command, 0)
}

func wholeDiskSearchText(command string, depth int) bool {
	if depth > 4 || strings.TrimSpace(command) == "" {
		return false
	}
	segments, ok := shellLex(command)
	if !ok {
		return false
	}
	for _, segment := range segments {
		for _, expansion := range segment.expansions {
			if wholeDiskSearchText(expansion, depth+1) {
				return true
			}
		}
		if wholeDiskSearchWords(segment.words, depth) {
			return true
		}
	}
	return false
}

func wholeDiskSearchWords(words []string, depth int) bool {
	for len(words) > 0 && shellControlKeywords[words[0]] {
		words = words[1:]
	}
	fields, ok := shellStripCommandPrefixes(words)
	if !ok || len(fields) == 0 {
		return false
	}
	verb := shellVerbName(fields[0])
	args := fields[1:]
	switch verb {
	case "find", "gfind", "bfs":
		return wholeDiskFind(args)
	case "fd", "fdfind":
		return wholeDiskFd(args)
	case "xargs":
		return wholeDiskSearchWords(operatorGatedXargsPayload(args), depth+1)
	}
	if wholeDiskSearchShells[verb] {
		if script, ok := wholeDiskShellScript(args); ok {
			return wholeDiskSearchText(script, depth+1)
		}
	}
	return false
}

func wholeDiskShellScript(args []string) (string, bool) {
	for i, arg := range args {
		if !strings.HasPrefix(arg, "-") || strings.HasPrefix(arg, "--") {
			continue
		}
		if !strings.Contains(arg[1:], "c") {
			continue
		}
		for _, next := range args[i+1:] {
			if !strings.HasPrefix(next, "-") {
				return next, true
			}
		}
		return "", false
	}
	return "", false
}

func wholeDiskFind(args []string) bool {
	roots := []string{}
	i := 0
	for i < len(args) {
		arg := args[i]
		if arg == "-x" {
			return false
		}
		if arg == "-f" && i+1 < len(args) {
			roots = append(roots, args[i+1])
			i += 2
			continue
		}
		if wholeDiskFindLeadingFlags[arg] || strings.HasPrefix(arg, "-O") {
			i++
			continue
		}
		break
	}
	for i < len(args) {
		arg := args[i]
		if strings.HasPrefix(arg, "-") || arg == "(" || arg == "!" || arg == "\\(" {
			break
		}
		roots = append(roots, arg)
		i++
	}
	for _, arg := range args[i:] {
		if arg == "-xdev" || arg == "-mount" {
			return false
		}
	}
	return wholeDiskAnyRoot(roots)
}

func wholeDiskFd(args []string) bool {
	paths := []string{}
	positional := 0
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--one-file-system" || arg == "--mount" || arg == "--xdev":
			return false
		case arg == "--search-path" || arg == "--base-directory":
			if i+1 < len(args) {
				paths = append(paths, args[i+1])
				i++
			}
		case strings.HasPrefix(arg, "--search-path=") || strings.HasPrefix(arg, "--base-directory="):
			_, value, _ := strings.Cut(arg, "=")
			paths = append(paths, value)
		case wholeDiskFdValueFlags[arg]:
			i++
		case arg == "--":
			for _, rest := range args[i+1:] {
				if positional > 0 {
					paths = append(paths, rest)
				}
				positional++
			}
			i = len(args)
		case strings.HasPrefix(arg, "-"):
		default:
			if positional > 0 {
				paths = append(paths, arg)
			}
			positional++
		}
	}
	return wholeDiskAnyRoot(paths)
}

func wholeDiskAnyRoot(roots []string) bool {
	for _, root := range roots {
		if wholeDiskRoot(root) {
			return true
		}
	}
	return false
}

func wholeDiskRoot(root string) bool {
	root = strings.TrimSpace(root)
	if root == "" || !strings.HasPrefix(root, "/") {
		return false
	}
	if root == "/*" || root == "/Volumes/*" {
		return true
	}
	cleaned := filepath.Clean(root)
	return cleaned == "/" || cleaned == "/Volumes" || cleaned == "/System/Volumes/Data"
}
