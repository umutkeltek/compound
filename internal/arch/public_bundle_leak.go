package arch

import (
	"regexp"
	"strings"
)

var publicBundleLeakScanPrefixes = []string{
	"skills/working-methods",
}

type publicBundleLeak struct {
	kind  string
	match string
}

type publicBundleLeakRule struct {
	kind string
	find func(line string) string
}

var publicBundleLeakRules = []publicBundleLeakRule{
	{"money amount", findPublicBundleMoney},
	{"e-mail address", findPublicBundleEmail},
	{"IP address", findPublicBundleIP},
	{"private host name", findPublicBundleHost},
	{"home or volume path", findPublicBundlePath},
	{"phone number", findPublicBundlePhone},
}

const (
	publicBundleCurrencyCodes = `USD|EUR|GBP|TRY|JPY|CHF|CAD|AUD|CNY|INR|SEK|NOK|DKK|PLN|BRL|MXN|RUB|TL`
	publicBundleGap           = `[\s\x{00A0}\x{2009}\x{202F}]?`
	publicBundleAmount        = `\d(?:[\d.,]|[\x{00A0}\x{2009}\x{202F}]\d)*`
	publicBundleSigns         = `[$€£¥₺₹₽₩]`
	publicBundleMoneyWords    = `dollars?|euros?|liras?|pounds?|bucks?`
)

var (
	publicBundleSignBefore = regexp.MustCompile(publicBundleSigns + publicBundleGap + publicBundleAmount)
	publicBundleSignAfter  = regexp.MustCompile(publicBundleAmount + publicBundleGap + publicBundleSigns)
	publicBundleCodeBefore = regexp.MustCompile(`(?i)\b(` + publicBundleCurrencyCodes + `)` + publicBundleGap + publicBundleAmount)
	publicBundleCodeAfter  = regexp.MustCompile(`(?i)` + publicBundleAmount + publicBundleGap + `(?:` + publicBundleCurrencyCodes + `)\b`)
	publicBundleWordAfter  = regexp.MustCompile(`(?i)\b` + publicBundleAmount + publicBundleGap + `(?:` + publicBundleMoneyWords + `)\b`)
	publicBundleShellParam = regexp.MustCompile(`^\$\d$`)
)

var publicBundleCodesThatAreWords = map[string]bool{"try": true, "cad": true, "rub": true}

var publicBundleShellWords = map[string]bool{
	"echo": true, "printf": true, "print": true, "cd": true, "cat": true, "ls": true, "rm": true, "cp": true,
	"mv": true, "mkdir": true, "exit": true, "return": true, "shift": true, "set": true, "local": true,
	"export": true, "eval": true, "exec": true, "source": true, "test": true, "read": true, "git": true, "grep": true,
}

var publicBundleWeight = regexp.MustCompile(`(?i)^` + publicBundleAmount + publicBundleGap + `pounds?\s+of\b`)

var publicBundleIPv4 = regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.(?:\d{1,3}|[xX*])\.(?:\d{1,3}|[xX*])`)

var publicBundleIPv6 = regexp.MustCompile(`(?i)(?:[0-9a-f]{1,4}:){7}[0-9a-f]{1,4}|[0-9a-f:]*::[0-9a-f:]*`)

var publicBundleVersionWords = map[string]bool{"version": true, "versions": true, "ver": true, "release": true, "build": true}

var publicBundleHost = regexp.MustCompile(`(?i)\b[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*\.(?:local|internal|lan|home\.arpa|ts\.net)\b`)

var publicBundleSpelledEmails = []*regexp.Regexp{
	regexp.MustCompile(`(?i)[a-z0-9._%+-]+\s*[\[({<]\s*at\s*[\])}>]\s*[a-z0-9-]+(?:\s*(?:[\[({<]\s*dot\s*[\])}>]|\.|\s+dot\s+)\s*[a-z0-9-]+)*`),
	regexp.MustCompile(`(?i)\b[a-z0-9._%+-]+\s+at\s+[a-z0-9-]+(?:\s+dot\s+[a-z0-9-]+)+\b`),
}

const publicBundlePathChars = "[^/\\s\"'`,;:()\\[\\]{}<>]"

