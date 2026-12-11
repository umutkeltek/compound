package policy

import (
	"slices"
	"strconv"
	"strings"
)

func shellSegmentMayRunASCWrite(segment shellSegment, depth int) bool {
	for i, word := range segment.words {
		args := segment.words[i+1:]
		switch shellVerbName(word) {
		case "asc":
			if ascMayWrite(args) {
				return true
			}
		case "eval":
			return shellScriptMayRunASCWrite(strings.Join(args, " "), depth)
		case "sh", "bash", "dash", "zsh", "ksh", "ash":
			for _, script := range args {
				if shellScriptMayRunASCWrite(script, depth) {
					return true
				}
			}
			for _, script := range segment.heredocBodies {
				if shellScriptMayRunASCWrite(script, depth) {
					return true
				}
			}
		default:
			if strings.Contains(word, "asc") && shellScriptMayRunASCWrite(word, depth) {
				return true
			}
		}
	}
	return false
}

func shellScriptMayRunASCWrite(script string, depth int) bool {
	if !strings.ContainsAny(script, " \t\r\n;|&") {
		return false
	}
	if depth >= 4 {
		return true
	}
	segments, ok := shellLex(script)
	if !ok {
		return strings.Contains(script, "asc")
	}
	for _, segment := range segments {
		if shellSegmentMayRunASCWrite(segment, depth+1) {
			return true
		}
	}
	return false
}

func ascMayWrite(args []string) bool {
	if ascPossiblePattern(args, []string{"api"}, false) {
		return !ascAPIRead(args)
	}
	catalog, _, _ := ActiveShellVerbCatalog()
	for _, row := range catalog.rows {
		if !row.requiresAppID || !ascPossiblePattern(args, row.pattern, row.NoSubcommand) {
			continue
		}
		if len(row.RequireFlags) == 0 {
			return true
		}
		if slices.ContainsFunc(args, func(arg string) bool {
			name, value, attached := strings.Cut(arg, "=")
			if !strings.HasPrefix(name, "-") || !slices.Contains(row.RequireFlags, "--"+shellCatalogFlagName(name)) {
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
		if strings.HasPrefix(arg, "-") {
			name, _, attached := strings.Cut(arg, "=")
			if slices.Contains(ascValueFlags, name) || name == "--query" {
				if !attached {
					i++
				}
			} else if !slices.Contains(ascBoolFlags, name) {
				return false
			}
			continue
		}
		if api {
			return strings.EqualFold(arg, "GET") || strings.Contains(arg, "/") && !strings.ContainsAny(arg, "$`")
		}
		if arg != "api" {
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
		if strings.HasPrefix(arg, "-") {
			mayBeFlagValue = !strings.Contains(arg, "=")
			continue
		}
		for n := len(pattern); n > 0; n-- {
			advance := matched[n-1] && shellCatalogPatternWordMatches(pattern[n-1], arg)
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
