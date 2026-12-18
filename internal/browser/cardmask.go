package browser

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const cardMask = "[CARD-MASKED]"

var (
	cardNumberLabelRe = regexp.MustCompile(`(?i)card\s*(?:number|num\b|no\b|#)|\bcc[-_ ]?(?:number|num)\b|cardnumber|credit\s*card|debit\s*card|kart\s*(?:numaras|no\b)|kartennummer|num[ée]ro\s+de\s+carte|n[úu]mero\s+de\s+tarjeta|numero\s+di\s+carta`)
	cardCodeLabelRe   = regexp.MustCompile(`(?i)\bcvc2?\b|\bcvv2?\b|\bcsc\b|\bcc[-_ ]?csc\b|security\s*code|card\s*code|verification\s*(?:code|number|value)|g[üu]venlik\s*kodu|pr[üu]fnummer|cryptogramme`)
	cardExpiryLabelRe = regexp.MustCompile(`(?i)expir|\bexp\b|\bexp[-_ ]?(?:date|month|year|mm|yy)\b|\bcc[-_ ]?exp|\bmm\s*/\s*yy|valid\s*(?:thru|through|until)|son\s*kullanma|ablaufdatum|g[üu]ltig\s*bis|date\s+d.expiration|vencimiento`)

	cardFieldLineRe  = regexp.MustCompile(`^(\s*)- ([A-Za-z][\w-]*) "((?:[^"\\]|\\.)*)"(.*)$`)
	cardFieldTailRe  = regexp.MustCompile(`^((?: \[[^\]]*\])?):[ \t]?(.*)$`)
	cardAttrValueRe  = regexp.MustCompile(`\b(selected|value)="[^"]*"`)
	cardQuotedRe     = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	cardJSONMemberRe = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"(\s*:\s*)("(?:[^"\\]|\\.)*"|-?\d+)`)
	cardDigitRunRe   = regexp.MustCompile(`[0-9]+(?:[ \-\x{00A0}\x{2009}\x{202F}][0-9]+)*`)
	cardSeparatorRe  = regexp.MustCompile(`[ \-\x{00A0}\x{2009}\x{202F}]`)
	cardAfterPANRe   = regexp.MustCompile(`^[^\d\n]{1,16}?\b(\d{1,2} ?/ ?\d{2,4})\b(?:[^\d\n]{1,16}?\b(\d{3,4})\b)?`)
	cardMemberLineRe = regexp.MustCompile(`^\s*"(?:[^"\\]|\\.)*"\s*:\s*$`)
	cardCodeKVRe     = regexp.MustCompile(`(?i)(?:\bcvc2?|\bcvv2?|\bcsc|security\s*code|card\s*code|g[üu]venlik\s*kodu)\b(?:[^\n\d:=\[]{0,20}?[:=])?\s*"?(\d{3,4})\b`)
	cardExpiryKVRe   = regexp.MustCompile(`(?i)(?:expir\w*|\bexp(?:[-_ ]?(?:date|month|year))?\b|valid\s*(?:thru|through)|son\s*kullanma(?:\s*tarihi)?)[^\n\d:=\[]{0,20}?[:=]\s*"?(\d{1,2}\s?[/\-.]\s?\d{2,4}|\d{1,4})\b`)
	cardExpiryNearRe = regexp.MustCompile(`(?i)(?:expir\w*|\bexp\b|\bexp[-_ ]?date|valid\s*(?:thru|through)|son\s*kullanma(?:\s*tarihi)?)[^\n\d:=]{0,12}?\b(\d{1,2} ?/ ?\d{2,4})\b`)
	cardHTMLTagRe    = regexp.MustCompile(`(?i)<(?:input|select|textarea)\b[^>]*>`)
	cardHTMLAttrRe   = regexp.MustCompile(`(?i)\b(name|id|autocomplete|aria-label|placeholder|data-elements-stable-field-name)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	cardHTMLValueRe  = regexp.MustCompile(`(?i)\bvalue\s*=\s*(?:"[^"]*"|'[^']*')`)
	cardShortValueRe = regexp.MustCompile(`^\d{1,2}\s?[/\-.]\s?\d{2,4}$|^\d{1,4}$`)
	cardCodeValueRe  = regexp.MustCompile(`^\d{3,4}$`)
)

var cardFieldSkipRoles = map[string]bool{
	"heading": true, "button": true, "link": true, "StaticText": true, "paragraph": true, "p": true,
	"LabelText": true, "text": true, "img": true, "image": true, "listitem": true, "cell": true,
	"columnheader": true, "rowheader": true, "row": true, "tab": true, "menuitem": true, "option": true,
	"checkbox": true, "radio": true, "switch": true,
}