var (
	publicBundleUnixPath    = regexp.MustCompile("(?i)(^|[^/\\w])/(Users|Volumes|home)/([a-z]" + publicBundlePathChars + "*)")
	publicBundleFileURLPath = regexp.MustCompile("(?i)file://(?:/[a-z]:)?/(Users|Volumes|home)/(" + publicBundlePathChars + "+)")
	publicBundleWSLPath     = regexp.MustCompile("(?i)/mnt/[a-z]/(Users|home)/(" + publicBundlePathChars + "+)")
	publicBundleTildePath   = regexp.MustCompile("(?i)~/(Projects|Code|src|dev|work|repos|git|GitHub|Sites)/(" + publicBundlePathChars + "+)")
	publicBundleFileName    = regexp.MustCompile(`\.[A-Za-z0-9]{1,5}$`)
	publicBundleWindowsPath = regexp.MustCompile(`(?i)\b[a-z]:\\Users\\([^\\\s"'` + "`" + `]+)`)
	publicBundleDrivePath   = regexp.MustCompile(`(?i)\b[a-z]:\\([^\\\s"'` + "`" + `<>|]+)\\([^\\\s"'` + "`" + `<>|]+)`)
)

var publicBundleSystemFolders = map[string]bool{"users": true, "windows": true, "programdata": true, "temp": true, "tmp": true}

var publicBundlePlaceholderNames = map[string]bool{"example": true, "my-project": true, "your-project": true, "project": true, "...": true}

var publicBundlePhonePatterns = []*regexp.Regexp{
	regexp.MustCompile(`\+\d[\d\s().-]{6,}\d`),
	regexp.MustCompile(`\(\d{3}\)\s?\d{3}[\s.-]\d{4}\b`),
}

var (
	publicBundleDashedPhone = regexp.MustCompile(`\b(\d)\d{2}[.-](\d)\d{2}[.-]\d{4}\b`)
	publicBundleLocalPhone  = regexp.MustCompile(`(?:^|[^\d+.,:/-])(\(?0\d{1,4}\)?(?:[ \x{00A0}]\d{2,4}){2,4})\b`)
	publicBundleDatePlus    = regexp.MustCompile(`^\+\d{4}-\d{1,2}-\d{1,2}$`)
	publicBundlePhoneWords  = regexp.MustCompile(`(?i)\b(?:call|phone|tel|telephone|mobile|cell|fax|whatsapp|dial)\b`)
)

func findPublicBundleLeaks(line string) []publicBundleLeak {
	var out []publicBundleLeak
	for _, rule := range publicBundleLeakRules {
		if m := rule.find(line); m != "" {
			out = append(out, publicBundleLeak{kind: rule.kind, match: m})
		}
	}
	return out
}

func findPublicBundleMoney(line string) string {
	for _, loc := range publicBundleSignBefore.FindAllStringIndex(line, -1) {
		if !publicBundleShellArgument(line, loc[0], loc[1]) {
			return strings.TrimSpace(line[loc[0]:loc[1]])
		}
	}
	for _, loc := range publicBundleSignAfter.FindAllStringIndex(line, -1) {
		if !publicBundleSignStartsShellVariable(line, loc[1]) {
			return strings.TrimSpace(line[loc[0]:loc[1]])
		}
	}
	for _, m := range publicBundleCodeBefore.FindAllStringSubmatchIndex(line, -1) {
		code := strings.ToLower(line[m[2]:m[3]])
		if publicBundleCodesThatAreWords[code] || publicBundleLetterAt(line, m[1]) {
			continue
		}
		return strings.TrimSpace(line[m[0]:m[1]])
	}
	if m := publicBundleCodeAfter.FindString(line); m != "" {
		return strings.TrimSpace(m)
	}
	for _, loc := range publicBundleWordAfter.FindAllStringIndex(line, -1) {
		if publicBundleWeight.MatchString(line[loc[0]:]) {
			continue
		}
		return strings.TrimSpace(line[loc[0]:loc[1]])
	}
	return ""
}

