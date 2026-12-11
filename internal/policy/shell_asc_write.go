package policy

import (
	"slices"
	"strconv"
	"strings"
)

var ascShells = map[string]bool{"sh": true, "bash": true, "dash": true, "zsh": true, "ksh": true, "ash": true, "fish": true, "csh": true, "tcsh": true, "mksh": true, "yash": true, "posh": true, "oksh": true, "ksh93": true, "xonsh": true, "elvish": true, "busybox": true, "source": true, "at": true, "batch": true, "nu": true, "osh": true, "ysh": true}

var ascInterpreters = map[string]bool{"ruby": true, "irb": true, "node": true, "nodejs": true, "bun": true, "deno": true, "osascript": true, "php": true, "lua": true, "luajit": true, "tclsh": true, "wish": true, "expect": true, "awk": true, "gawk": true, "mawk": true, "nawk": true, "pwsh": true, "powershell": true, "rscript": true, "julia": true, "swift": true, "groovy": true, "sed": true, "gsed": true, "make": true, "gmake": true, "tsx": true, "ts-node": true}

var ascStdinRunners = map[string]bool{"ed": true, "ex": true, "vi": true, "vim": true, "nvim": true, "dc": true, "sqlite3": true, "gdb": true, "lldb": true, "ftp": true, "sftp": true, "mysql": true, "psql": true, "m4": true, "gnuplot": true, "crontab": true, "tmux": true, "emacs": true, "guile": true, "racket": true, "sbcl": true, "clisp": true, "ocaml": true, "ghci": true, "jshell": true, "scala": true, "octave": true}

var ascUnsafeReaders = map[string]bool{"arch": true, "bat": true, "ack": true, "ag": true, "rg": true, "sort": true, "diff3": true}

var ascControlWords = map[string]bool{"if": true, "then": true, "elif": true, "else": true, "do": true, "done": true, "fi": true, "esac": true, "while": true, "until": true, "!": true, "{": true, "}": true}

var ascInterpreterValueFlags = []string{"-l", "-I", "-M", "-r", "-W", "-X", "-s", "-C", "--require", "--import", "--loader", "--encoding", "--input-type"}

func shellCommandMayRunASCWrite(text string, segments []shellSegment) bool {
	blockFed := false
	for _, segment := range segments {
		if len(segment.words) == 0 {
			continue
		}
		switch segment.words[0] {
		case "if", "while", "until", "for", "case", "select", "{":
			blockFed = blockFed || segment.piped
		case "done", "fi", "esac", "}":
			blockFed = blockFed || ascSegmentReadsInput(segment)
		}
	}
	free, parsed := ascFreeText(segments)
	loose := ascLooseWrite(free) || !parsed && ascLooseWrite(text)
	carry := false
	for _, segment := range segments {
		fed := segment.piped || carry || blockFed || segment.fileInput
		carry = carry || fed && len(segment.words) > 0 && strings.HasPrefix(segment.words[0], "#")
		words := ascCommandWords(segment.words)
		if len(words) == 0 || ascReaderSegment(segment) {
			continue
		}
		stdin := fed || ascSegmentReadsInput(segment)
		if fed && ascDynamicWord(words[0]) || stdin && words[0] == "." {
			return true
		}
		runnerWords := segment.words
		if ascFilterOperands(words) {
			runnerWords = segment.words[:len(segment.words)-len(words)+1]
		}
		for j, word := range runnerWords {
			name := ascProgramName(word)
			if stdin && (ascShells[name] || name == "parallel") || fed && (ascStdinRunners[name] || ascInterpreter(name) && ascReadsProgramFromStdin(name, segment.words[j+1:])) {
				return true
			}
		}
		if loose && ascProgramName(words[0]) != "asc" {
			return true
		}
	}
	return false
}