var cardValueRoles = map[string]bool{"textbox": true, "combobox": true, "spinbutton": true, "searchbox": true}

var cardNumberKeys = map[string]bool{
	"cardnumber": true, "ccnumber": true, "ccnum": true, "cardnum": true, "cardno": true, "creditcardnumber": true,
	"debitcardnumber": true, "accountnumbercard": true,
}

var cardCodeKeys = map[string]bool{
	"cvc": true, "cvv": true, "cvc2": true, "cvv2": true, "csc": true, "cccsc": true, "cvn": true, "securitycode": true,
	"cardcode": true, "cardcvc": true, "cardcvv": true, "cardcsc": true, "cardsecuritycode": true, "cardverificationcode": true,
}

var cardExpiryKeys = map[string]bool{
	"expiry": true, "expiration": true, "expirationdate": true, "expirydate": true, "expdate": true, "expmonth": true,
	"expyear": true, "expirymonth": true, "expiryyear": true, "expirationmonth": true, "expirationyear": true, "ccexp": true,
	"ccexpmonth": true, "ccexpyear": true, "cardexpiry": true, "cardexp": true, "cardexpmonth": true, "cardexpyear": true,
	"cardexpiration": true, "cardexpirationdate": true, "cardexpirydate": true,
}

type cardField struct {
	indent int
	value  string
	echo   bool
	pick   bool
}

type cardMasker struct {
	fields []cardField
	count  int
	picks  int
	seen   []string
	known  []string
}

func maskCardText(s string) (string, int) {
	return maskCardTextDepth(s, 0)
}

func typedCardValues(s string) int {
	m := &cardMasker{}
	for _, line := range strings.Split(s, "\n") {
		m.line(strings.TrimRight(line, "\r"))
	}
	return m.typedCount()
}

func cardFieldValues(s string) []string {
	m := &cardMasker{}
	for _, line := range strings.Split(s, "\n") {
		m.line(strings.TrimRight(line, "\r"))
	}
	return m.seen
}

func maskCardTextDepth(s string, depth int) (string, int) {
	m := &cardMasker{}
	lines := strings.SplitAfter(s, "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, raw := range lines {
		body := strings.TrimRight(raw, "\r\n")
		b.WriteString(m.lineDepth(body, depth))
		b.WriteString(raw[len(body):])
	}
	return b.String(), m.count
}

func (m *cardMasker) line(s string) string {
	return m.lineDepth(s, 0)
}

func (m *cardMasker) lineDepth(s string, depth int) string {
	trimmed := strings.TrimSpace(s)
	if (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) && json.Valid([]byte(trimmed)) {
		return m.maskJSONLine(s, depth)
	}
	s = m.maskKnownValues(s)
	s = m.maskSnapshotLine(s)
	s = m.maskJSONMembers(s)
	s = m.maskLabelledValues(s)
	s = m.maskHTMLFields(s)
	return m.maskCardNumbers(s)
}

func (m *cardMasker) maskJSONLine(s string, depth int) string {
	s = m.maskKnownValues(s)
	s = m.maskJSONMembers(s)
	if depth >= 3 {
		return s
	}
	return cardQuotedRe.ReplaceAllStringFunc(s, func(lit string) string {
		if !strings.ContainsAny(lit, "0123456789") {
			return lit
		}
		var decoded string
		if err := json.Unmarshal([]byte(lit), &decoded); err != nil {
			return lit
		}
		masked, n := maskCardTextDepth(decoded, depth+1)
		if n == 0 {
			return lit
		}
		m.count += n
		return encodeJSONString(masked)
	})
}

func (m *cardMasker) maskKnownValues(s string) string {
	for _, v := range m.known {
		if v == "" || v == cardMask {
			continue
		}
		if strings.TrimSpace(s) == v {
			m.count++
			return strings.Replace(s, v, cardMask, 1)
		}
		quoted := encodeJSONString(v)
		for _, prefix := range []string{`"value":`, `"value": `} {
			if strings.Contains(s, prefix+quoted) {
				m.count++
				s = strings.ReplaceAll(s, prefix+quoted, prefix+`"`+cardMask+`"`)
			}
		}
	}
	return s
}

func encodeJSONString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return `"` + cardMask + `"`
	}
	return strings.TrimRight(buf.String(), "\n")
}

