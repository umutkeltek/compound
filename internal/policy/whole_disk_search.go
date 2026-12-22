package policy

import (
	"path/filepath"
	"strconv"
	"strings"
)

const WholeDiskSearchFloorReason = "whole-disk search: this find/bfs/fd starts at / or /Volumes and would read every connected disk and network drive, which can take many minutes; search a scoped folder instead (the repository, ~, or a named folder such as ~/Projects), or add -xdev (fd: --one-file-system) to stay on one disk"

var wholeDiskSearchShells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true,
}

var wholeDiskFindLeadingFlags = map[string]bool{
	"-H": true, "-L": true, "-P": true, "-E": true, "-X": true, "-s": true, "-d": true,
}

var wholeDiskFindValuePrimaries = map[string]bool{
	"-name": true, "-iname": true, "-path": true, "-ipath": true, "-wholename": true, "-iwholename": true,
	"-regex": true, "-iregex": true, "-lname": true, "-ilname": true, "-regextype": true,
	"-type": true, "-xtype": true, "-user": true, "-group": true, "-uid": true, "-gid": true,
	"-perm": true, "-size": true, "-links": true, "-inum": true, "-samefile": true, "-fstype": true,
	"-mtime": true, "-atime": true, "-ctime": true, "-Btime": true, "-mmin": true, "-amin": true,
	"-cmin": true, "-Bmin": true, "-used": true, "-mindepth": true, "-context": true, "-flags": true,
	"-printf": true, "-fprint": true, "-fprint0": true, "-fls": true, "-files0-from": true,
	"-anewer": true, "-cnewer": true, "-acl": true, "-xattrname": true,
}

var wholeDiskFindExecPrimaries = map[string]bool{
	"-exec": true, "-execdir": true, "-ok": true, "-okdir": true,
}

var wholeDiskFdValueFlags = map[string]bool{
	"-e": true, "--extension": true, "-t": true, "--type": true, "-E": true, "--exclude": true,
	"--min-depth": true, "-c": true, "--color": true,
	"-j": true, "--threads": true, "-S": true, "--size": true, "--changed-within": true,
	"--changed-before": true, "-o": true, "--owner": true, "--ignore-file": true,
	"--max-results": true, "--batch-size": true, "--path-separator": true, "--format": true,
	"--and": true, "--ignore-contain": true, "--change-newer-than": true, "--newer": true,
	"--changed-after": true, "--change-older-than": true, "--older": true,
}

var wholeDiskFdExecFlags = map[string]bool{
	"-x": true, "--exec": true, "-X": true, "--exec-batch": true,
}

var wholeDiskTimeoutValueFlags = map[string]bool{"-s": true, "-k": true, "--signal": true, "--kill-after": true}

var wholeDiskNiceValueFlags = map[string]bool{"-n": true, "--adjustment": true}

var wholeDiskStdbufValueFlags = map[string]bool{"-i": true, "-o": true, "-e": true}

var wholeDiskExecValueFlags = map[string]bool{"-a": true}

var wholeDiskSudoValueFlags = map[string]bool{
	"-u": true, "-g": true, "-C": true, "-h": true, "-p": true, "-r": true, "-t": true,
	"-U": true, "-R": true, "-T": true, "--user": true, "--group": true, "--close-from": true,
	"--host": true, "--prompt": true, "--role": true, "--type": true, "--other-user": true,
	"--command-timeout": true, "--chroot": true,
}

const wholeDiskMaxCwd = 1024

type wholeDiskPart struct {
	text  string
	group bool
}

func shellCommandSearchesWholeDisk(command string) bool {
	return wholeDiskSearchText(command, 0, "")
}

func wholeDiskSearchText(command string, depth int, cwd string) bool {
	if depth > 4 || strings.TrimSpace(command) == "" {
		return false
	}
	for _, part := range wholeDiskSplitGroups(wholeDiskJoinContinuations(command)) {
		if part.group {
			if wholeDiskSearchText(part.text, depth+1, cwd) {
				return true
			}
			continue
		}
		held, next := wholeDiskSearchChain(part.text, depth, cwd)
		if held {
			return true
		}
		cwd = next
	}
	return false
}

func wholeDiskSearchChain(command string, depth int, cwd string) (bool, string) {
	if strings.TrimSpace(command) == "" {
		return false, cwd
	}
	segments, ok := shellLexWith(command, true)
	if !ok {
		return false, cwd
	}
	for i, segment := range segments {
		for _, expansion := range segment.expansions {
			if wholeDiskSearchText(expansion, depth+1, cwd) {
				return true, cwd
			}
		}
		held, next := wholeDiskSearchWords(segment.words, depth, cwd)
		if held {
			return true, cwd
		}
		inPipeline := segment.piped || (i+1 < len(segments) && segments[i+1].piped)
		if !inPipeline {
			cwd = next
		}
	}
	return false, cwd
}

