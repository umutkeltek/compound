package agentloop

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

func collapseProgress(text string) string {
	if !strings.Contains(text, "\r") {
		return text
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		parts := strings.Split(line, "\r")
		lines[i] = ""
		for j := len(parts) - 1; j >= 0; j-- {
			if parts[j] != "" {
				lines[i] = parts[j]
				break
			}
		}
	}
	return strings.Join(lines, "\n")
}

const (
	lineLimit    = 600
	lineTailKept = 150
)

func clipLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if len(line) > lineLimit {
			head, tail := strings.ToValidUTF8(line[:lineLimit-lineTailKept], ""), strings.ToValidUTF8(line[len(line)-lineTailKept:], "")
			lines[i] = fmt.Sprintf("%s [... %d characters of this line left out ...] %s", head, len(line)-lineLimit, tail)
		}
	}
	return strings.Join(lines, "\n")
}

func shorten(text string, limit int, savedAt string) string {
	if len(text) <= limit {
		return text
	}
	text = clipLines(text)
	if len(text) <= limit {
		if savedAt == "" {
			return text
		}
		return strings.TrimRight(text, "\n") + "\n[long lines were cut; everything is in " + savedAt + "]"
	}
	headEnd, tailStart := limit/3, len(text)-(limit-limit/3)
	if cut := strings.LastIndexByte(text[:headEnd], '\n'); cut > headEnd/2 {
		headEnd = cut + 1
	}
	if cut := strings.IndexByte(text[tailStart:], '\n'); cut >= 0 && cut < (len(text)-tailStart)/2 {
		tailStart += cut + 1
	}
	for headEnd > 0 && !utf8.RuneStart(text[headEnd]) {
		headEnd--
	}
	for tailStart < len(text) && !utf8.RuneStart(text[tailStart]) {
		tailStart++
	}
	first := strings.Count(text[:headEnd], "\n") + 1
	last := first + strings.Count(text[headEnd:tailStart], "\n")
	note := fmt.Sprintf("[... %d characters left out, lines %d-%d of %d", tailStart-headEnd, first, last, strings.Count(text, "\n")+1)
	if savedAt != "" {
		note += fmt.Sprintf("; everything is in %s, search it with grep -n or print a range with sed -n", savedAt)
	}
	return strings.TrimRight(text[:headEnd], "\n") + "\n" + note + " ...]\n" + text[tailStart:]
}