func shellSegmentMayRunASCWrite(segment shellSegment, depth int) bool {
	for _, text := range segment.expansions {
		if shellScriptMayRunASCWrite(text, depth) {
			return true
		}
	}
	if ascReaderSegment(segment) {
		return false
	}
	for _, text := range slices.Concat(segment.heredocBodies, segment.hereStrings) {
		if ascMentionsASC(text) && (shellScriptMayRunASCWrite(text, depth) || ascLooseWrite(text)) {
			return true
		}
	}
	command := len(segment.words) - len(ascCommandWords(segment.words))
	fed, replace := false, ""
	for i, word := range segment.words {
		args := segment.words[i+1:]
		name := ascProgramName(word)
		switch {
		case name == "asc" || i == command && ascDynamicWord(word):
			if fed {
				args = ascFedArgs(args, replace)
			}
			if ascMayWrite(args) {
				return true
			}
		case name == "eval":
			return fed || ascOpaqueScript(strings.Join(args, " "), segment.dynamic) || ascScriptMayWrite(strings.Join(args, " "), depth, i == command)
		case ascShells[name]:
			if fed {
				return true
			}
			for j, arg := range args {
				commandFlag := arg == "--command" || strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.Contains(arg, "c")
				if commandFlag && j+1 < len(args) && ascOpaqueScript(args[j+1], segment.dynamic) {
					return true
				}
			}
			for _, script := range slices.Concat(args, segment.heredocBodies, segment.hereStrings) {
				if ascScriptMayWrite(script, depth, i == command) {
					return true
				}
			}
		case name == "parallel" && (i == command || fed):
			return true
		case name == "xargs":
			program, value, ok := ascFedProgram(args)
			if !ok {
				return true
			}
			fed, replace, command = true, value, i+1+program
		case fed && ascInterpreter(name):
			if ascFedInterpreter(name, args, replace) {
				return true
			}
		case i == command && ascLiteralWriteShape(args) && shellVerbClass(name, args, FirstPartyCommandCatalog{}) == shellClassUnknown:
			return true
		case strings.Contains(strings.ToLower(word), "asc"):
			if shellScriptMayRunASCWrite(word, depth) || ascLooseWrite(strings.Join(segment.words[i:], " ")) {
				return true
			}
		}
	}
	return false
}

func shellScriptMayRunASCWrite(script string, depth int) bool {
	if depth >= 4 {
		return true
	}
	segments, ok := shellLex(script)
	if !ok {
		return ascMentionsASC(script) || strings.ContainsAny(script, " \t\r\n;|&") && strings.Contains(strings.ToLower(script), "asc")
	}
	if len(segments) == 1 && len(segments[0].words) == 1 && segments[0].words[0] == script {
		return ascLooseWrite(script)
	}
	if shellCommandMayRunASCWrite(script, segments) {
		return true
	}
	for _, segment := range segments {
		if shellSegmentMayRunASCWrite(segment, depth+1) {
			return true
		}
	}
	return false
}

func ascFreeText(segments []shellSegment) (string, bool) {
	var parts []string
	parsed := false
	for _, segment := range segments {
		words := ascCommandWords(segment.words)
		if len(words) > 0 && ascProgramName(words[0]) == "asc" {
			parsed = true
			parts = slices.Concat(parts, segment.words[:len(segment.words)-len(words)], segment.expansions)
			continue
		}
		parts = slices.Concat(parts, segment.words, segment.heredocBodies, segment.hereStrings, segment.expansions)
	}
	return strings.Join(parts, " "), parsed
}

func ascScriptMayWrite(script string, depth int, strict bool) bool {
	if _, ok := shellLex(script); !ok && strict {
		return true
	}
	return shellScriptMayRunASCWrite(script, depth)
}

func ascProgramName(word string) string {
	return strings.TrimPrefix(shellVerbName(word), "=")
}

func ascFilterOperands(words []string) bool {
	switch words[0] {
	case "rg":
		for _, arg := range words[1:] {
			if arg == "--" {
				break
			}
			if strings.HasPrefix(arg, "-") && strings.Trim(arg[1:], "Finwxi") != "" {
				return false
			}
		}
		return true
	case "sed":
		return shellSedIsReadOnly(words[1:])
	}
	return false
}

func ascSegmentReadsInput(segment shellSegment) bool {
	return segment.stdin || segment.fileInput || len(segment.heredocBodies) > 0 || len(segment.hereStrings) > 0
}

func ascCommandWords(words []string) []string {
	for len(words) > 0 && ascControlWords[words[0]] {
		words = words[1:]
	}
	if len(words) > 0 && (words[0] == "for" || words[0] == "select" || words[0] == "case") {
		return nil
	}
	if stripped, ok := shellStripCommandPrefixes(words); ok {
		return stripped
	}
	return words
}

func ascSafeReader(name string) bool {
	return shellReadVerbs[name] && !ascUnsafeReaders[name] || name == "read"
}