func wholeDiskSplitGroups(command string) []wholeDiskPart {
	whole := []wholeDiskPart{{text: command}}
	runes := []rune(command)
	parts := []wholeDiskPart{}
	start, groupStart, groupDepth := 0, 0, 0
	inSingle, inDouble := false, false
	var prev rune
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case inSingle:
			if r == '\'' {
				inSingle = false
			}
			continue
		case r == '\\':
			i++
			continue
		case inDouble:
			if r == '"' {
				inDouble = false
			}
			continue
		case r == '\'':
			inSingle = true
		case r == '"':
			inDouble = true
		case r == '$' && i+1 < len(runes) && runes[i+1] == '(':
			end := wholeDiskMatchParen(runes, i+1)
			if end < 0 {
				return whole
			}
			i = end
		case r == '(' && groupDepth == 0:
			if prev != 0 && !strings.ContainsRune(";&|(", prev) {
				break
			}
			parts = append(parts, wholeDiskPart{text: string(runes[start:i])})
			groupStart, groupDepth = i+1, 1
		case r == '(':
			groupDepth++
		case r == ')' && groupDepth > 0:
			groupDepth--
			if groupDepth == 0 {
				parts = append(parts, wholeDiskPart{text: string(runes[groupStart:i]), group: true})
				start = i + 1
			}
		}
		if groupDepth == 0 && r != ' ' && r != '\t' {
			prev = r
		}
	}
	if groupDepth > 0 {
		return whole
	}
	return append(parts, wholeDiskPart{text: string(runes[start:])})
}

func wholeDiskJoinContinuations(command string) string {
	if !strings.Contains(command, "\\\n") {
		return command
	}
	var out strings.Builder
	runes := []rune(command)
	inSingle, inDouble := false, false
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case inSingle:
			if r == '\'' {
				inSingle = false
			}
		case r == '"':
			inDouble = !inDouble
		case r == '\'' && !inDouble:
			inSingle = true
		case r == '\\' && i+1 < len(runes):
			if runes[i+1] == '\n' {
				i++
				continue
			}
			out.WriteRune(r)
			i++
			r = runes[i]
		}
		out.WriteRune(r)
	}
	return out.String()
}