func (m *cardMasker) maskSnapshotLine(s string) string {
	indent := len(s) - len(strings.TrimLeft(s, " \t"))
	for len(m.fields) > 0 && (strings.TrimSpace(s) == "" || indent <= m.fields[len(m.fields)-1].indent) {
		if strings.TrimSpace(s) == "" {
			break
		}
		m.fields = m.fields[:len(m.fields)-1]
	}
	if len(m.fields) > 0 && strings.TrimSpace(s) != "" {
		s = m.maskDescendant(s)
	}
	match := cardFieldLineRe.FindStringSubmatch(s)
	if match == nil {
		return s
	}
	role, label, rest := match[2], match[3], match[4]
	if cardFieldSkipRoles[role] || !isCardLabel(label) {
		return s
	}
	field := cardField{indent: len(match[1]), echo: cardValueRoles[role], pick: role == "combobox" || role == "listbox"}
	maskedRest := cardAttrValueRe.ReplaceAllStringFunc(rest, func(attr string) string {
		m.count++
		m.countPick(field.pick, attr)
		name := attr[:strings.Index(attr, "=")]
		m.seen = append(m.seen, strings.TrimSuffix(attr[len(name)+2:], `"`))
		return name + `="` + cardMask + `"`
	})
	if tail := cardFieldTailRe.FindStringSubmatch(maskedRest); tail != nil {
		value := strings.TrimSpace(tail[2])
		if value != "" && value != cardMask {
			field.value = value
			field.echo = true
			m.seen = append(m.seen, value)
			m.count++
			m.countPick(field.pick, value)
			maskedRest = tail[1] + ": " + cardMask
		}
	}
	m.fields = append(m.fields, field)
	return s[:len(s)-len(rest)] + maskedRest
}

func (m *cardMasker) maskDescendant(s string) string {
	for _, f := range m.fields {
		if f.value != "" && strings.Contains(s, f.value) {
			m.count += strings.Count(s, f.value)
			for i := 0; i < strings.Count(s, f.value); i++ {
				m.countPick(f.pick, f.value)
			}
			s = strings.ReplaceAll(s, f.value, cardMask)
		}
	}
	echo := false
	for _, f := range m.fields {
		echo = echo || f.echo
	}
	if !echo {
		return s
	}
	match := cardFieldLineRe.FindStringSubmatch(s)
	if match == nil || match[2] != "StaticText" || match[3] == cardMask {
		return s
	}
	m.count++
	m.countPick(m.fields[len(m.fields)-1].pick, match[3])
	return s[:len(s)-len(match[3])-len(match[4])-1] + cardMask + `"` + match[4]
}

func (m *cardMasker) countPick(pick bool, value string) {
	if pick && countDigits(value) < 12 {
		m.picks++
	}
}

func (m *cardMasker) typedCount() int {
	return m.count - m.picks
}

func isCardLabel(label string) bool {
	return cardNumberLabelRe.MatchString(label) || cardCodeLabelRe.MatchString(label) || cardExpiryLabelRe.MatchString(label)
}

func normalizeCardKey(k string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(k) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func cardKeyValueMasked(key, value string) bool {
	n := normalizeCardKey(key)
	digits := countDigits(value)
	switch {
	case cardNumberKeys[n]:
		return digits >= 12
	case cardCodeKeys[n]:
		return cardCodeValueRe.MatchString(strings.TrimSpace(value))
	case cardExpiryKeys[n]:
		return cardShortValueRe.MatchString(strings.TrimSpace(value))
	}
	return false
}

func countDigits(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			n++
		}
	}
	return n
}