func ascReaderSegment(segment shellSegment) bool {
	words := segment.words
	for len(words) > 0 && ascControlWords[words[0]] {
		words = words[1:]
	}
	if segment.obfuscated || segment.writes || len(words) == 0 || len(ascCommandWords(segment.words)) != len(words) || slices.ContainsFunc(words, ascEvaluatedSubscript) {
		return false
	}
	switch words[0] {
	case "xargs":
		program, _, ok := ascFedProgram(words[1:])
		return ok && program < len(words)-1 && ascSafeReader(words[program+1])
	case "find":
		return shellFindClass(words[1:]) == shellClassRead
	}
	return ascSafeReader(words[0])
}

func ascEvaluatedSubscript(word string) bool {
	return strings.Contains(word, "[") && (strings.ContainsAny(word, "$`") || strings.Contains(word, shellSubstitutionPlaceholder))
}

func ascInterpreter(name string) bool {
	return ascInterpreters[name] || strings.HasPrefix(name, "python") || strings.HasPrefix(name, "pypy") || strings.HasPrefix(name, "perl")
}

func ascReadsProgramFromStdin(name string, args []string) bool {
	python := strings.HasPrefix(name, "python") || strings.HasPrefix(name, "pypy")
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-" || arg == "/dev/stdin" {
			return true
		}
		if !strings.HasPrefix(arg, "-") {
			return false
		}
		if arg == "-I" && python {
			continue
		}
		if slices.Contains(ascInterpreterValueFlags, arg) {
			i++
		}
	}
	return true
}

func ascFedInterpreter(name string, args []string, replace string) bool {
	return ascReadsProgramFromStdin(name, args) || replace != "" && slices.ContainsFunc(args, func(arg string) bool {
		return strings.Contains(arg, replace)
	})
}

func ascFedProgram(args []string) (int, string, bool) {
	replace := ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return i + 1, replace, true
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			return i, replace, true
		}
		if strings.HasPrefix(arg, "--") {
			name, value, attached := strings.Cut(arg, "=")
			switch name {
			case "--replace":
				replace = "{}"
				if attached {
					replace = value
				}
			case "--arg-file", "--delimiter", "--max-args", "--max-procs", "--max-lines", "--max-chars", "--eof", "--process-slot-var":
				if !attached {
					i++
				}
			case "--null", "--no-run-if-empty", "--open-tty", "--interactive", "--verbose", "--exit", "--show-limits":
			default:
				return 0, "", false
			}
			continue
		}
		for j := 1; j < len(arg); j++ {
			flag := arg[j]
			switch {
			case strings.IndexByte("0oprtx", flag) >= 0:
				continue
			case strings.IndexByte("iel", flag) >= 0:
				if flag == 'i' {
					replace = "{}"
					if j+1 < len(arg) {
						replace = arg[j+1:]
					}
				}
			case strings.IndexByte("IJELnPRSsad", flag) >= 0:
				value := arg[j+1:]
				if value == "" {
					if i+1 >= len(args) {
						return 0, "", false
					}
					i++
					value = args[i]
				}
				if flag == 'I' || flag == 'J' {
					replace = value
				}
			default:
				return 0, "", false
			}
			break
		}
	}
	return len(args), replace, true
}

func ascFedArgs(args []string, replace string) []string {
	fed := make([]string, 0, len(args)+1)
	for _, arg := range args {
		if replace != "" && strings.Contains(arg, replace) {
			arg = "$"
		}
		fed = append(fed, arg)
	}
	return append(fed, "$")
}

func ascOpaqueScript(script string, expanded bool) bool {
	if !strings.ContainsAny(script, "$`") && !strings.Contains(script, shellSubstitutionPlaceholder) {
		return false
	}
	if expanded {
		return true
	}
	segments, ok := shellLex(script)
	if !ok {
		return true
	}
	for _, segment := range segments {
		words := ascCommandWords(segment.words)
		if len(words) > 0 && ascDynamicWord(words[0]) {
			return true
		}
	}
	return false
}

func ascLiteralWriteShape(args []string) bool {
	if slices.ContainsFunc(args, ascDynamicWord) {
		args = slices.Clone(args)
		for i, arg := range args {
			if ascDynamicWord(arg) {
				args[i] = "\x00"
			}
		}
	}
	return len(args) > 0 && ascMayWrite(args)
}

func ascDynamicWord(word string) bool {
	if word == "[" || word == "[[" {
		return false
	}
	return strings.ContainsAny(word, "$`*?[{}") || strings.Contains(word, shellSubstitutionPlaceholder)
}

