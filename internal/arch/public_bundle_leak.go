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

const publicBundleCurrencyCodes = `USD|EUR|GBP|TRY|JPY|CHF|CAD|AUD|CNY|INR|SEK|NOK|DKK|PLN|BRL|MXN|RUB`

var publicBundleMoneyPatterns = []*regexp.Regexp{
	regexp.MustCompile(`[$€£¥₺₹₽₩]\s?\d[\d.,]*`),
	regexp.MustCompile(`\d[\d.,]*\s?[€£¥₺₹₽₩]`),
	regexp.MustCompile(`\b(?:` + publicBundleCurrencyCodes + `)\s?\d[\d.,]*`),
	regexp.MustCompile(`\d[\d.,]*\s?(?:` + publicBundleCurrencyCodes + `)\b`),
	regexp.MustCompile(`(?i)\b\d[\d.,]*\s?(?:dollars?|euros?)\b`),
}

var publicBundleIPv4 = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)

var publicBundleIPv6 = regexp.MustCompile(`(?i)(?:[0-9a-f]{1,4}:){7}[0-9a-f]{1,4}|[0-9a-f:]*::[0-9a-f:]*`)

var publicBundleHost = regexp.MustCompile(`(?i)\b[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*\.(?:local|internal)\b`)

var publicBundleUnixPath = regexp.MustCompile("(?i)(^|[^/\\w])/(Users|Volumes|home)/([a-z][^/\\s\"'`,;:()\\[\\]{}<>]*)")

var publicBundleWindowsPath = regexp.MustCompile(`(?i)\b[a-z]:\\Users\\([^\\\s"'` + "`" + `]+)`)

var publicBundlePhonePatterns = []*regexp.Regexp{
	regexp.MustCompile(`\+\d[\d\s().-]{6,}\d`),
	regexp.MustCompile(`\(\d{3}\)\s?\d{3}[\s.-]\d{4}\b`),
	regexp.MustCompile(`\b\d{3}[.-]\d{3}[.-]\d{4}\b`),
}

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
	for _, re := range publicBundleMoneyPatterns {
		for _, loc := range re.FindAllStringIndex(line, -1) {
			if publicBundleQuotedShellArgument(line, loc[0], loc[1]) {
				continue
			}
			return strings.TrimSpace(line[loc[0]:loc[1]])
		}
	}
	return ""
}

func publicBundleQuotedShellArgument(line string, start, end int) bool {
	m := line[start:end]
	if len(m) != 2 || m[0] != '$' || end >= len(line) {
		return false
	}
	return strings.IndexByte(`"'}/)`, line[end]) >= 0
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
	return ""
}

func findPublicBundleIP(line string) string {
	for _, m := range publicBundleIPv4.FindAllString(line, -1) {
		if publicBundleOctetsValid(m) && !publicBundleLoopbackAddresses[m] {
			return m
		}
	}
	for _, loc := range publicBundleIPv6.FindAllStringIndex(line, -1) {
		m := line[loc[0]:loc[1]]
		if publicBundleIPv6Shape(m) && publicBundleStandsAlone(line, loc[0], loc[1]) && !publicBundleLoopbackAddresses[m] {
			return m
		}
	}
	return ""
}

func publicBundleOctetsValid(m string) bool {
	for _, part := range strings.Split(m, ".") {
		n := 0
		for _, r := range part {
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
		return b == '_' || b == ':' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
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
	return publicBundleHost.FindString(line)
}

func findPublicBundlePath(line string) string {
	for _, m := range publicBundleUnixPath.FindAllStringSubmatch(line, -1) {
		if isAllowedGenericLeakPathSegment(m[3]) {
			continue
		}
		return "/" + m[2] + "/" + m[3]
	}
	for _, m := range publicBundleWindowsPath.FindAllStringSubmatch(line, -1) {
		if isAllowedGenericLeakPathSegment(m[1]) {
			continue
		}
		return m[0]
	}
	return ""
}

func findPublicBundlePhone(line string) string {
	for _, re := range publicBundlePhonePatterns {
		for _, m := range re.FindAllString(line, -1) {
			digits := 0
			for _, r := range m {
				if r >= '0' && r <= '9' {
					digits++
				}
			}
			if digits >= 8 && digits <= 15 {
				return strings.TrimSpace(m)
			}
		}
	}
	return ""
}