func publicBundleShellArgument(line string, start, end int) bool {
	if !publicBundleShellParam.MatchString(line[start:end]) {
		return false
	}
	if end < len(line) && strings.IndexByte(`"'}/)`, line[end]) >= 0 {
		return true
	}
	if strings.Count(line[:start], "`")%2 == 1 {
		return true
	}
	before := strings.Fields(line[:start])
	after := strings.Fields(line[end:])
	if len(before) > 0 && publicBundleShellWords[strings.ToLower(strings.TrimLeft(before[len(before)-1], "`$("))] {
		return true
	}
	return (len(before) > 0 && publicBundleShellParam.MatchString(before[len(before)-1])) ||
		(len(after) > 0 && publicBundleShellParam.MatchString(after[0]))
}

func publicBundleSignStartsShellVariable(line string, end int) bool {
	if end == 0 || line[end-1] != '$' || end >= len(line) {
		return false
	}
	next := line[end]
	return next == '{' || next == '(' || next == '_' || publicBundleWordByte(next)
}

func publicBundleLetterAt(line string, i int) bool {
	if i >= len(line) {
		return false
	}
	b := line[i]
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func publicBundleWordByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

var publicBundleLoopbackAddresses = map[string]bool{
	"127.0.0.1": true,
	"0.0.0.0":   true,
	"::1":       true,
}

func findPublicBundleEmail(line string) string {
	if m := genericEmailLeak.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	for _, re := range publicBundleSpelledEmails {
		if m := re.FindString(line); m != "" {
			return strings.TrimSpace(m)
		}
	}
	return ""
}

func publicBundleUndefang(line string) string {
	return strings.NewReplacer("[.]", ".", "(.)", ".", "{.}", ".").Replace(line)
}

func findPublicBundleIP(raw string) string {
	line := publicBundleUndefang(raw)
	for _, loc := range publicBundleIPv4.FindAllStringIndex(line, -1) {
		m := line[loc[0]:loc[1]]
		if loc[1] < len(line) && (publicBundleWordByte(line[loc[1]]) || line[loc[1]] == '*') {
			continue
		}
		if loc[1]+1 < len(line) && line[loc[1]] == '.' && publicBundleWordByte(line[loc[1]+1]) {
			continue
		}
		if publicBundleOctetsValid(m) && !publicBundleLoopbackAddresses[m] && !publicBundleAfterVersionWord(line, loc[0]) {
			return m
		}
	}
	for _, loc := range publicBundleIPv6.FindAllStringIndex(line, -1) {
		m := line[loc[0]:loc[1]]
		if publicBundleIPv6Shape(m) && publicBundleStandsAlone(line, loc[0], loc[1]) && !publicBundleLoopbackAddresses[m] && !publicBundleSliceStep(line, loc[0], m) {
			return m
		}
	}
	return ""
}

func publicBundleAfterVersionWord(line string, start int) bool {
	words := strings.Fields(line[:start])
	if len(words) == 0 {
		return false
	}
	return publicBundleVersionWords[strings.ToLower(strings.Trim(words[len(words)-1], ":=(\"'`"))]
}

func publicBundleSliceStep(line string, start int, m string) bool {
	if !strings.HasPrefix(m, "::") || start < 2 || line[start-1] != '[' {
		return false
	}
	before := line[start-2]
	return publicBundleWordByte(before) || before == '_' || before == ')' || before == ']'
}

func publicBundleOctetsValid(m string) bool {
	for _, part := range strings.Split(m, ".") {
		n := 0
		for _, r := range part {
			if r < '0' || r > '9' {
				n = -1
				break
			}
			n = n*10 + int(r-'0')
		}
		if n > 255 {
			return false
		}
	}
	return true
}

func publicBundleIPv6Shape(m string) bool {
	if strings.Count(m, ":") < 2 || strings.Count(m, "::") > 1 || !strings.ContainsAny(m, "0123456789") {
		return false
	}
	groups := 0
	for _, g := range strings.Split(m, ":") {
		if len(g) > 4 {
			return false
		}
		if g != "" {
			groups++
		}
	}
	return groups >= 1
}

func publicBundleStandsAlone(line string, start, end int) bool {
	isWord := func(b byte) bool {
		return b == '_' || b == ':' || publicBundleWordByte(b)
	}
	if start > 0 && isWord(line[start-1]) {
		return false
	}
	if end < len(line) && isWord(line[end]) {
		return false
	}
	return true
}

func findPublicBundleHost(line string) string {
	for _, loc := range publicBundleHost.FindAllStringIndex(line, -1) {
		if loc[0] > 0 && line[loc[0]-1] == '.' {
			continue
		}
		if loc[1]+1 < len(line) && line[loc[1]] == '.' && publicBundleWordByte(line[loc[1]+1]) {
			continue
		}
		if loc[1] < len(line) && line[loc[1]] == '(' {
			continue
		}
		return line[loc[0]:loc[1]]
	}
	return ""
}

func findPublicBundlePath(line string) string {
	for _, m := range publicBundleUnixPath.FindAllStringSubmatch(line, -1) {
		if isAllowedGenericLeakPathSegment(m[3]) {
			continue
		}
		return "/" + m[2] + "/" + m[3]
	}
	for _, re := range []*regexp.Regexp{publicBundleFileURLPath, publicBundleWSLPath} {
		for _, m := range re.FindAllStringSubmatch(line, -1) {
			if isAllowedGenericLeakPathSegment(m[2]) {
				continue
			}
			return m[0]
		}
	}
	for _, m := range publicBundleTildePath.FindAllStringSubmatch(line, -1) {
		if publicBundlePlaceholder(m[2]) || publicBundleFileName.MatchString(m[2]) {
			continue
		}
		return m[0]
	}
	for _, m := range publicBundleWindowsPath.FindAllStringSubmatch(line, -1) {
		if isAllowedGenericLeakPathSegment(m[1]) {
			continue
		}
		return m[0]
	}
	for _, m := range publicBundleDrivePath.FindAllStringSubmatch(line, -1) {
		if publicBundleSystemFolders[strings.ToLower(m[1])] || publicBundlePlaceholder(m[2]) {
			continue
		}
		return m[0]
	}
	return ""
}

func publicBundlePlaceholder(segment string) bool {
	if segment == "" || strings.ContainsAny(segment[:1], "<{$*") {
		return true
	}
	return publicBundlePlaceholderNames[strings.ToLower(segment)] || isAllowedGenericLeakPathSegment(segment)
}

func findPublicBundlePhone(line string) string {
	for _, re := range publicBundlePhonePatterns {
		for _, m := range re.FindAllString(line, -1) {
			if publicBundleDatePlus.MatchString(m) {
				continue
			}
			if n := publicBundleDigits(m); n >= 8 && n <= 15 {
				return strings.TrimSpace(m)
			}
		}
	}
	for _, m := range publicBundleDashedPhone.FindAllStringSubmatch(line, -1) {
		nanp := m[1] >= "2" && m[2] >= "2"
		if nanp || publicBundlePhoneWords.MatchString(line) {
			return m[0]
		}
	}
	for _, m := range publicBundleLocalPhone.FindAllStringSubmatch(line, -1) {
		if n := publicBundleDigits(m[1]); n >= 9 && n <= 12 {
			return strings.TrimSpace(m[1])
		}
	}
	return ""
}

func publicBundleDigits(s string) int {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}