func wholeDiskMatchParen(runes []rune, open int) int {
	depth := 0
	for j := open; j < len(runes); j++ {
		switch runes[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

func wholeDiskSearchWords(words []string, depth int, cwd string) (bool, string) {
	for len(words) > 0 && shellControlKeywords[words[0]] {
		words = words[1:]
	}
	fields, innerCwd, script, ok := wholeDiskStripPrefixes(words, cwd)
	if script != "" {
		return wholeDiskSearchText(script, depth+1, innerCwd), cwd
	}
	if !ok || len(fields) == 0 {
		return false, cwd
	}
	verb := shellVerbName(fields[0])
	args := fields[1:]
	switch verb {
	case "cd", "pushd":
		return false, wholeDiskChdir(cwd, args)
	case "find", "gfind", "bfs":
		return wholeDiskFind(args, innerCwd), cwd
	case "fd", "fdfind":
		return wholeDiskFd(args, innerCwd), cwd
	case "xargs":
		held, _ := wholeDiskSearchWords(operatorGatedXargsPayload(args), depth+1, innerCwd)
		return held, cwd
	}
	if wholeDiskSearchShells[verb] {
		if script, ok := wholeDiskShellScript(args); ok {
			return wholeDiskSearchText(script, depth+1, innerCwd), cwd
		}
	}
	return false, cwd
}

func wholeDiskStripPrefixes(fields []string, cwd string) ([]string, string, string, bool) {
	for len(fields) > 0 {
		head := fields[0]
		if shellLooksLikeAssignment(head) {
			fields = fields[1:]
			continue
		}
		switch shellVerbName(head) {
		case "env":
			rest, nextCwd, script := wholeDiskSkipEnv(fields[1:], cwd)
			if script != "" {
				return nil, nextCwd, script, false
			}
			fields, cwd = rest, nextCwd
		case "timeout", "gtimeout":
			fields = wholeDiskSkipOptions(fields[1:], wholeDiskTimeoutValueFlags)
			if len(fields) > 0 {
				fields = fields[1:]
			}
		case "nice":
			fields = wholeDiskSkipOptions(fields[1:], wholeDiskNiceValueFlags)
		case "stdbuf":
			fields = wholeDiskSkipOptions(fields[1:], wholeDiskStdbufValueFlags)
		case "nohup", "builtin", "time", "caffeinate":
			fields = wholeDiskSkipOptions(fields[1:], nil)
		case "exec":
			fields = wholeDiskSkipOptions(fields[1:], wholeDiskExecValueFlags)
		case "sudo":
			fields, cwd = wholeDiskSkipSudo(fields[1:], cwd)
		case "command":
			for _, arg := range fields[1:] {
				if !strings.HasPrefix(arg, "-") {
					break
				}
				if strings.ContainsAny(arg, "vV") {
					return nil, cwd, "", false
				}
			}
			fields = wholeDiskSkipOptions(fields[1:], nil)
		default:
			return fields, cwd, "", true
		}
	}
	return nil, cwd, "", false
}

func wholeDiskSkipEnv(fields []string, cwd string) ([]string, string, string) {
	for len(fields) > 0 {
		arg := fields[0]
		switch {
		case arg == "--":
			return fields[1:], cwd, ""
		case arg == "-S" || arg == "--split-string":
			if len(fields) < 2 {
				return nil, cwd, ""
			}
			return nil, cwd, strings.Join(fields[1:], " ")
		case strings.HasPrefix(arg, "--split-string="):
			_, value, _ := strings.Cut(arg, "=")
			return nil, cwd, strings.Join(append([]string{value}, fields[1:]...), " ")
		case strings.HasPrefix(arg, "-S") && len(arg) > 2 && !strings.HasPrefix(arg, "--"):
			return nil, cwd, strings.Join(append([]string{arg[2:]}, fields[1:]...), " ")
		case arg == "-C" || arg == "--chdir":
			if len(fields) < 2 {
				return nil, cwd, ""
			}
			cwd = wholeDiskChdir(cwd, fields[1:2])
			fields = fields[2:]
		case strings.HasPrefix(arg, "--chdir="):
			_, value, _ := strings.Cut(arg, "=")
			cwd = wholeDiskChdir(cwd, []string{value})
			fields = fields[1:]
		case arg == "-u" || arg == "--unset" || arg == "-P":
			if len(fields) < 2 {
				return nil, cwd, ""
			}
			fields = fields[2:]
		case strings.HasPrefix(arg, "-") || shellLooksLikeAssignment(arg):
			fields = fields[1:]
		default:
			return fields, cwd, ""
		}
	}
	return nil, cwd, ""
}

func wholeDiskSkipSudo(fields []string, cwd string) ([]string, string) {
	for len(fields) > 0 {
		arg := fields[0]
		switch {
		case arg == "--":
			return fields[1:], cwd
		case !strings.HasPrefix(arg, "-") || arg == "-":
			return fields, cwd
		case (arg == "-D" || arg == "--chdir") && len(fields) > 1:
			cwd = wholeDiskChdir(cwd, fields[1:2])
			fields = fields[2:]
		case strings.HasPrefix(arg, "--chdir="):
			_, value, _ := strings.Cut(arg, "=")
			cwd = wholeDiskChdir(cwd, []string{value})
			fields = fields[1:]
		case wholeDiskSudoValueFlags[arg] && len(fields) > 1:
			fields = fields[2:]
		default:
			fields = fields[1:]
		}
	}
	return fields, cwd
}

func wholeDiskSkipOptions(fields []string, valued map[string]bool) []string {
	for len(fields) > 0 {
		arg := fields[0]
		if arg == "--" {
			return fields[1:]
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			return fields
		}
		if valued[arg] && len(fields) > 1 {
			fields = fields[2:]
			continue
		}
		fields = fields[1:]
	}
	return fields
}

func wholeDiskChdir(cwd string, args []string) string {
	for len(args) > 0 && (args[0] == "-P" || args[0] == "-L" || args[0] == "-e" || args[0] == "-@" || args[0] == "--") {
		args = args[1:]
	}
	if len(args) == 0 {
		return ""
	}
	next := wholeDiskResolve(args[0], cwd)
	if len(next) > wholeDiskMaxCwd {
		return ""
	}
	return next
}

func wholeDiskResolve(path, cwd string) string {
	path = strings.TrimSpace(path)
	if path == "" || path == "-" || strings.ContainsAny(path, "$`") || strings.HasPrefix(path, "~") {
		return ""
	}
	if strings.HasPrefix(path, "/") {
		if strings.HasSuffix(path, "/*") {
			return wholeDiskGlob(filepath.Clean(strings.TrimSuffix(path, "*")))
		}
		return path
	}
	if cwd == "" {
		return ""
	}
	if path == "*" || strings.HasSuffix(path, "/*") {
		return wholeDiskGlob(filepath.Join(cwd, strings.TrimSuffix(path, "*")))
	}
	return filepath.Join(cwd, path)
}

func wholeDiskGlob(dir string) string {
	return strings.TrimSuffix(dir, "/") + "/*"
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

func wholeDiskFind(args []string, cwd string) bool {
	roots := []string{}
	i := 0
leading:
	for i < len(args) {
		arg := args[i]
		switch {
		case arg == "-x":
			return false
		case arg == "--":
			i++
			break leading
		case arg == "-f" && i+1 < len(args):
			roots = append(roots, args[i+1])
			i += 2
		case arg == "-D" && i+1 < len(args):
			i += 2
		case wholeDiskFindLeadingFlags[arg] || strings.HasPrefix(arg, "-O"):
			i++
		default:
			break leading
		}
	}
	for i < len(args) {
		arg := args[i]
		if strings.HasPrefix(arg, "-") || arg == "(" || arg == "!" || arg == "\\(" || arg == ")" {
			break
		}
		roots = append(roots, arg)
		i++
	}
	if len(roots) == 0 {
		roots = append(roots, ".")
	}
	maxDepth := ""
	for j := i; j < len(args); j++ {
		arg := args[j]
		switch {
		case arg == "-xdev" || arg == "-mount":
			return false
		case arg == "-maxdepth":
			if j+1 < len(args) {
				maxDepth = args[j+1]
			}
			j++
		case wholeDiskFindExecPrimaries[arg]:
			for j+1 < len(args) && args[j+1] != ";" && args[j+1] != `\;` && args[j+1] != "+" {
				j++
			}
			j++
		case arg == "-fprintf":
			j += 2
		case wholeDiskFindValuePrimaries[arg] || strings.HasPrefix(arg, "-newer"):
			j++
		}
	}
	if maxDepth != "" && wholeDiskShallow(maxDepth) {
		return false
	}
	return wholeDiskAnyRoot(roots, cwd)
}

func wholeDiskShallow(value string) bool {
	depth, err := strconv.Atoi(strings.TrimSpace(value))
	return err == nil && depth <= 1
}

func wholeDiskFd(args []string, cwd string) bool {
	paths := []string{}
	positional := 0
	depth := ""
	base, baseSet := "", false
collect:
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--one-file-system" || arg == "--mount" || arg == "--xdev":
			return false
		case wholeDiskFdExecFlags[arg] || strings.HasPrefix(arg, "--exec=") || strings.HasPrefix(arg, "--exec-batch="):
			break collect
		case arg == "-d" || arg == "--max-depth" || arg == "--exact-depth":
			if i+1 < len(args) {
				depth = args[i+1]
				i++
			}
		case strings.HasPrefix(arg, "--max-depth=") || strings.HasPrefix(arg, "--exact-depth="):
			_, depth, _ = strings.Cut(arg, "=")
		case strings.HasPrefix(arg, "-d") && !strings.HasPrefix(arg, "--") && len(arg) > 2:
			depth = arg[2:]
		case arg == "-C" || arg == "--base-directory":
			if i+1 < len(args) {
				base, baseSet = args[i+1], true
				i++
			}
		case strings.HasPrefix(arg, "--base-directory="):
			_, base, _ = strings.Cut(arg, "=")
			baseSet = true
		case arg == "--search-path":
			if i+1 < len(args) {
				paths = append(paths, args[i+1])
				i++
			}
		case strings.HasPrefix(arg, "--search-path="):
			_, value, _ := strings.Cut(arg, "=")
			paths = append(paths, value)
		case wholeDiskFdValueFlags[arg]:
			i++
		case arg == "--":
			for _, rest := range args[i+1:] {
				if wholeDiskFdExecFlags[rest] {
					break
				}
				if positional > 0 {
					paths = append(paths, rest)
				}
				positional++
			}
			break collect
		case strings.HasPrefix(arg, "-"):
		default:
			if positional > 0 {
				paths = append(paths, arg)
			}
			positional++
		}
	}
	if depth != "" && wholeDiskShallow(depth) {
		return false
	}
	if baseSet {
		cwd = wholeDiskResolve(base, cwd)
	}
	if len(paths) == 0 {
		paths = append(paths, ".")
	}
	return wholeDiskAnyRoot(paths, cwd)
}

func wholeDiskAnyRoot(roots []string, cwd string) bool {
	for _, root := range roots {
		if wholeDiskRoot(wholeDiskResolve(root, cwd)) {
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