func (m *cardMasker) maskJSONMembers(s string) string {
	if !strings.Contains(s, ":") {
		return s
	}
	idx := cardJSONMemberRe.FindAllStringSubmatchIndex(s, -1)
	if idx == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, loc := range idx {
		var key string
		if err := json.Unmarshal([]byte(`"`+s[loc[2]:loc[3]]+`"`), &key); err != nil {
			continue
		}
		raw := s[loc[6]:loc[7]]
		value := raw
		if strings.HasPrefix(raw, `"`) {
			if err := json.Unmarshal([]byte(raw), &value); err != nil {
				continue
			}
		}
		if value == cardMask || !cardKeyValueMasked(key, value) {
			continue
		}
		m.count++
		b.WriteString(s[last:loc[6]])
		b.WriteString(`"` + cardMask + `"`)
		last = loc[7]
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func (m *cardMasker) maskLabelledValues(s string) string {
	for _, re := range []*regexp.Regexp{cardCodeKVRe, cardExpiryKVRe, cardExpiryNearRe} {
		s = m.replaceGroup(s, re)
	}
	return s
}

func (m *cardMasker) replaceGroup(s string, re *regexp.Regexp) string {
	idx := re.FindAllStringSubmatchIndex(s, -1)
	if idx == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, loc := range idx {
		if loc[2] < last || s[loc[2]:loc[3]] == cardMask || partOfLongerDate(s, loc[3]) {
			continue
		}
		m.count++
		b.WriteString(s[last:loc[2]])
		b.WriteString(cardMask)
		last = loc[3]
	}
	b.WriteString(s[last:])
	return b.String()
}

func partOfLongerDate(s string, end int) bool {
	return end+1 < len(s) && strings.ContainsRune("/-.", rune(s[end])) && s[end+1] >= '0' && s[end+1] <= '9'
}

func (m *cardMasker) maskHTMLFields(s string) string {
	if !strings.Contains(s, "<") {
		return s
	}
	return cardHTMLTagRe.ReplaceAllStringFunc(s, func(tag string) string {
		if !htmlTagIsCardField(tag) {
			return tag
		}
		return cardHTMLValueRe.ReplaceAllStringFunc(tag, func(string) string {
			m.count++
			return `value="` + cardMask + `"`
		})
	})
}

func htmlTagIsCardField(tag string) bool {
	for _, attr := range cardHTMLAttrRe.FindAllStringSubmatch(tag, -1) {
		name, value := strings.ToLower(attr[1]), attr[2]+attr[3]
		lower := strings.ToLower(strings.TrimSpace(value))
		if name == "autocomplete" {
			if strings.HasPrefix(lower, "cc-number") || strings.HasPrefix(lower, "cc-csc") || strings.HasPrefix(lower, "cc-exp") {
				return true
			}
			continue
		}
		n := normalizeCardKey(value)
		if cardNumberKeys[n] || cardCodeKeys[n] || cardExpiryKeys[n] || isCardLabel(value) {
			return true
		}
	}
	return false
}

func (m *cardMasker) maskCardNumbers(s string) string {
	idx := cardDigitRunRe.FindAllStringIndex(s, -1)
	if idx == nil {
		return s
	}
	type span struct{ start, end int }
	var spans []span
	consumed := 0
	for _, loc := range idx {
		start, end := loc[0], loc[1]
		if start < consumed || wordRuneBefore(s, start) || wordRuneAfter(s, end) {
			continue
		}
		if cardJSONNumber(s, start, end) {
			continue
		}
		for _, w := range luhnWindows(s[start:end]) {
			ws, we := start+w[0], start+w[1]
			spans = append(spans, span{ws, we})
			consumed = we
			if after := cardAfterPANRe.FindStringSubmatchIndex(s[we:]); after != nil {
				spans = append(spans, span{we + after[2], we + after[3]})
				consumed = we + after[3]
				if after[4] >= 0 {
					spans = append(spans, span{we + after[4], we + after[5]})
					consumed = we + after[5]
				}
			}
		}
	}
	if len(spans) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, sp := range spans {
		if sp.start < last {
			continue
		}
		m.count++
		b.WriteString(s[last:sp.start])
		b.WriteString(cardMask)
		last = sp.end
	}
	b.WriteString(s[last:])
	return b.String()
}

func cardJSONNumber(s string, start, end int) bool {
	if cardSeparatorRe.MatchString(s[start:end]) {
		return false
	}
	if !cardMemberLineRe.MatchString(s[:start]) {
		return false
	}
	rest := strings.TrimSpace(s[end:])
	return rest == "" || rest == ","
}

func wordRuneBefore(s string, i int) bool {
	if i == 0 {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return unicode.IsLetter(r) || r == '_'
}

func wordRuneAfter(s string, i int) bool {
	if i >= len(s) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return unicode.IsLetter(r) || r == '_'
}

func luhnWindows(run string) [][2]int {
	type group struct{ start, end int }
	var groups []group
	for _, loc := range regexp.MustCompile(`[0-9]+`).FindAllStringIndex(run, -1) {
		groups = append(groups, group{loc[0], loc[1]})
	}
	var out [][2]int
	for i := 0; i < len(groups); {
		found := -1
		for j := len(groups) - 1; j >= i; j-- {
			if j-i > 18 {
				continue
			}
			digits := 0
			ok := true
			for k := i; k <= j; k++ {
				n := groups[k].end - groups[k].start
				digits += n
				if j > i && (n < 3 || n > 8) {
					ok = false
				}
			}
			if !ok || digits < 13 || digits > 19 {
				continue
			}
			if d := stripNonDigits(run[groups[i].start:groups[j].end]); d[0] >= '2' && d[0] <= '6' && luhnValid(d) {
				found = j
				break
			}
		}
		if found < 0 {
			i++
			continue
		}
		out = append(out, [2]int{groups[i].start, groups[found].end})
		i = found + 1
	}
	return out
}

func stripNonDigits(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func luhnValid(digits string) bool {
	if len(digits) < 13 || len(digits) > 19 {
		return false
	}
	sum := 0
	double := false
	for i := len(digits) - 1; i >= 0; i-- {
		n := int(digits[i] - '0')
		if double {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
		double = !double
	}
	return sum%10 == 0
}