func ascWordMatches(element, word string) bool {
	for _, alternative := range strings.Split(element, "|") {
		if alternative == "*" || strings.EqualFold(alternative, word) {
			return true
		}
	}
	return false
}

func ascTokens(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-'
	})
}

var ascUnquote = strings.NewReplacer("'", "", "\"", "", "\\", "")

func ascMentionsASC(text string) bool {
	return slices.Contains(ascTokens(text), "asc") || slices.Contains(ascTokens(ascUnquote.Replace(text)), "asc")
}

func ascLooseWrite(text string) bool {
	for _, variant := range []string{text, ascUnquote.Replace(text)} {
		tokens := ascTokens(variant)
		if !slices.Contains(tokens, "asc") {
			continue
		}
		has := func(word string) bool { return slices.Contains(tokens, word) }
		if has("api") && (has("post") || has("put") || has("patch") || has("delete") || !has("get")) {
			return true
		}
		catalog, _, _ := ActiveShellVerbCatalog()
		for _, row := range catalog.rows {
			if !row.requiresAppID || len(row.pattern) == 0 {
				continue
			}
			if !slices.ContainsFunc(row.pattern, func(element string) bool {
				return !slices.ContainsFunc(tokens, func(token string) bool { return ascWordMatches(element, token) })
			}) {
				return true
			}
		}
	}
	return false
}

func ascMayWrite(args []string) bool {
	if ascPossiblePattern(args, []string{"api"}, false) && !ascAPIRead(args) {
		return true
	}
	catalog, _, _ := ActiveShellVerbCatalog()
	for _, row := range catalog.rows {
		if !row.requiresAppID || len(row.pattern) == 0 || !ascPossiblePattern(args, row.pattern, row.NoSubcommand) {
			continue
		}
		if len(row.RequireFlags) == 0 {
			return true
		}
		if slices.ContainsFunc(args, func(arg string) bool {
			if ascDynamicWord(arg) {
				return true
			}
			name, value, attached := strings.Cut(arg, "=")
			if !strings.HasPrefix(name, "-") || !slices.ContainsFunc(row.RequireFlags, func(flag string) bool {
				return strings.EqualFold(flag, "--"+shellCatalogFlagName(name))
			}) {
				return false
			}
			enabled, err := strconv.ParseBool(value)
			return !attached || err != nil || enabled
		}) {
			return true
		}
	}
	return false
}

func ascAPIRead(args []string) bool {
	api := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if api && strings.HasPrefix(arg, "/") && !strings.ContainsAny(arg, "$`") && !strings.Contains(arg, shellSubstitutionPlaceholder) {
			return true
		}
		if ascDynamicWord(arg) {
			return false
		}
		if strings.HasPrefix(arg, "-") {
			name, _, attached := strings.Cut(arg, "=")
			if slices.Contains(ascValueFlags, name) || name == "--query" {
				if !attached {
					i++
					if i < len(args) && ascDynamicWord(args[i]) {
						return false
					}
				}
			} else if !slices.Contains(ascBoolFlags, name) {
				return false
			}
			continue
		}
		if api {
			return strings.EqualFold(arg, "GET") || strings.Contains(arg, "/")
		}
		if !strings.EqualFold(arg, "api") {
			return false
		}
		api = true
	}
	return false
}

func ascPossiblePattern(args, pattern []string, exact bool) bool {
	matched := make([]bool, len(pattern)+1)
	matched[0] = true
	mayBeFlagValue := false
	for _, arg := range args {
		if ascDynamicWord(arg) {
			if first := slices.Index(matched, true); first >= 0 {
				for n := first; n < len(matched); n++ {
					matched[n] = true
				}
			}
			mayBeFlagValue = true
			if !exact && matched[len(pattern)] {
				return true
			}
			continue
		}
		if strings.HasPrefix(arg, "-") {
			mayBeFlagValue = !strings.Contains(arg, "=")
			continue
		}
		for n := len(pattern); n > 0; n-- {
			advance := matched[n-1] && ascWordMatches(pattern[n-1], arg)
			matched[n] = advance || mayBeFlagValue && matched[n]
		}
		matched[0] = mayBeFlagValue && matched[0]
		mayBeFlagValue = false
		if !exact && matched[len(pattern)] {
			return true
		}
		if !slices.Contains(matched, true) {
			return false
		}
	}
	return matched[len(pattern)]
}
