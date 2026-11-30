package harness

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func hnlawDecodeTOMLBasic(escaped string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(escaped); {
		r, size := utf8.DecodeRuneInString(escaped[i:])
		switch {
		case r == '"':
			return "", fmt.Errorf("unescaped quote at byte %d", i)
		case r < 0x20 && r != '\t', r == 0x7f:
			return "", fmt.Errorf("raw control byte %#x at byte %d", r, i)
		case r != '\\':
			b.WriteRune(r)
			i += size
			continue
		}
		if i+1 >= len(escaped) {
			return "", fmt.Errorf("dangling backslash")
		}
		simple := map[byte]string{'b': "\b", 't': "\t", 'n': "\n", 'f': "\f", 'r': "\r", '"': "\"", '\\': "\\"}
		if out, ok := simple[escaped[i+1]]; ok {
			b.WriteString(out)
			i += 2
			continue
		}
		width := map[byte]int{'u': 4, 'U': 8}[escaped[i+1]]
		if width == 0 || i+2+width > len(escaped) {
			return "", fmt.Errorf("bad escape at byte %d", i)
		}
		code, err := strconv.ParseUint(escaped[i+2:i+2+width], 16, 32)
		if err != nil || !utf8.ValidRune(rune(code)) {
			return "", fmt.Errorf("bad unicode escape at byte %d", i)
		}
		b.WriteRune(rune(code))
		i += 2 + width
	}
	return b.String(), nil
}

func hnlawEscapeCandidate(c *hnlawCase) string {
	pool := []rune{'a', 'Z', '0', ' ', '#', '=', '[', ']', '\'', '"', '\\', 'é', '日', '😀', 0x7f, 0x7e, 0x20, 0x1f, 0x00, '\t', '\n', '\r', '\b', '\f', 0x0b, 0x1b, 0x85, 0x2028}
	n := c.rng.IntN(12)
	out := make([]rune, n)
	for i := range out {
		if c.rng.IntN(4) == 0 {
			out[i] = rune(c.rng.IntN(0x80))
			continue
		}
		out[i] = pool[c.rng.IntN(len(pool))]
	}
	return string(out)
}

func TestLaw_TOMLBasicString_EscapeRoundTripsWithoutRawControls(t *testing.T) {
	c := hnlawStart(t)
	for iter := 0; iter < c.iterations(4000); iter++ {
		value := hnlawEscapeCandidate(c)
		if iter < 0x80 {
			value = string(rune(iter))
		}
		escaped := tomlEscapeBasicString(value)
		if strings.ContainsAny(escaped, "\n\r") {
			c.fatalf("iter %d: escape of %q keeps a raw line break: %q", iter, value, escaped)
		}
		decoded, err := hnlawDecodeTOMLBasic(escaped)
		if err != nil {
			c.fatalf("iter %d: escape of %q is not a valid single-line basic string (%v): %q", iter, value, err, escaped)
		}
		if decoded != value {
			c.fatalf("iter %d: escape does not round-trip: value %q escaped %q decoded %q", iter, value, escaped, decoded)
		}
		formatted, err := formatTOMLScalar("k", value)
		if err != nil || formatted != `"`+escaped+`"` {
			c.fatalf("iter %d: formatTOMLScalar(%q) = %q, %v; want the quoted escape", iter, value, formatted, err)
		}
		owned, err := parseOwnedTOMLKeys(map[string]any{"features.k": value})
		if err != nil {
			c.fatalf("iter %d: parse owned: %v", iter, err)
		}
		out, err := applyOwnedTOMLKeys([]byte("[features]\nother = 1\n"), owned)
		if err != nil || strings.Count(string(out), "\n") != 3 {
			c.fatalf("iter %d: value %q changed the line structure of the target: %q err=%v", iter, value, out, err)
		}
	}
}
